package rag

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"pb-bot/internal/metrics"
	"pb-bot/internal/store"
)

// Отдельная проверка на заполненной базе, без миграций, LLM и оплаты API.
func TestPostgresRetrieval(t *testing.T) {
	path := os.Getenv("PB_SEARCH_TEST_ENV")
	if path == "" {
		t.Skip("укажите PB_SEARCH_TEST_ENV для проверки на заполненной базе")
	}
	env, err := godotenv.Read(path)
	if err != nil || env["DATABASE_URL"] == "" {
		t.Fatal("не удалось загрузить тестовый DATABASE_URL")
	}
	st, err := store.Open(env["DATABASE_URL"])
	if err != nil {
		t.Fatal("не удалось открыть тестовую базу")
	}
	defer st.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	t.Setenv("PB_SEARCH_CATALOG", "")
	p, err := OpenSearcher(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.rules {
		got, err := st.SearchText(ctx, []store.TextQuery{{Phrase: r.Terms, SourcePrefix: r.Source, Point: r.Point}}, 1)
		if err != nil || len(got) != 1 || !strings.HasPrefix(got[0].Source, r.Source) {
			t.Errorf("правило %s не нашло источник: %v", r.ID, err)
		}
	}
	t.Logf("проверено правил: %d", len(p.rules))
	for _, tc := range []struct{ q, src, excerpt string }{
		{"Шкаф заслоняет план эвакуации", "ППР", "37. Запрещается"},
		{"В потолке свисают кабели", "ППР", "з) прокладывать"},
		{"Коридор заставлен коробками", "ППР", "б) размещать мебель"},
		{"В дверном проёме сложены панели", "ППР", "б) размещать мебель"},
		{"У двери нет доводчика", "ППР", "14. Руководитель"},
		{"Извещатель над подвесным потолком с перфорацией", "СП 484.1311500.2020", "6.6.7 "},
	} {
		got, err := p.Search(ctx, tc.q, 12)
		if err != nil || len(got) < 1 || !strings.HasPrefix(got[0].Source, tc.src) || !strings.Contains(got[0].Text, tc.excerpt) {
			t.Errorf("нет нужного первого результата: %q, %v", tc.q, err)
		}
	}
	note, err := st.SearchText(ctx, []store.TextQuery{{Phrase: "сплошных коробах", SourcePrefix: "Постановление Правительства РФ от 01.09.2021 N 1464"}}, 4)
	restored := false
	for _, c := range note {
		if strings.Contains(c.Text, "Примечания:") && strings.Contains(c.Text, "за исключением предусмотренных пунктами") {
			restored = true
		}
	}
	if err != nil || !restored {
		t.Errorf("не удалось восстановить примечание к приложению: %v", err)
	}

	// Реальный запрос pgvector с уже существующим вектором. Проверяет
	// совместимость обеих веток с драйвером и кешем без внешнего API.
	db, err := sql.Open("postgres", env["DATABASE_URL"])
	if err != nil {
		t.Fatal("не удалось открыть подключение для проверки вектора")
	}
	defer db.Close()
	var raw string
	if err = db.QueryRowContext(ctx, `SELECT embedding::text FROM document_chunks WHERE embedding IS NOT NULL AND chunk_text LIKE '%б) размещать мебель%' ORDER BY id LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal("не удалось прочитать контрольный вектор")
	}
	var v []float32
	if err = json.Unmarshal([]byte(raw), &v); err != nil || len(v) != 4096 {
		t.Fatal("неверный вектор")
	}
	p.embedder = embedFunc(func(context.Context, []string) ([][]float32, error) { return [][]float32{v}, nil })
	for i := 0; i < 2; i++ {
		c, m := metrics.Start(ctx, 0)
		results, err := p.Search(c, "Проход загромождён предметами", 12)
		if err != nil || m.SearchMode != "hybrid" || len(results) == 0 || m.CacheHit != (i == 1) || !strings.Contains(results[0].Text, "б) размещать мебель") {
			t.Fatalf("гибридный поиск: %s %v", m.SearchMode, err)
		}
		t.Logf("кеш %t, SQL векторов %s, SQL по словам %s", m.CacheHit, m.SQL, m.Lexical)
	}
}
