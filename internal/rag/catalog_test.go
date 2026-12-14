package rag

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pb-bot/internal/metrics"
	"pb-bot/internal/store"
)

func TestCatalogMatches(t *testing.T) {
	c, err := parseCatalog(builtIn)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ q, want string }{
		{"План эвакуации за мебелью", "plan-visible"},
		{"Над подвесным потолком свисают кабели", "wire-base"},
		{"Коридор заставлен ящиками", "way-objects"},
		{"В дверном проёме сложены панели", "door-objects"},
		{"Разъединена тяга доводчика", "door-close"},
		{"Как часто нужна перекатка пожарных рукавов?", "hose-roll"},
		{"На какой высоте размещают огнетушитель?", "ext-placement"},
		{"У входа огнетушителя и пожарного шкафа в кадре не видно.\nПроверь фото на соответствие требованиям пожарной безопасности.", ""},
		{"Заседание по планированию мероприятий", ""},
		{"На стене проложен кабель-канал", ""},
		{"На стене розеточная колодка с тремя розетками", ""},
		{"Дверь открыта, на ней ручка с замком", ""},
		{"Выход заперт на ключ", "door-lock"},
		{"Разбита розетка", "socket"},
		{"За коробом на стене свисают оголённые провода", "wire-insulation"},
		{"Серый металлический шкаф и надпись «пожарная безопасность»", ""},
	} {
		_, ids := c.find(observations(tc.q))
		if tc.want == "" && len(ids) != 0 || tc.want != "" && !slices.Contains(ids, tc.want) {
			t.Errorf("%q: %v, ожидалось %s", tc.q, ids, tc.want)
		}
	}
}
func TestCatalogOverride(t *testing.T) {
	f := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv("PB_SEARCH_CATALOG", f)
	if _, err := OpenSearcher(nil, nil); err == nil {
		t.Fatal("файл не найден")
	}
	if err := os.WriteFile(f, []byte(`[{"id":"demo","all":[["макет"]],"source":"Тест","terms":"два слова"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := OpenSearcher(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, ids := p.rules.find("макеты")
	if len(ids) != 1 || ids[0] != "demo" {
		t.Fatal(ids)
	}
	for _, s := range []string{"[]", "null", "[{}]", `[{"wrong":1}]`, string(builtIn) + "{}"} {
		if _, err := parseCatalog([]byte(s)); err == nil {
			t.Fatal(s)
		}
	}
}
func TestCatalogWithVector(t *testing.T) {
	t.Setenv("PB_SEARCH_CATALOG", "")
	p, err := OpenSearcher(nil, embedFunc(func(context.Context, []string) ([][]float32, error) { return [][]float32{{1}}, nil }))
	if err != nil {
		t.Fatal(err)
	}
	p.store = fakeDB{local: []store.ChunkResult{{Source: "ППР", Text: "27. ..."}}, vector: []store.ChunkResult{{Source: "СП", Text: "фрагмент"}}}
	ctx, m := metrics.Start(context.Background(), 0)
	got, err := p.Search(ctx, "узкий проход занят предметами которые стоят прямо на полу по всей длине стены около окна", 2)
	if err != nil || len(got) != 2 || got[0].Source != "ППР" || m.Categories == 0 || m.SearchMode != "hybrid" || p.embedTimeout != 3*time.Second {
		t.Fatal(got, err, m)
	}
}

func TestEgressFalseMatches(t *testing.T) {
	c, err := parseCatalog(builtIn)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"Подвесной потолок открыт, виден пустой проём. Свисают кабели. Шкаф с дверцей. На передней панели индикатор. Ниже проходит кабель-канал. На полу предмет.", false},
		{"Дверное полотно в коробке, слева от коробки трещина. Отсоединена тяга доводчика.", false},
		{"Дверная коробка и доводчик", false},
		{"На полотне доводчик. Откос и стена около угла коробки с неровной отделкой", false},
		{"В потолке проём. Свисают кабели. У шкафа панель с розетками. Внизу рядом с проёмом расположен датчик", false},
		{"У двери распределительная коробка", false},
		{"Дверца шкафа, на панели лампочка", false},
		{"Вдоль стены проходят провода, рядом предметы", false},
		{"В проходах стоят коробки", true},
		{"Картонная коробка у двери", true},
		{"Дверная коробка, к двери прислонены панели", true},
		{"Дверца открыта, коробки загромождают проход", true},
	} {
		_, ids := c.find(observations(tc.query))
		if got := slices.Contains(ids, "door-objects") || slices.Contains(ids, "way-objects"); got != tc.want {
			t.Errorf("%s: %v", tc.query, ids)
		}
	}
}
