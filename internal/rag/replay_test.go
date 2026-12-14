package rag

import (
	"context"
	"pb-bot/internal/store"
	"testing"
)

func TestReplayNoExternalCalls(t *testing.T) {
	test := &PgSearcher{store: fakeDB{local: []store.ChunkResult{{Source: "ППР", Text: "27. проверка"}}},
		embedder: embedFunc(func(context.Context, []string) ([][]float32, error) { panic("платный запрос") })}
	archive := []Chunk{{Source: "СП", Text: "проверка"}}
	got, err := test.Replay(context.Background(), "загромождение прохода", 12, archive)
	if err != nil || len(got) != 2 || got[0].Source != "ППР" || got[1] != archive[0] {
		t.Fatal(got, err)
	}
}
