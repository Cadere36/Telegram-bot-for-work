package botapp

import (
	"context"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"pb-bot/internal/protocol"
)

// Протокол заседания АРГ: команда /protocol запускает пошаговый опрос,
// в конце бот присылает готовый .docx. Настройки (состав, подписи, план)
// лежат в файле protocol_config.json (путь можно задать в PROTOCOL_CONFIG).

const protocolIdleTimeout = 60 * time.Minute

var (
	protoWizards sync.Map // chatID -> *protocol.Wizard

	protoCfgOnce sync.Once
	protoCfg     *protocol.Config
	protoCfgErr  error
)

func loadProtocolConfig() (*protocol.Config, error) {
	protoCfgOnce.Do(func() {
		path := os.Getenv("PROTOCOL_CONFIG")
		if path == "" {
			path = "protocol_config.json"
		}
		protoCfg, protoCfgErr = protocol.LoadConfig(path)
		if protoCfgErr != nil {
			log.Printf("протоколы: настройки не загружены (%s): %v", path, protoCfgErr)
		}
	})
	return protoCfg, protoCfgErr
}

// handleProtocol возвращает true, если сообщение обработано как часть
// оформления протокола.
func (a *App) handleProtocol(msg *tgbotapi.Message) bool {
	chatID := msg.Chat.ID
lowText := strings.ToLower(strings.TrimSpace(msg.Text))
isStart := (msg.IsCommand() && msg.Command() == "protocol") ||
	lowText == "/protocol" || strings.HasPrefix(lowText, "/protocol@")

	v, active := protoWizards.Load(chatID)
	if !isStart && !active {
		return false
	}

	unlock := lockChat(chatID)
	defer unlock()

	if isStart {
		cfg, err := loadProtocolConfig()
		if err != nil {
			a.reply(chatID, "Оформление протоколов не настроено: "+err.Error())
			return true
		}
		w := protocol.NewWizard(cfg, a.claude, nil)
		protoWizards.Store(chatID, w)
		a.reply(chatID, w.Start())
		return true
	}

	w := v.(*protocol.Wizard)
	if time.Since(w.LastActive) > protocolIdleTimeout {
		protoWizards.Delete(chatID)
		a.reply(chatID, "Прошлый опрос по протоколу закрылся: прошло больше часа. Начните заново: /protocol")
		return true
	}
	if msg.IsCommand() {
		a.reply(chatID, "Сейчас идёт оформление протокола. Ответьте на вопрос выше или напишите «отмена».")
		return true
	}
	if msg.Text == "" {
		a.reply(chatID, "Сейчас идёт оформление протокола, нужен текстовый ответ. Выйти: «отмена».")
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	a.sendTyping(chatID)

	reply, res, done := w.Handle(ctx, msg.Text)
	if done {
		protoWizards.Delete(chatID)
	}
	a.reply(chatID, reply)

	if res != nil {
		doc := tgbotapi.NewDocument(chatID, tgbotapi.FileBytes{Name: res.Filename, Bytes: res.Docx})
		if _, err := a.bot.Send(doc); err != nil {
			log.Printf("протокол: не удалось отправить файл: %v", err)
			a.reply(chatID, "Файл собрался, но отправить его не получилось: "+err.Error())
			return true
		}
		if len(res.Warnings) > 0 {
			a.reply(chatID, "Что проверить в протоколе:\n- "+strings.Join(res.Warnings, "\n- "))
		}
	}
	return true
}
