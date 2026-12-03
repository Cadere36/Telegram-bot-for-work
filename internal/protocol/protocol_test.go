package protocol

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeAsk struct{ out string }

func (f fakeAsk) AskText(ctx context.Context, s, q string) (string, error) { return f.out, nil }

func testCfg(t *testing.T) *Config {
	t.Helper()
	b, err := os.ReadFile("../../protocol_config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "protocol_config.json")
	// в примере стоят шаблонные фамилии «Фамилия1…» — проверка Validate на слово «Фамилия» их отвергнет
	s := strings.NewReplacer("Фамилия1", "Иванов", "Фамилия2", "Петров", "Фамилия3", "Сидоров", "Фамилия4", "Кузнецов",
		"Фамилия5", "Попов", "Фамилия6", "Орлов", "Фамилия7", "Волков", "Фамилия8", "Зайцев", "И.О.", "А.Б.").Replace(string(b))
	os.WriteFile(p, []byte(s), 0o644)
	c, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestExampleConfigRejectedUntilFilled(t *testing.T) {
	_, err := LoadConfig("../../protocol_config.example.json")
	if err == nil || !strings.Contains(err.Error(), "шаблон") {
		t.Fatalf("ожидали отказ из-за шаблонных фамилий, получили %v", err)
	}
}

func TestWizardFlow(t *testing.T) {
	cfg := testCfg(t)
	now := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	ask := fakeAsk{`{"summary":"Заслушан доклад.","accept_info":false,"items":[
	 {"executor":"Управлению комплексной безопасности","actions":[
	   {"text":"Провести внеплановые инструктажи","deadline_date":"2026-10-27","deadline_text":""},
	   {"text":"Проверить системы оповещения","deadline_date":"2025-10-27","deadline_text":""},
	   {"text":"Направить письмо","deadline_date":"","deadline_text":"постоянно"}]}]}`}
	w := NewWizard(cfg, ask, func() time.Time { return now })
	steps := []struct{ in, want string }{
		{"21.10.2026", "дата ещё не наступила"},
		{"17.10.2026", "очный или заочный"},
		{"очное", "Кто председательствовал"},
		{"8", "Выберите другого"},
		{"2", "Кто ещё присутствовал"},
		{"1", "Кворума нет"},
		{"все", "кворум есть"},
		{"нет", "Номер протокола: 1/2026"},
		{"да", "По плану АРГ на октябрь"},
		{"1", "Кто докладывал"},
		{"3, Сидоров", "Что обсуждали"},
		{"Провели инструктажи до 27 октября", "Итоги голосования"},
		{"9 0 0", "больше числа присутствовавших"},
		{"7 0 1", "особое мнение"},
		{"нет", "Вопросов в протоколе: 1"},
		{"нет", "Проверьте"},
	}
	for i, s := range steps {
		r, res, done := w.Handle(context.Background(), s.in)
		if !strings.Contains(r, s.want) || res != nil || done {
			t.Fatalf("шаг %d (%q): ответ %q, ждали %q", i, s.in, r, s.want)
		}
	}
	r, res, done := w.Handle(context.Background(), "да")
	if !done || res == nil {
		t.Fatalf("не собрался: %q", r)
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "раньше даты заседания") {
		t.Errorf("нет предупреждения про срок 2025: %s", joined)
	}
	if !strings.Contains(joined, "не названы в вашем тексте") && !strings.Contains(joined, "раньше") {
		t.Errorf("ожидали предупреждения: %s", joined)
	}
	if !strings.Contains(joined, "пяти дней") {
		// 17.10 → 20.10: три дня, предупреждения быть не должно
	} else {
		t.Errorf("лишнее предупреждение про 5 дней: %s", joined)
	}
	if cfg.NextNumber(2026) != 2 {
		t.Errorf("счётчик не сдвинулся")
	}
	os.WriteFile(os.Getenv("OUT_DOCX"), res.Docx, 0o644)
	if !strings.Contains(res.Filename, "1-2026") {
		t.Errorf("имя файла %q", res.Filename)
	}
}

func TestCheckDecision(t *testing.T) {
	meeting := time.Date(2026, 4, 14, 0, 0, 0, 0, time.UTC)
	d := Decision{Items: []Item{{Executor: "Управлению комплексной безопасности", Actions: []Action{
		{Text: "Провести проверку до 25 числа", DeadlineDate: "2026-04-25"},
		{Text: "Принять меры", DeadlineDate: "2025-04-25"},
		{Text: "Провести 3 тренировки", DeadlineDate: "2026-05-01"},
	}}}}
	got, w := CheckDecision(d, "Управление КБ проверит всё до 25 апреля, ещё 2 тренировки до 1 мая", meeting)
	a := got.Items[0].Actions
	if a[0].DeadlineDate == "" {
		t.Errorf("корректный срок испорчен: %+v", a[0])
	}
	if a[1].DeadlineDate != "" || a[1].DeadlineText != placeholderDeadline {
		t.Errorf("срок прошлого года не заменён: %+v", a[1])
	}
	if a[2].DeadlineDate == "" {
		t.Errorf("срок 1 мая корректен: %+v", a[2])
	}
	j := strings.Join(w, "|")
	if !strings.Contains(j, "число 3") {
		t.Errorf("не поймали выдуманное число 3: %s", j)
	}
}

func TestSelection(t *testing.T) {
	g, err := parseSelection("все кроме 3, 5", 8)
	if err != nil || len(g) != 6 {
		t.Fatalf("%v %v", g, err)
	}
	if _, err := parseSelection("9", 8); err == nil {
		t.Fatal("9 из 8 должно быть ошибкой")
	}
}
