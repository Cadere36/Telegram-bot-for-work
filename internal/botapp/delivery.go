package botapp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"pb-bot/internal/metrics"
)

// Оставляем запас под номера частей. Считаем символы вне BMP за две
// единицы UTF-16, чтобы в лимит помещались и сообщения с эмодзи.
const maxPart = 4000

func splitReply(text string) []string {
	var parts []string
	text = strings.TrimSpace(text)
	for len(text) > 0 {
		units, cut, paragraph, line, space := 0, len(text), 0, 0, 0
		for i, r := range text {
			units++
			if r > 0xffff {
				units++
			}
			if units > maxPart {
				cut = i
				break
			}
			if unicode.IsSpace(r) {
				space = i
				if r == '\n' {
					line = i
					if i > 0 && text[i-1] == '\n' {
						paragraph = i
					}
				}
			}
		}
		if cut < len(text) {
			switch {
			case paragraph >= cut/2:
				cut = paragraph
			case line >= cut/2:
				cut = line
			case space > 0:
				cut = space
			}
		}
		parts = append(parts, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	return parts
}

// Повторяем явный отказ Telegram и сбой до установления соединения.
// При обрыве после передачи тела запроса Telegram мог уже принять часть.
func retryDelay(err error, attempt int) time.Duration {
	var api *tgbotapi.Error
	if errors.As(err, &api) {
		if api.Code == http.StatusTooManyRequests {
			if api.RetryAfter > 10 {
				return 0
			}
			return time.Duration(max(1, api.RetryAfter)) * time.Second
		}
		if api.Code >= 500 && api.Code < 600 {
			return time.Duration(attempt) * time.Second
		}
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return time.Duration(attempt) * time.Second
	}
	return 0
}

func sendParts(text string, send func(string) error, wait func(time.Duration)) (int, error) {
	parts := splitReply(text)
	if len(parts) == 0 {
		return 0, errors.New("пустое сообщение")
	}
	for i, part := range parts {
		if len(parts) > 1 {
			part = fmt.Sprintf("[%d/%d]\n%s", i+1, len(parts), part)
		}
		for attempt := 1; ; attempt++ {
			err := send(part)
			if err == nil {
				break
			}
			delay := retryDelay(err, attempt)
			if delay == 0 || attempt >= 3 {
				return i, fmt.Errorf("часть %d из %d: %w", i+1, len(parts), err)
			}
			wait(delay)
		}
	}
	return len(parts), nil
}

// Ссылка ведёт на проверенный раздел с сохранением точного номера
// в тексте. Для остальных документов оставляем обычную ссылку-цитату.
// Модель не управляет URL, поэтому разметка HTML/Markdown не нужна.
const (
	pprGeneralURL   = "https://www.consultant.ru/document/cons_doc_LAW_363263/b11c1bbb813db6f4226f2a435e143d8a55401128/"
	sp484SectionURL = "https://www.consultant.ru/document/cons_doc_LAW_376143/2616829d467651d1a60acb9b7c4fbcb59ef391ca/"
)

var linkedCitation = regexp.MustCompile(`(?m)^• (ППР РФ № 1479, (?:подп\. «[а-яё]» )?п\. (?:[1-9]|[1-5]\d|6[0-4])|СП 484\.1311500\.2020, п\. 6\.6\.\d+)$`)

func replyMessage(chatID int64, part string) tgbotapi.MessageConfig {
	msg := tgbotapi.NewMessage(chatID, part)
	// Telegram отсчитывает позиции в UTF-16 с учётом номера части.
	for _, m := range linkedCitation.FindAllStringSubmatchIndex(part, -1) {
		citation := part[m[2]:m[3]]
		url := pprGeneralURL
		if strings.HasPrefix(citation, "СП ") {
			url = sp484SectionURL
		}
		msg.Entities = append(msg.Entities, tgbotapi.MessageEntity{
			Type: "text_link", URL: url,
			Offset: len(utf16.Encode([]rune(part[:m[2]]))),
			Length: len(utf16.Encode([]rune(citation))),
		})
	}
	msg.DisableWebPagePreview = len(msg.Entities) > 0
	return msg
}

func (a *App) reply(chatID int64, text string) (int, error) {
	sent, err := sendParts(text, func(part string) error {
		_, err := a.bot.Request(replyMessage(chatID, part))
		return err
	}, time.Sleep)
	if err != nil {
		log.Printf("ошибка доставки: %v", err)
	}
	return sent, err
}

func (a *App) deliver(ctx context.Context, chatID int64, answer string, err error) bool {
	m := metrics.From(ctx)
	if err != nil {
		log.Printf("ошибка консультации: %v", err)
		answer = errorMessage(err)
		m.Result = "error"
	} else {
		m.Result = "ok"
	}
	start := time.Now()
	sent, sendErr := a.reply(chatID, answer)
	m.Delivery = time.Since(start)
	m.Parts = sent
	if sendErr != nil {
		m.Result = "delivery_error"
	}
	m.Log()
	return err == nil && sendErr == nil
}
