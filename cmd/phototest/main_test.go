package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pb-bot/internal/botapp"
	"pb-bot/internal/rag"
)

type photoStub struct {
	calls int
	query string
}

func (s *photoStub) AskText(context.Context, string, string) (string, error) {
	panic("ожидался вызов с фото")
}
func (s *photoStub) AskWithPhoto(_ context.Context, prompt, question string, data []byte, mime string) (string, error) {
	s.calls++
	if s.calls == 1 {
		return "наблюдение", nil
	}
	if question != botapp.DefaultPhotoQuestion || !strings.Contains(prompt, "текст из базы") {
		panic("в запросе нет фрагментов или вопроса")
	}
	return `{"items":[{"fact":"ответ по фото","condition":"применимость","rule":"требование","refs":["R1"],"action":"проверка"}],"question":""}`, nil
}
func (s *photoStub) Search(_ context.Context, q string, k int) ([]rag.Chunk, error) {
	s.query = q
	return []rag.Chunk{{Source: "ППР 1479", Text: "37. текст из базы"}}, nil
}

func TestPhotoBatch(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.jfif", "02.JPG"} {
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	photos, err := collect(dir, 5)
	if err != nil || len(photos) != 1 || photos[0].MediaType != "image/jpeg" {
		t.Fatalf("отбор снимков: %+v %v", photos, err)
	}
	stub := &photoStub{}
	app := botapp.New(nil, stub, stub, nil, "1")
	entry, err := analyze(app, photos[0], buf.Bytes(), "stub")
	if err != nil || !strings.Contains(entry.Answer, "ППР РФ № 1479, п. 37") || stub.calls != 2 || stub.query != entry.SearchQuery || !strings.Contains(stub.query, "наблюдение") {
		t.Fatalf("отчёт: %+v %v", entry, err)
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"01.jfif", "ППР РФ № 1479, п. 37", "текст из базы", "ответ по фото"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("пропущено поле отчёта: %s", want)
		}
	}
}
