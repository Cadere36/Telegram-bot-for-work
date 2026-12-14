package botapp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"pb-bot/internal/rag"
)

func TestPhotoSources(t *testing.T) {
	chunks := []rag.Chunk{
		{Source: "ППР 1479", Text: "Контекст: 27. Общие условия:\nб) первая норма, см. п. 99.\nг) другая норма.\n28. Второе требование.\n29. Утратил силу с 2023 года."},
		{Source: "ППР 1479", Text: "в) нет родителя.\nСм. пункт 7."},
		{Source: "СП 484.1311500.2020 СИСТЕМЫ", Text: "6.6.7 Условие.\n6.6.8. Исключения."},
		{Source: "ГОСТ Р 59642-2021. Национальный стандарт Россий", Text: "Контекст: 4.1.7.3 Проверка:\n- элемент."},
		{Source: "Федеральный закон от 22.07.2008 N 123-ФЗ (ред.", Text: "Контекст: Статья 12. Название | 3. Список:\n1) элемент.\nСтатья 13. Следующая."},
		{Source: "СП 1.13130.2020", Text: "Контекст: 4.1 Правило…\nв тексте упомянут п. 28."},
		{Source: "Приказ МЧС России от 01.01.2020 N 123 О порядке", Text: "8. Тест."},
		{Source: "Пожарные стандарты", Text: "99. Нет точного обозначения."},
	}
	body, refs := photoContext(chunks)
	if !strings.Contains(body, "[R1] [ППР РФ № 1479]\n27. Общие условия:\nб)") || !strings.Contains(body, "[R3] [ППР РФ № 1479]\n28.") || !strings.Contains(body, "Исключения.") {
		t.Fatal(body)
	}
	want := map[string]string{
		"R1":  "ППР РФ № 1479, подп. «б» п. 27",
		"R2":  "ППР РФ № 1479, подп. «г» п. 27",
		"R3":  "ППР РФ № 1479, п. 28",
		"R4":  "СП 484.1311500.2020, п. 6.6.7",
		"R5":  "СП 484.1311500.2020, п. 6.6.8",
		"R6":  "ГОСТ Р 59642-2021, п. 4.1.7.3",
		"R7":  "Федеральный закон № 123-ФЗ, ст. 12",
		"R8":  "Федеральный закон № 123-ФЗ, п. 1 ч. 3 ст. 12",
		"R9":  "Федеральный закон № 123-ФЗ, ст. 13",
		"R10": "Приказ МЧС России от 01.01.2020 N 123, п. 8",
	}
	if len(refs) != len(want) {
		t.Fatalf("%v", refs)
	}
	for id, v := range want {
		if refs[id].citation != v {
			t.Errorf("%s %s != %s", id, refs[id].citation, v)
		}
	}
	if got := photoSourceName(chunks[3].Source); got != "ГОСТ Р 59642-2021" {
		t.Fatal(got)
	}
}

func TestPhotoPromptEvidence(t *testing.T) {
	for _, session := range []bool{false, true} {
		for _, bad := range []string{"В тексте есть п. 27.", "б) потерян родитель.", "27. Утратил силу.", "27. Начало…", "Контекст: 27. Условия…\nб) потерян конец условия.", "Раздел 3\n33 метра."} {
			if _, _, err := photoPrompt([]rag.Chunk{{Source: "ППР 1479", Text: bad}}, session); !errors.Is(err, errPhotoSources) {
				t.Fatal(bad, err)
			}
		}
		prompt, refs, err := photoPrompt([]rag.Chunk{{Source: "ППР 1479", Text: "Контекст: 27. Вводная строка:\nб) условие."}}, session)
		if err != nil || !strings.Contains(prompt, "[R1] [ППР РФ № 1479]\n27. Вводная строка:\nб)") || len(refs) != 1 || strings.Contains(prompt, "Сессия.") != session {
			t.Fatal(prompt, refs, err)
		}
	}
}

func photoJSON(t *testing.T, items ...photoItem) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"items": items, "question": "Каково назначение двери?"})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestPhotoAnswer(t *testing.T) {
	refs := photoSources{"R1": {citation: "ППР РФ № 1479, подп. «б» п. 27"}, "R2": {citation: "ППР РФ № 1479, п. 28"}}
	item := photoItem{Fact: "Часть прохода занята.", Condition: "Если это путь эвакуации, учитывать исключения.", Rule: "Суть требования.", Refs: []string{"R1", "R2", "R1"}, Action: "Проверить на месте."}
	missing := photoItem{Fact: "На стене прибор.", Condition: "Неизвестен тип."}
	raw := photoJSON(t, item, missing)
	for _, session := range []bool{false, true} {
		answer, err := photoAnswer("```json\n"+raw+"\n```", refs, session)
		if err != nil || strings.Contains(answer, "?") != session || strings.Contains(answer, "R1") {
			t.Fatal(answer, err)
		}
		for _, part := range []string{item.Fact, item.Condition, item.Rule, item.Action, refs["R1"].citation, refs["R2"].citation, missing.Fact, missing.Condition, "нет прямого основания", assessmentNote} {
			if strings.Count(answer, part) != 1 {
				t.Errorf("потеря или дубль %q: %s", part, answer)
			}
		}
	}
	// Сохраняем целые замечания, не сокращаем до лимита Telegram.
	long := item
	long.Condition = strings.Repeat("важное условие. ", 360) + "последнее исключение."
	answer, err := photoAnswer(photoJSON(t, long), refs, false)
	if err != nil || !strings.Contains(answer, long.Condition) || !strings.Contains(answer, refs["R2"].citation) || len(splitReply(answer)) < 2 {
		t.Fatal(err)
	}
}

func TestPhotoRejectsBrokenFindings(t *testing.T) {
	refs := photoSources{"R1": {citation: "документ, п. 27"}}
	item := photoItem{Fact: "Признак.", Condition: "Условие.", Rule: "Требование.", Refs: []string{"R1"}, Action: "Осмотр."}
	for _, mutate := range []func(*photoItem){
		func(x *photoItem) { x.Refs = []string{"R1", "R98"} },
		func(x *photoItem) { x.Refs = nil },
		func(x *photoItem) { x.Condition = "" },
		func(x *photoItem) { x.Action = "" },
		func(x *photoItem) { x.Rule = "см. п. 999" },
		func(x *photoItem) { x.Action = "ГОСТ 1234-56" },
		func(x *photoItem) { x.Fact = "�" },
		func(x *photoItem) { x.Rule = "https://invalid.invalid" },
	} {
		bad := item
		mutate(&bad)
		if answer, err := photoAnswer(photoJSON(t, bad), refs, false); !errors.Is(err, errPhotoFormat) || answer != "" {
			t.Fatal(answer, err)
		}
		answer, err := photoAnswer(photoJSON(t, item, bad), refs, false)
		if err != nil || strings.Count(answer, refs["R1"].citation) != 1 || !strings.Contains(answer, "Оценка неполная") || strings.Contains(answer, "999") {
			t.Fatal(answer, err)
		}
	}
	for _, raw := range []string{"Простой ответ", "{}", photoJSON(t, item) + "{}", photoJSON(t, item) + "обрыв", `{"items":[`} {
		if ans, err := photoAnswer(raw, refs, true); ans != "" || err == nil {
			t.Fatal(raw)
		}
	}
}

func TestPhotoUnnumberedList(t *testing.T) {
	_, refs := photoContext([]rag.Chunk{
		{Source: "СП 484.1311500.2020", Text: "Контекст: 6.6.6 Предыдущая норма.\n6.6.7 Условия:\nдоля от 40 %;\nразмер более 10 мм.\n6.6.8 Следующий раздел."},
	})
	if len(refs) != 3 || refs["R2"].citation != "СП 484.1311500.2020, п. 6.6.7" || strings.Contains(refs["R1"].body, "40") || strings.Contains(refs["R2"].body, "6.6.8") {
		t.Fatal(refs)
	}
	item := photoItem{Fact: "Наблюдение.", Condition: "Условиe.", Rule: "Проверить 40% и 10 мм.", Refs: []string{"R1"}, Action: "Сверить."}
	if _, ok := item.format(refs); ok {
		t.Fatal("числа из другого пункта")
	}
	item.Refs = []string{"[R2]"}
	if s, ok := item.format(refs); !ok || !strings.Contains(s, "п. 6.6.7") {
		t.Fatal(s)
	}
	for _, bad := range []string{"41 %", "110 мм", "0,40 %", "10 м", "10 см"} {
		item.Rule = bad
		if _, ok := item.format(refs); ok {
			t.Fatal(bad)
		}
	}
}

func TestPhotoBadItemDoesNotHideOthers(t *testing.T) {
	refs := photoSources{"R1": {citation: "Документ, п. 12"}}
	s, err := photoAnswer(`{"items":[{"fact":"Факт","condition":"Условие","rule":"Требование","refs":["R1"],"action":"Действие"},{"refs":42}]}`, refs, false)
	if err != nil || !strings.Contains(s, "п. 12") || !strings.Contains(s, "Оценка неполная") {
		t.Fatal(s, err)
	}
}
