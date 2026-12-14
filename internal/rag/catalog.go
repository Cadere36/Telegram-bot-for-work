package rag

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"pb-bot/internal/store"
)

//go:embed catalog.json
var builtIn []byte

// Все группы обязательны. Внутри группы достаточно одного префикса
// или одной последовательности префиксов. Правило задаёт поиск, а не вывод.
type rule struct {
	ID     string     `json:"id"`
	All    [][]string `json:"all"`
	Terms  string     `json:"terms"`
	Source string     `json:"source"`
	Point  int        `json:"point,omitempty"`
}
type catalog []rule

func parseCatalog(data []byte) (catalog, error) {
	var c catalog
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF || len(c) == 0 || len(c) > 500 {
		return nil, fmt.Errorf("ожидался один список из 1–500 правил")
	}
	ids := map[string]bool{}
	for i, r := range c {
		if strings.TrimSpace(r.ID) == "" || ids[r.ID] || len(r.All) == 0 || len(words(r.Terms)) < 2 || strings.TrimSpace(r.Source) == "" || r.Point < 0 || r.Point > 9999 {
			return nil, fmt.Errorf("ошибка в правиле %d", i+1)
		}
		ids[r.ID] = true
		for _, group := range r.All {
			if len(group) == 0 {
				return nil, fmt.Errorf("пустая группа в %s", r.ID)
			}
			for _, pattern := range group {
				if len(words(pattern)) == 0 || pattern != strings.ToLower(pattern) {
					return nil, fmt.Errorf("некорректный признак в %s", r.ID)
				}
			}
		}
	}
	return c, nil
}

// OpenSearcher загружает пользовательский справочник при запуске.
// Смена файла и перезапуск не требуют сборки или переиндексации.
func OpenSearcher(st *store.Store, e Embedder) (*PgSearcher, error) {
	data := builtIn
	if path := os.Getenv("PB_SEARCH_CATALOG"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		data = b
	}
	c, err := parseCatalog(data)
	if err != nil {
		return nil, err
	}
	return &PgSearcher{store: st, embedder: e, embedTimeout: defaultEmbedTimeout, rules: c}, nil
}

func matches(tokens []string, pattern string) bool {
	ps := strings.Fields(pattern)
	if len(ps) == 0 {
		return false
	}
next:
	for i := 0; i+len(ps) <= len(tokens); i++ {
		for j, p := range ps {
			if !matchesPrefix(tokens, i+j, p) {
				continue next
			}
		}
		return true
	}
	return false
}

// Для коротких корней учитываем омонимы, иначе «проходит кабель» и
// «дверная коробка» поднимают в выдаче правила о загромождении путей.
// Полный текст остаётся доступен лексическому и векторному поиску.
func matchesPrefix(tokens []string, i int, prefix string) bool {
	word := tokens[i]
	if !strings.HasPrefix(word, prefix) {
		return false
	}
	switch prefix {
	case "проход":
		switch word {
		case "проход", "прохода", "проходу", "проходом", "проходе", "проходы", "проходов", "проходам", "проходами", "проходах":
			return true
		}
		return false
	case "двер":
		return !strings.HasPrefix(word, "дверц")
	case "проем":
		// В потолке может быть проём под коммуникации.
		for _, t := range tokens {
			if strings.HasPrefix(t, "потол") {
				return false
			}
		}
	case "коробк":
		if i > 0 {
			for _, stem := range []string{"дверн", "распределит", "распаеч", "монтажн", "клеммн", "соединительн"} {
				if strings.HasPrefix(tokens[i-1], stem) {
					return false
				}
			}
		}
		if i+1 < len(tokens) && strings.HasPrefix(tokens[i+1], "двер") {
			return false
		}
		// «Полотно в коробке», «от коробки до доводчика».
		if word == "коробке" || word == "коробки" && i > 0 && (tokens[i-1] == "от" || tokens[i-1] == "угла" || tokens[i-1] == "угол") {
			return false
		}
	}
	return true
}

var channelNames = strings.NewReplacer("ё", "е", "кабель-канал", "короб", "кабель–канал", "короб", "кабельный канал", "короб", "кабель канал", "короб")

func (c catalog) find(s string) ([]store.TextQuery, []string) {
	var qs []store.TextQuery
	var ids []string
	// Кабель-канал виден и без проводов. Не добавляем по нему тему прокладки.
	s = channelNames.Replace(s)
	tokens := words(s)
nextRule:
	for _, r := range c {
		for _, anyOf := range r.All {
			ok := false
			for _, prefix := range anyOf {
				if matches(tokens, prefix) {
					ok = true
					break
				}
			}
			if !ok {
				continue nextRule
			}
		}
		qs = append(qs, store.TextQuery{Phrase: r.Terms, SourcePrefix: r.Source, Point: r.Point})
		ids = append(ids, r.ID)
		if len(qs) == 6 {
			break
		}
	}
	return qs, ids
}
