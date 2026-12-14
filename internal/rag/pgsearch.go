package rag

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"pb-bot/internal/metrics"
	"pb-bot/internal/store"
)

type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}
type searchStore interface {
	SearchChunks(context.Context, []float32, int) ([]store.ChunkResult, error)
	SearchText(context.Context, []store.TextQuery, int) ([]store.ChunkResult, error)
}

type PgSearcher struct {
	store        searchStore
	embedder     Embedder
	cache        vectorCache
	embedTimeout time.Duration
	rules        catalog
}

const defaultEmbedTimeout = 3 * time.Second

const queryInstruction = "Instruct: Given a question, retrieve relevant passages that answer the question\nQuery: "

type batch struct {
	hits    []store.ChunkResult
	elapsed time.Duration
	err     error
}

func (p *PgSearcher) text(ctx context.Context, qs []store.TextQuery, k int) <-chan batch {
	ch := make(chan batch, 1)
	if len(qs) == 0 {
		ch <- batch{}
		return ch
	}
	go func() {
		start := time.Now()
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		hits, err := p.store.SearchText(c, qs, k)
		ch <- batch{hits, time.Since(start), err}
	}()
	return ch
}

func (p *PgSearcher) semantic(ctx context.Context, query string, k int) ([]store.ChunkResult, error) {
	if p.embedder == nil {
		return nil, nil
	}
	m := metrics.From(ctx)
	vector := p.cache.get(query)
	m.CacheHit = vector != nil
	if !m.CacheHit {
		start := time.Now()
		c, cancel := context.WithTimeout(ctx, p.embedTimeout)
		vectors, err := p.embedder.Embed(c, []string{queryInstruction + query})
		if err == nil {
			err = c.Err()
		}
		cancel()
		m.Embedding = time.Since(start)
		if err != nil {
			return nil, fmt.Errorf("эмбеддинг вопроса: %w", err)
		}
		if len(vectors) != 1 || len(vectors[0]) == 0 {
			return nil, errors.New("пустой эмбеддинг вопроса")
		}
		vector = vectors[0]
		p.cache.put(query, vector)
	}
	start := time.Now()
	hits, err := p.store.SearchChunks(ctx, vector, k)
	m.SQL = time.Since(start)
	return hits, err
}

func (p *PgSearcher) Search(ctx context.Context, query string, k int) ([]Chunk, error) {
	return p.search(ctx, query, k, p.semantic)
}

// Replay повторяет слияние результатов для диагностики по старому журналу.
// Из сети ничего не запрашивает, результаты не попадают в кеш боевого поиска.
func (p *PgSearcher) Replay(ctx context.Context, query string, k int, previous []Chunk) ([]Chunk, error) {
	return p.search(ctx, query, k, func(context.Context, string, int) ([]store.ChunkResult, error) {
		hits := make([]store.ChunkResult, len(previous))
		for i, c := range previous {
			hits[i] = store.ChunkResult{Source: c.Source, Text: c.Text}
		}
		return hits, nil
	})
}

type vectorSource func(context.Context, string, int) ([]store.ChunkResult, error)

func (p *PgSearcher) search(ctx context.Context, query string, k int, vectors vectorSource) ([]Chunk, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k < 1 || strings.TrimSpace(query) == "" {
		return nil, nil
	}
	m := metrics.From(ctx)
	observed := observations(query)
	qs, ids := p.rules.find(observed)
	m.Categories = len(ids)
	guided := p.text(ctx, qs, k)
	local := p.text(ctx, keywords(observed), k)
	// Только эта горутина пишет в метрики Polza. SQL-ветки возвращают
	// собственные результаты через буферизованные каналы.
	vec, err := vectors(ctx, query, k)
	lex, guide := <-local, <-guided
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	m.Lexical = max(lex.elapsed, guide.elapsed)
	if guide.err != nil {
		guide.hits = nil
	}
	if err != nil && p.embedder != nil {
		m.SemanticFailed = true
	}
	if err != nil {
		vec = nil
	}
	if lex.err != nil {
		lex.hits = nil
	}
	hasLocal := len(lex.hits)+len(guide.hits) > 0
	switch {
	case len(vec) > 0 && hasLocal:
		m.SearchMode = "hybrid"
	case len(vec) > 0:
		m.SearchMode = "vector"
	case hasLocal:
		m.SearchMode = "local"
	default:
		m.SearchMode = "empty"
		return nil, errors.Join(err, lex.err, guide.err)
	}
	out := fuse(k, guide.hits, lex.hits, vec)
	m.Chunks = len(out)
	return out, nil
}

// Reciprocal rank fusion. Расстояния pgvector и ts_rank_cd несопоставимы.
// Порядок при равенстве баллов определяется порядком обхода, не временем SQL.
func fuse(k int, lists ...[]store.ChunkResult) []Chunk {
	type entry struct {
		chunk Chunk
		score float64
	}
	var ranked []*entry
	byText := map[Chunk]*entry{}
	for _, list := range lists {
		seen := map[Chunk]bool{}
		for i, h := range list {
			c := Chunk{Source: strings.TrimSpace(h.Source), Text: strings.TrimSpace(h.Text)}
			if seen[c] || c.Source == "" || c.Text == "" {
				continue
			}
			seen[c] = true
			if byText[c] == nil {
				byText[c] = &entry{chunk: c}
				ranked = append(ranked, byText[c])
			}
			byText[c].score += 1 / float64(60+i+1)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	counts := map[string]int{}
	out := make([]Chunk, 0, min(k, len(ranked)))
nextHit:
	for _, e := range ranked {
		// Соседний фрагмент мог уже войти целиком как продолжение списка.
		for _, prev := range out {
			if prev.Source == e.chunk.Source && strings.Contains(prev.Text, e.chunk.Text) {
				continue nextHit
			}
		}
		if counts[e.chunk.Source] >= 4 {
			continue
		}
		out = append(out, e.chunk)
		counts[e.chunk.Source]++
		if len(out) == k {
			break
		}
	}
	return out
}
