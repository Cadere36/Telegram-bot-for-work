package botapp

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"pb-bot/internal/llm"
	"pb-bot/internal/store"

)

const (
	sessionIdleTimeout    = 30 * time.Minute // сколько сессия может молчать до автозакрытия
	sessionHistoryLimit   = 20               // сколько последних сообщений уходит модели
	sessionPhotosAttached = 2                // у скольких последних фото прикладывается сама картинка
	sessionSearchTopK     = 10               // сколько кусков нормативки искать на сообщение
)

const helpText = `Я помощник по пожарной безопасности.

Без сессии каждое сообщение - отдельный вопрос: пришлите фото или напишите вопрос.

Сессия нужна, когда хочется задавать уточняющие вопросы по одному и тому же фото:
/startsession - начать сессию (я буду помнить весь разговор)
/endsession - закончить сессию

Сессия закрывается сама, если молчать больше 30 минут.`

// sessionPromptAddon дописывается к системному промпту внутри сессии, чтобы
// модель не пересказывала весь разбор заново на каждый уточняющий вопрос.
const sessionPromptAddon = `

Режим сессии: ты ведёшь диалог с коллегой, предыдущие сообщения видны выше.
Учитывай их. На уточняющий вопрос отвечай по существу, не повторяя заново весь
разбор фото. Полную структуру (что видно, нарушения и нормы, рекомендации)
давай только для первичной оценки нового фото. Правила про ссылки на документы
и финальную оговорку остаются в силе.`

// chatLocks — по одному мьютексу на чат: два быстрых сообщения подряд
// не должны перемешать историю сессии.
var chatLocks sync.Map

func lockChat(chatID int64) func() {
	v, _ := chatLocks.LoadOrStore(chatID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// handleSession обрабатывает команды и сообщения внутри сессии.
// Возвращает true, если сообщение полностью обработано здесь; false -
// значит, дальше его обработает обычный (без сессии) путь в handleMessage.
func (a *App) handleSession(msg *tgbotapi.Message) bool {
	chatID := msg.Chat.ID

	cmd := ""
	if msg.IsCommand() {
		cmd = msg.Command()
	}

	if cmd == "start" || cmd == "help" {
		a.reply(chatID, helpText)
		return true
	}

	if a.store == nil {
		if cmd == "startsession" || cmd == "endsession" {
			a.reply(chatID, "Сессии недоступны: к боту не подключена база данных.")
			return true
		}
		return false
	}

	unlock := lockChat(chatID)
	defer unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	switch cmd {
	case "startsession":
		a.cmdStartSession(ctx, msg)
		return true
	case "endsession":
		a.cmdEndSession(ctx, msg)
		return true
	}

	sessionID, found, expired, err := a.store.ActiveSession(ctx, chatID, sessionIdleTimeout)
	if err != nil {
		log.Printf("ошибка проверки сессии чата %d (отвечаю без сессии): %v", chatID, err)
		return false
	}
	if expired {
		a.reply(chatID, "Прошлая сессия закрылась: прошло больше 30 минут без сообщений. Это сообщение обработаю как отдельный вопрос. Чтобы продолжить с контекстом, начните новую сессию: /startsession")
		return false
	}
	if !found {
		return false
	}

	a.handleSessionMessage(ctx, msg, sessionID)
	return true
}

func (a *App) cmdStartSession(ctx context.Context, msg *tgbotapi.Message) {
	chatID := msg.Chat.ID

	if _, ok := a.claude.(llm.ChatClient); !ok {
		a.reply(chatID, "Сессии работают только с провайдером polza (LLM_PROVIDER=polza). Сейчас выбран другой.")
		return
	}

	// Сначала закрываем просроченную сессию, если она висела открытой.
	if _, _, _, err := a.store.ActiveSession(ctx, chatID, sessionIdleTimeout); err != nil {
		log.Printf("ошибка проверки сессии: %v", err)
		a.reply(chatID, "Не получилось начать сессию, попробуйте ещё раз.")
		return
	}

	_, created, err := a.store.StartSession(ctx, chatID, msg.From.ID)
	if err != nil {
		log.Printf("ошибка создания сессии: %v", err)
		a.reply(chatID, "Не получилось начать сессию, попробуйте ещё раз.")
		return
	}
	if !created {
		a.reply(chatID, "Сессия уже идёт. Присылайте фото и вопросы. Закончить: /endsession")
		return
	}
	a.reply(chatID, "Сессия начата. Присылайте фото и вопросы, я буду помнить весь разговор. Закончить: /endsession. Сама закроется после 30 минут тишины.")
}

func (a *App) cmdEndSession(ctx context.Context, msg *tgbotapi.Message) {
	chatID := msg.Chat.ID

	sessionID, found, _, err := a.store.ActiveSession(ctx, chatID, sessionIdleTimeout)
	if err != nil {
		log.Printf("ошибка проверки сессии: %v", err)
		a.reply(chatID, "Не получилось закрыть сессию, попробуйте ещё раз.")
		return
	}
	if !found {
		a.reply(chatID, "Открытой сессии нет.")
		return
	}
	if err := a.store.CloseSession(ctx, sessionID); err != nil {
		log.Printf("ошибка закрытия сессии: %v", err)
		a.reply(chatID, "Не получилось закрыть сессию, попробуйте ещё раз.")
		return
	}
	a.reply(chatID, "Сессия закрыта. Дальше каждое сообщение - отдельный вопрос.")
}

func (a *App) handleSessionMessage(ctx context.Context, msg *tgbotapi.Message, sessionID int64) {
	chatID := msg.Chat.ID

	chat, ok := a.claude.(llm.ChatClient)
	if !ok {
		a.reply(chatID, "Сессии не поддерживаются текущим провайдером. Закройте сессию: /endsession")
		return
	}

	question := strings.TrimSpace(msg.Caption)
	if question == "" {
		question = strings.TrimSpace(msg.Text)
	}
	hasPhoto := len(msg.Photo) > 0
	if question == "" {
		if !hasPhoto {
			a.reply(chatID, "Пришлите текст или фото.")
			return
		}
		question = "Проверь фото на соответствие требованиям пожарной безопасности и укажи возможные нарушения."
	}

	a.sendTyping(chatID)

	history, err := a.store.SessionMessages(ctx, sessionID, sessionHistoryLimit)
	if err != nil {
		log.Printf("не удалось прочитать историю сессии %d: %v", sessionID, err)
		a.reply(chatID, "Не получилось прочитать историю сессии, попробуйте ещё раз.")
		return
	}

	// Если в сообщении есть фото - скачиваем и просим короткое описание для поиска.
	var photoBytes []byte
	var mediaType, photoFileID, description string
	if hasPhoto {
		photoFileID = msg.Photo[len(msg.Photo)-1].FileID
		photoBytes, mediaType, err = a.fetchTelegramPhoto(ctx, photoFileID)
		if err != nil {
			log.Printf("не удалось скачать фото: %v", err)
			a.reply(chatID, "Не получилось скачать фото, попробуйте ещё раз.")
			return
		}
		description, err = a.claude.AskWithPhoto(ctx, descriptionSystemPrompt, "Опиши, что видно на фото.", photoBytes, mediaType)
		if err != nil {
			log.Printf("не удалось получить описание фото (продолжаем без него): %v", err)
			description = ""
		}
	}

	// Запрос для поиска: описание фото (новое или последнее из сессии) +
	// предыдущий вопрос (если текущий короткий) + текущий вопрос.
	searchQuery := question
	if utf8.RuneCountInString(question) < 80 {
		if prev := lastUserQuestion(history); prev != "" {
			searchQuery = prev + "\n" + question
		}
	}
	desc := description
	if desc == "" {
		desc = lastPhotoDescription(history)
	}
	if desc != "" {
		searchQuery = desc + "\n" + searchQuery
	}

	chunks, err := a.searcher.Search(ctx, searchQuery, sessionSearchTopK)
	if err != nil {
		log.Printf("ошибка поиска по базе нормативки (продолжаем без неё): %v", err)
	}
	log.Printf("DEBUG сессия %d: найдено кусков %d, запрос для поиска: %q", sessionID, len(chunks), searchQuery)

	systemPrompt := buildSystemPrompt(chunks) + sessionPromptAddon

	messages := a.buildSessionHistory(ctx, history, hasPhoto)
	messages = append(messages, llm.Message{
		Role:      "user",
		Text:      question,
		Photo:     photoBytes,
		MediaType: mediaType,
	})

	answer, err := chat.Chat(ctx, systemPrompt, messages)
	if err != nil {
		log.Printf("ошибка ответа в сессии %d: %v", sessionID, err)
		a.reply(chatID, "Не получилось обработать запрос: "+err.Error())
		return
	}
	dumpCase(searchQuery, chunks, answer	)

	a.reply(chatID, answer)

	// Пару "вопрос - ответ" сохраняем только после успешного ответа,
	// чтобы роли в истории всегда чередовались.
	if err := a.store.AddSessionMessage(ctx, sessionID, "user", question, photoFileID, description); err != nil {
		log.Printf("не удалось сохранить вопрос в сессии: %v", err)
	}
	if err := a.store.AddSessionMessage(ctx, sessionID, "assistant", answer, "", ""); err != nil {
		log.Printf("не удалось сохранить ответ в сессии: %v", err)
	}
	if err := a.store.LogInteraction(ctx, store.LogEntry{
		TelegramUserID: msg.From.ID,
		Username:       msg.From.UserName,
		Question:       question,
		HasPhoto:       hasPhoto,
		Answer:         answer,
	}); err != nil {
		log.Printf("не удалось записать лог: %v", err)
	}
}

// buildSessionHistory превращает сохранённые сообщения в историю для модели.
// Реальная картинка прикладывается только у последних фото, у остальных в текст
// добавляется описание.
func (a *App) buildSessionHistory(ctx context.Context, history []store.SessionMessage, currentHasPhoto bool) []llm.Message {
	attach := make(map[int]bool)
	budget := sessionPhotosAttached
	if currentHasPhoto {
		budget--
	}
	for i := len(history) - 1; i >= 0 && budget > 0; i-- {
		if history[i].PhotoFileID != "" {
			attach[i] = true
			budget--
		}
	}

	out := make([]llm.Message, 0, len(history)+1)
	for i, m := range history {
		lm := llm.Message{Role: m.Role, Text: m.Text}
		if m.Role == "user" && m.PhotoFileID != "" {
			attached := false
			if attach[i] {
				data, mt, err := a.fetchTelegramPhoto(ctx, m.PhotoFileID)
				if err != nil {
					log.Printf("не удалось заново скачать фото из истории: %v", err)
				} else {
					lm.Photo = data
					lm.MediaType = mt
					attached = true
				}
			}
			if !attached && m.PhotoDescription != "" {
				lm.Text = "[К сообщению было приложено фото. На нём: " + m.PhotoDescription + "]\n" + m.Text
			}
		}
		out = append(out, lm)
	}
	return out
}

func (a *App) fetchTelegramPhoto(ctx context.Context, fileID string) ([]byte, string, error) {
	url, err := a.bot.GetFileDirectURL(fileID)
	if err != nil {
		return nil, "", err
	}
	return downloadFile(ctx, a.httpClient, url)
}

func lastPhotoDescription(history []store.SessionMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].PhotoDescription != "" {
			return history[i].PhotoDescription
		}
	}
	return ""
}

func lastUserQuestion(history []store.SessionMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			return history[i].Text
		}
	}
	return ""
}