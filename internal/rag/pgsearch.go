package rag

import (
	"context"
	"fmt"
	"time"

	"pb-bot/internal/metrics"
	"pb-bot/internal/store"
)

// Embedder — то, что умеет превращать тексты в векторы (реализовано в
// internal/polza через Embed).
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// PgSearcher ищет релевантные фрагменты нормативки в Postgres (pgvector).
type PgSearcher struct {
	store    *store.Store
	embedder Embedder
	cache    vectorCache
}

// NewPgSearcher создаёт поисковик поверх БД и провайдера эмбеддингов.
func NewPgSearcher(st *store.Store, embedder Embedder) *PgSearcher {
	return &PgSearcher{store: st, embedder: embedder}
}

// queryInstruction — инструктивный префикс для запросов, как рекомендует
// модель Qwen3-Embedding. К кускам документов он не добавляется.
const queryInstruction = "Instruct: Given a question, retrieve relevant passages that answer the question\nQuery: "

func (p *PgSearcher) Search(ctx context.Context, query string, topK int) ([]Chunk, error) {
	m := metrics.From(ctx)
	vector := p.cache.get(query)
	m.CacheHit = vector != nil
	if !m.CacheHit {
		start := time.Now()
		vectors, err := p.embedder.Embed(ctx, []string{queryInstruction + query})
		m.Embedding = time.Since(start)
		if err != nil {
			return nil, fmt.Errorf("эмбеддинг вопроса: %w", err)
		}
		if len(vectors) != 1 || len(vectors[0]) == 0 {
			return nil, fmt.Errorf("пустой эмбеддинг вопроса")
		}
		vector = vectors[0]
		p.cache.put(query, vector)
	}

	start := time.Now()
	results, err := p.store.SearchChunks(ctx, vector, topK)
	m.SQL = time.Since(start)
	m.Chunks = len(results)
	if err != nil {
		return nil, err
	}

	chunks := make([]Chunk, len(results))
	for i, r := range results {
		chunks[i] = Chunk{Source: r.Source, Text: r.Text}
	}
	return chunks, nil
}
