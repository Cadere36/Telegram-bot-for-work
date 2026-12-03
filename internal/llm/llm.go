// Package llm задаёт общий интерфейс для любого движка (Claude, GigaChat и т.п.),
// чтобы остальной код бота (botapp) не зависел от конкретного провайдера.
package llm

import "context"

// Client — общий интерфейс ИИ-провайдера с поддержкой текста и фото.
type Client interface {
	// AskWithPhoto отправляет вопрос вместе с фото (JPEG/PNG) и системным промптом.
	AskWithPhoto(ctx context.Context, systemPrompt, question string, photo []byte, mediaType string) (string, error)
	// AskText отправляет обычный текстовый вопрос без фото.
	AskText(ctx context.Context, systemPrompt, question string) (string, error)
}

// Message — одно сообщение истории диалога.
type Message struct {
	Role      string // "user" или "assistant"
	Text      string
	Photo     []byte // только для role=user, может быть nil
	MediaType string // например "image/jpeg", нужен вместе с Photo
}

// ChatClient — необязательная возможность клиента: диалог с историей.

type ChatClient interface {
	Chat(ctx context.Context, systemPrompt string, history []Message) (string, error)
}