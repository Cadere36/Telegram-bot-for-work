package botapp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"pb-bot/internal/rag"
)

type stubTelegram struct{ replies []string }

func (tg *stubTelegram) Do(req *http.Request) (*http.Response, error) {
	if path.Base(req.URL.Path) == "sendMessage" {
		tg.replies = append(tg.replies, req.FormValue("text"))
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
}

type stubSearch struct {
	hits  []rag.Chunk
	err   error
	calls int
}

func (s *stubSearch) Search(context.Context, string, int) ([]rag.Chunk, error) {
	s.calls++
	return s.hits, s.err
}

type stubModel struct {
	calls  int
	prompt string
	answer string
}

func (m *stubModel) AskText(_ context.Context, prompt, question string) (string, error) {
	m.calls++
	m.prompt = prompt
	if !strings.Contains(prompt, "[Документ]") || !strings.Contains(prompt, "Фрагмент") {
		return "", errors.New("нет источника")
	}
	if m.answer != "" {
		return m.answer, nil
	}
	return "ответ по базе", nil
}
func (m *stubModel) AskWithPhoto(context.Context, string, string, []byte, string) (string, error) {
	panic("ожидали текст")
}

func TestTextMessage(t *testing.T) {
	t.Setenv("DUMP_CASES_DIR", "")
	for _, tc := range []struct {
		name, question        string
		hits                  []rag.Chunk
		failure               error
		searches, generations int
		expected              string
	}{
		{"greeting", "Привет, работаешь?", nil, nil, 0, 0, "Я на связи"},
		{"no source", "Какое требование?", []rag.Chunk{{Text: "текст"}}, nil, 1, 0, "не нашлось"},
		{"empty", "Что проверить?", nil, nil, 1, 0, "не нашлось"},
		{"failure", "Что проверить?", nil, errors.New("technical details"), 1, 0, "не удалось проверить"},
		{"question", "Привет, что проверить?", []rag.Chunk{{Source: "Документ", Text: "Фрагмент"}}, nil, 1, 1, "ответ по базе"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tg := &stubTelegram{}
			bot := &tgbotapi.BotAPI{Token: "test", Client: tg}
			bot.SetAPIEndpoint("https://telegram.invalid/bot%s/%s")
			search := &stubSearch{hits: tc.hits, err: tc.failure}
			model := &stubModel{}
			a := New(bot, model, search, nil, "1")
			a.handleMessage(&tgbotapi.Message{From: &tgbotapi.User{ID: 1}, Chat: &tgbotapi.Chat{ID: 1}, Text: tc.question})
			if search.calls != tc.searches || model.calls != tc.generations || len(tg.replies) != 1 ||
				!strings.Contains(tg.replies[0], tc.expected) || strings.Contains(tg.replies[0], "technical details") {
				t.Fatalf("search=%d model=%d messages=%v", search.calls, model.calls, tg.replies)
			}
		})
	}
}

func TestStandaloneHosesQuestion(t *testing.T) {
	t.Setenv("DUMP_CASES_DIR", "")
	const supported = "Вывод относится к внутреннему противопожарному водопроводу.\n\nВ найденных фрагментах нет сроков испытания самих рукавов гидравлическим давлением."
	const followup = " Для ответа уточните: вас интересуют рукава внутреннего противопожарного водопровода в здании или рукава на пожарной технике?"
	model := &stubModel{answer: supported + followup + "\n\n" + assessmentNote}
	chunks := []rag.Chunk{{Source: "Документ", Text: "Фрагмент"}}
	app := &App{claude: model, searcher: &stubSearch{hits: chunks}}
	got, err := app.handleText(context.Background(), "Как часто проверяют пожарные рукава и краны")
	if err != nil || got != supported+"\n\n"+assessmentNote || model.calls != 1 {
		t.Fatalf("вне сессии: %q, err=%v, calls=%d", got, err, model.calls)
	}
	if !strings.Contains(model.prompt, standaloneRules) || strings.Contains(model.prompt, "задай один конкретный уточняющий вопрос") {
		t.Fatal("правила для диалога попали в разовую консультацию")
	}
	sessionPrompt := buildSystemPrompt(chunks, sessionRules)
	if !strings.Contains(sessionPrompt, "задай один конкретный уточняющий вопрос") || strings.Contains(sessionPrompt, standaloneRules) {
		t.Fatal("правила для разовой консультации попали в диалог")
	}
}

func TestStandaloneAnswer(t *testing.T) {
	const cited = "По документу, п. 4.1.2, нужны данные об объекте."
	for _, text := range []string{
		cited, cited + "\n\n" + assessmentNote,
		"Что проверить?\n" + cited, "Источник https://example.org/doc?q=4.1.2",
		"В инструкции есть вопрос «Где находится выход?»",
	} {
		if got := standaloneAnswer(text); got != text {
			t.Errorf("изменился ответ %q: %q", text, got)
		}
	}
	for _, tail := range []string{"\nУточните тип оборудования.", " Речь идёт о здании?", "\n\nКакой тип объекта?\n\n" + assessmentNote} {
		if got := standaloneAnswer(cited + tail); got != cited+"\n\n"+assessmentNote {
			t.Errorf("осталось уточнение: %q", got)
		}
	}
	if got := standaloneAnswer("Уточните тип оборудования?"); !strings.Contains(got, "недостаточно данных") || strings.Contains(got, "?") {
		t.Errorf("ответ без подтверждённых фактов: %q", got)
	}
}
