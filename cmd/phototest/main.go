// Команда phototest проверяет снимки локально. Флаг -run включает платный
// анализ через Polza с сохранением ответа и нормативных фрагментов в JSONL.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pb-bot/internal/botapp"
	"pb-bot/internal/config"
	"pb-bot/internal/metrics"
	"pb-bot/internal/polza"
	"pb-bot/internal/rag"
	"pb-bot/internal/store"
)

type photo struct {
	Path      string `json:"file"`
	Hash      string `json:"sha256"`
	MediaType string `json:"media_type"`
}

type result struct {
	SearchMode     string `json:"search_mode"`
	LexicalMS      int64  `json:"lexical_ms"`
	SemanticFailed bool   `json:"semantic_failed"`
	Categories     int    `json:"categories"`
	photo
	botapp.PhotoReview
	Model            string   `json:"model"`
	DurationMS       int64    `json:"duration_ms"`
	DescriptionMS    int64    `json:"description_ms"`
	EmbeddingMS      int64    `json:"embedding_ms"`
	SQLMS            int64    `json:"sql_ms"`
	GenerationMS     int64    `json:"generation_ms"`
	CostRub          *float64 `json:"cost_rub"`
	Calls            int      `json:"calls"`
	PricedCalls      int      `json:"priced_calls"`
	KnownCostRub     float64  `json:"known_cost_rub"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	Error            string   `json:"error,omitempty"`
}

func main() {
	dir := flag.String("dir", "", "папка с фотографиями")
	limit := flag.Int("limit", 5, "максимальное количество разных снимков")
	run := flag.Bool("run", false, "отправить снимки и контекст в Polza, расходует баланс")
	keepGoing := flag.Bool("keep-going", false, "после ошибки анализа продолжать с новым снимком без повторов")
	out := flag.String("out", "", "новый файл JSONL для результатов анализа")
	flag.Parse()
	if *dir == "" || *limit < 1 || (*run && *out == "") {
		flag.Usage()
		os.Exit(2)
	}
	photos, err := collect(*dir, *limit)
	if err != nil {
		log.Fatal(err)
	}
	if len(photos) == 0 {
		log.Fatal("не найдено фотографий JPEG, JFIF или PNG")
	}
	fmt.Printf("Отобрано уникальных снимков: %d\n", len(photos))
	if !*run {
		fmt.Println("Локальная проверка завершена. Вызовов API: 0.")
		return
	}
	if err := runBatch(photos, *out, *keepGoing); err != nil {
		log.Fatal(err)
	}
}

func collect(dir string, limit int) ([]photo, error) {
	var photos []photo
	seen := make(map[string]bool)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".jpg", ".jpeg", ".jfif", ".png":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		if seen[digest] {
			return nil
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		mime := http.DetectContentType(data)
		if mime != "image/jpeg" && mime != "image/png" {
			return fmt.Errorf("неизвестный тип %s", path)
		}
		fmt.Printf("%d. %s %dx%d %s\n", len(photos)+1, filepath.Base(path), img.Bounds().Dx(), img.Bounds().Dy(), mime)
		photos = append(photos, photo{Path: path, Hash: digest, MediaType: mime})
		seen[digest] = true
		if len(photos) == limit {
			return filepath.SkipAll
		}
		return nil
	})
	return photos, err
}

func runBatch(photos []photo, out string, keepGoing bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.LLMProvider != "polza" || cfg.DatabaseURL == "" {
		return fmt.Errorf("для теста нужны LLM_PROVIDER=polza и DATABASE_URL")
	}
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("не удалось открыть базу нормативных документов")
	}
	defer st.Close()
	client := polza.New(cfg.PolzaAPIKey, cfg.PolzaModel)
	searcher, err := rag.OpenSearcher(st, client)
	if err != nil {
		return fmt.Errorf("справочник поиска: %w", err)
	}
	app := botapp.New(nil, client, searcher, st, cfg.AllowedUserIDs)
	// Не перезаписываем уже оплаченные результаты при случайном повторе команды.
	file, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	failed := 0
	for _, p := range photos {
		data, err := os.ReadFile(p.Path)
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != p.Hash {
			return fmt.Errorf("снимок изменился: %s", p.Path)
		}
		entry, err := analyze(app, p, data, cfg.PolzaModel)
		if writeErr := encoder.Encode(entry); writeErr != nil {
			return writeErr
		}
		if syncErr := file.Sync(); syncErr != nil {
			return syncErr
		}
		if err != nil {
			if !keepGoing {
				return fmt.Errorf("остановка на файле %s: %w", filepath.Base(p.Path), err)
			}
			failed++
			log.Printf("не удалось обработать %s", filepath.Base(p.Path))
		}
	}
	if failed > 0 {
		return fmt.Errorf("ошибки анализа на %d из %d снимков, подробности в журнале", failed, len(photos))
	}
	return nil
}

func analyze(app *botapp.App, p photo, data []byte, model string) (result, error) {
	parent, m := metrics.Start(context.Background(), 0)
	m.Mode = "photo_test"
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	review, err := app.AnalyzePhoto(ctx, botapp.DefaultPhotoQuestion, data, p.MediaType)
	entry := result{SearchMode: m.SearchMode, LexicalMS: m.Lexical.Milliseconds(), SemanticFailed: m.SemanticFailed, Categories: m.Categories, photo: p, PhotoReview: review, Model: model, DurationMS: time.Since(m.Started).Milliseconds(),
		DescriptionMS: m.Photo.Milliseconds(), EmbeddingMS: m.Embedding.Milliseconds(), SQLMS: m.SQL.Milliseconds(),
		GenerationMS: m.Generation.Milliseconds(), Calls: m.Calls, PricedCalls: m.PricedCalls, KnownCostRub: m.CostRub,
		PromptTokens: m.PromptTokens, CompletionTokens: m.CompletionTokens}
	if m.PricedCalls == m.Calls {
		entry.CostRub = &m.CostRub
	}
	if err != nil {
		entry.Error = err.Error()
	} else {
		m.Result = "ok"
	}
	m.Log()
	return entry, err
}
