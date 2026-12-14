// Команда searchcheck читает только нормативную базу и при желании журнал
// phototest. Не загружает фотографии, не использует Telegram, LLM и эмбеддинги.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"pb-bot/internal/metrics"
	"pb-bot/internal/rag"
	"pb-bot/internal/store"
)

type sample struct {
	Query  string      `json:"query"`
	Chunks []rag.Chunk `json:"chunks"`
	Error  string      `json:"error"`
}
type report struct {
	Number     int         `json:"number"`
	LocalMS    int64       `json:"local_ms"`
	Categories int         `json:"categories"`
	Local      []rag.Chunk `json:"local"`
	Replay     []rag.Chunk `json:"replay,omitempty"`
}

func main() {
	path := flag.String("in", "", "путь к JSONL от phototest с исходной векторной выдачей")
	q := flag.String("q", "", "текст для локального поиска")
	k := flag.Int("k", 12, "число результатов (1–50)")
	flag.Parse()
	if (*path == "") == (*q == "") || *k < 1 || *k > 50 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*path, *q, *k); err != nil {
		log.Fatal(err)
	}
}
func run(path, q string, k int) error {
	_ = godotenv.Load()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("нужен DATABASE_URL")
	}
	st, err := store.Open(url)
	if err != nil {
		return fmt.Errorf("не удалось открыть базу")
	}
	defer st.Close()
	searcher, err := rag.OpenSearcher(st, nil)
	if err != nil {
		return err
	}
	var dec *json.Decoder
	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		dec = json.NewDecoder(file)
	}
	enc := json.NewEncoder(os.Stdout)
	for n := 1; ; n++ {
		record := sample{Query: q}
		if dec != nil {
			err = dec.Decode(&record)
			if err == io.EOF && n > 1 {
				return nil
			}
			if err != nil || record.Error != "" || strings.TrimSpace(record.Query) == "" {
				return fmt.Errorf("нет корректного запроса в записи %d", n)
			}
		}
		r, err := check(searcher, record, n, k)
		if err != nil {
			return fmt.Errorf("поиск %d: %w", n, err)
		}
		if err = enc.Encode(r); err != nil {
			return err
		}
		if dec == nil {
			return nil
		}
	}
}
func check(p *rag.PgSearcher, s sample, n, k int) (report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ctx, m := metrics.Start(ctx, 0)
	hits, err := p.Search(ctx, s.Query, k)
	if err != nil {
		return report{}, err
	}
	r := report{Number: n, LocalMS: time.Since(m.Started).Milliseconds(), Categories: m.Categories, Local: hits}
	if len(s.Chunks) > 0 {
		r.Replay, err = p.Replay(ctx, s.Query, k, s.Chunks)
	}
	return r, err
}
