package main

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// В том числе закрывает URL с токеном в ошибках фонового getUpdates.
type redactingWriter struct {
	out   io.Writer
	token string
}

func (w redactingWriter) Write(p []byte) (int, error) {
	safe := bytes.ReplaceAll(p, []byte(w.token), []byte("[REDACTED]"))
	safe = bytes.ReplaceAll(safe, []byte(url.PathEscape(w.token)), []byte("[REDACTED]"))
	safe = bytes.ReplaceAll(safe, []byte(url.QueryEscape(w.token)), []byte("[REDACTED]"))
	if _, err := w.out.Write(safe); err != nil {
		return 0, err
	}
	return len(p), nil
}

type telegramHTTP struct{}

func (telegramHTTP) Do(req *http.Request) (*http.Response, error) {
	timeout := 12 * time.Second
	switch path.Base(req.URL.Path) {
	case "getUpdates":
		timeout = 75 * time.Second // long polling ждёт обновления до 60 секунд
	case "sendChatAction":
		timeout = 2 * time.Second
	case "sendDocument":
		timeout = 45 * time.Second
	}
	client := http.Client{Timeout: timeout}
	return client.Do(req)
}

func newTelegramBot(token string) (*tgbotapi.BotAPI, error) {
	log.SetOutput(redactingWriter{out: log.Writer(), token: token})
	if err := tgbotapi.SetLogger(log.Default()); err != nil {
		return nil, err
	}
	return tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, telegramHTTP{})
}
