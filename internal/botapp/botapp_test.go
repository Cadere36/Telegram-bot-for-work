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

type stubModel struct{ calls int }

func (m *stubModel) AskText(_ context.Context, prompt, question string) (string, error) {
	m.calls++
	if !strings.Contains(prompt, "[Документ]") || !strings.Contains(prompt, "Фрагмент") {
		return "", errors.New("нет источника")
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
