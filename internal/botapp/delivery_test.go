package botapp

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestReplyKeepsSourceAndUnicode(t *testing.T) {
	source := "СП 1.13130.2020, пункт 4.1.1 https://example.org/doc/123"
	body := strings.Repeat("я", 3980) + "\n\n" + source
	parts := splitReply(body)
	if len(parts) != 2 || parts[1] != source {
		t.Fatal("ссылка должна целиком перейти в следующую часть")
	}
	for _, input := range []string{strings.Repeat("🔎", 4001), strings.Repeat("ж", 8001), strings.Repeat("abcд", 1000)} {
		chunks := splitReply(input)
		if strings.Join(chunks, "") != input {
			t.Fatal("потерян текст")
		}
		for _, part := range chunks {
			if !utf8.ValidString(part) || len(utf16.Encode([]rune(part))) > maxPart {
				t.Fatal("размер или кодировка")
			}
		}
	}
}

func TestRetryOnlyFailedPart(t *testing.T) {
	var calls []string
	var delay time.Duration
	sent, err := sendParts(strings.Repeat("а", 8001), func(part string) error {
		calls = append(calls, part)
		if len(calls) == 2 {
			return &tgbotapi.Error{Code: 429, ResponseParameters: tgbotapi.ResponseParameters{RetryAfter: 3}}
		}
		return nil
	}, func(d time.Duration) { delay = d })
	if err != nil || sent != 3 || len(calls) != 4 || calls[1] != calls[2] || delay != 3*time.Second || !strings.HasPrefix(calls[3], "[3/3]") {
		t.Fatal("неверный повтор отправки", sent, len(calls), err)
	}
}

func TestDeliveryFailureIsBounded(t *testing.T) {
	for _, tc := range []struct {
		err      error
		attempts int
	}{
		{&tgbotapi.Error{Code: 503}, 3}, {&tgbotapi.Error{Code: 403}, 1},
		{&net.OpError{Op: "dial", Err: errors.New("нет соединения")}, 3}, {io.ErrUnexpectedEOF, 1},
	} {
		calls := 0
		sent, err := sendParts("текст", func(string) error { calls++; return tc.err }, func(time.Duration) {})
		if !errors.Is(err, tc.err) || sent != 0 || calls != tc.attempts {
			t.Fatalf("повторы %d, ошибка %v", calls, err)
		}
	}
}

func TestReplyLinksUseUTF16AndKeepCitation(t *testing.T) {
	citations := []string{"ППР РФ № 1479, подп. «б» п. 27", "ППР РФ № 1479, п. 28", "СП 484.1311500.2020, п. 6.6.7"}
	part := "[2/3]\n🔎 Описание\n• " + strings.Join(citations, "\n• ") + "\n→ Действие.\n• ППР РФ № 1479, п. 159\n• СП 484.1311500.2020, п. 6.7.1"
	msg := replyMessage(42, part)
	if msg.Text != part || !msg.DisableWebPagePreview || len(msg.Entities) != 3 {
		t.Fatalf("%+v", msg)
	}
	encoded := utf16.Encode([]rune(part))
	for i, entity := range msg.Entities {
		got := string(utf16.Decode(encoded[entity.Offset : entity.Offset+entity.Length]))
		want := pprGeneralURL
		if i == 2 {
			want = sp484SectionURL
		}
		if got != citations[i] || entity.Type != "text_link" || entity.URL != want {
			t.Errorf("%s %+v", got, entity)
		}
	}
	plain := replyMessage(42, "Обычный текст\n• ППР РФ № 1479, п. 37 https://invalid.example")
	if len(plain.Entities) != 0 || plain.DisableWebPagePreview {
		t.Fatal(plain)
	}
}
