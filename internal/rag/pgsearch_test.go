package rag

import (
	"context"
	"errors"
	"testing"
	"time"

	"pb-bot/internal/metrics"
	"pb-bot/internal/store"
)

type fakeDB struct {
	local, vector []store.ChunkResult
	fail          error
	ready         chan struct{}
}

func (d fakeDB) SearchText(_ context.Context, _ []store.TextQuery, _ int) ([]store.ChunkResult, error) {
	if d.ready != nil {
		select {
		case d.ready <- struct{}{}:
		default:
		}
	}
	return d.local, d.fail
}
func (d fakeDB) SearchChunks(context.Context, []float32, int) ([]store.ChunkResult, error) {
	return d.vector, nil
}

type embedFunc func(context.Context, []string) ([][]float32, error)

func (f embedFunc) Embed(ctx context.Context, s []string) ([][]float32, error) { return f(ctx, s) }

func TestTimeoutUsesConcurrentLocalSearch(t *testing.T) {
	ch := make(chan struct{}, 1)
	p := &PgSearcher{store: fakeDB{ready: ch, local: []store.ChunkResult{{Source: "А", Text: "план"}}}, embedTimeout: 100 * time.Millisecond}
	p.embedder = embedFunc(func(ctx context.Context, _ []string) ([][]float32, error) {
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("локальный поиск не запущен параллельно")
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	ctx, m := metrics.Start(context.Background(), 0)
	got, err := p.Search(ctx, "размер плана эвакуации", 10)
	if err != nil || len(got) != 1 || m.SearchMode != "local" || ctx.Err() != nil {
		t.Fatal(got, err, m)
	}
}

func TestHybridModes(t *testing.T) {
	a := store.ChunkResult{Source: "A", Text: "a"}
	b := store.ChunkResult{Source: "B", Text: "b"}
	calls := 0
	p := &PgSearcher{store: fakeDB{local: []store.ChunkResult{a, b}, vector: []store.ChunkResult{b}}, embedTimeout: time.Second,
		embedder: embedFunc(func(context.Context, []string) ([][]float32, error) { calls++; return [][]float32{{1}}, nil })}
	ctx, m := metrics.Start(context.Background(), 0)
	for i := 0; i < 2; i++ {
		got, err := p.Search(ctx, "размер плана эвакуации", 10)
		if err != nil || len(got) != 2 || got[0].Source != "B" || m.SearchMode != "hybrid" || calls != 1 || m.CacheHit != (i == 1) {
			t.Fatal(got, err, m)
		}
	}
	p.store = fakeDB{fail: errors.New("lexical"), vector: []store.ChunkResult{a}}
	got, err := p.Search(ctx, "другой запрос", 10)
	if err != nil || len(got) != 1 || m.SearchMode != "vector" {
		t.Fatal(got, err)
	}
	p.embedder = nil
	if _, err := p.Search(ctx, "другой запрос", 10); err == nil {
		t.Fatal("потеря ошибки SQL")
	}
	p.store = fakeDB{}
	if got, err := p.Search(ctx, "другой запрос", 10); err != nil || len(got) > 0 {
		t.Fatal(got, err)
	}
	c, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.Search(c, "текст вопроса", 10); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestFusionBounds(t *testing.T) {
	var hits []store.ChunkResult
	for _, s := range []string{"а", "а", "б", "в", "г", "д"} {
		hits = append(hits, store.ChunkResult{Source: "док", Text: s})
	}
	if got := fuse(12, hits); len(got) != 4 || got[1].Text != "б" {
		t.Fatal(got)
	}
	if len(fuse(2, hits)) != 2 {
		t.Fatal("лимит")
	}
	if len(keywords("как где можно")) > 0 {
		t.Fatal("общие слова")
	}
}
func TestNoDuplicateContinuation(t *testing.T) {
	list := []store.ChunkResult{
		{Source: "А", Text: "27. Путь\n28. Оборудование"},
		{Source: "А", Text: "28. Оборудование"},
		{Source: "Б", Text: "28. Оборудование"},
	}
	got := fuse(12, list)
	if len(got) != 2 || got[1].Source != "Б" {
		t.Fatal(got)
	}
}
