// Package rag выполняет поиск нормативных фрагментов и собирает контекст модели.
package rag

import (
	"context"
	"errors"
	"strings"
)

// Chunk — один найденный фрагмент нормативного документа.
type Chunk struct {
	Source string // например "СП 3.13130.2009, п. 4.1.5"
	Text   string
}

// Searcher ищет релевантные фрагменты нормативки по вопросу пользователя.
type Searcher interface {
	Search(ctx context.Context, query string, topK int) ([]Chunk, error)
}

// NoopSearcher сообщает, что поиск не настроен.
type NoopSearcher struct{}

func (NoopSearcher) Search(ctx context.Context, query string, topK int) ([]Chunk, error) {
	return nil, errors.New("нормативная база не подключена")
}

// BuildContext собирает найденные фрагменты в текст для системного промпта.
func BuildContext(chunks []Chunk) string {
	if len(chunks) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("Релевантные фрагменты нормативных документов:\n\n")
	for _, c := range chunks {
		out.WriteString("— [" + c.Source + "]: ")
		out.WriteString(c.Text)
		out.WriteString("\n\n")
	}
	return out.String()
}
