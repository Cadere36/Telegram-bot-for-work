package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pb-bot/internal/critic"
	"pb-bot/internal/polza"
)

type Case struct {
	ID       string         `json:"id"`
	Question string         `json:"question"`
	Chunks   []critic.Chunk `json:"chunks"`
	Answer   string         `json:"answer"`
}

type stat struct {
	okTotal, okPassed   int // верные ответы: сколько прошло
	badTotal, badCaught int // испорченные: сколько поймано
	errs                int
	dur                 time.Duration
	calls               int
}

func main() {
	dir := flag.String("cases", "cases", "папка с *.json")
	models := flag.String("models", "", "модели через запятую")
	flag.Parse()
	key := os.Getenv("POLZA_API_KEY")
	if key == "" || *models == "" {
		fmt.Println("нужны POLZA_API_KEY и -models")
		os.Exit(1)
	}
	files, _ := filepath.Glob(filepath.Join(*dir, "*.json"))
	var cases []Case
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var c Case
		if err := json.Unmarshal(data, &c); err != nil {
			fmt.Println("пропускаю", f, err)
			continue
		}
		if c.ID == "" {
			c.ID = strings.TrimSuffix(filepath.Base(f), ".json")
		}
		cases = append(cases, c)
	}
	fmt.Printf("случаев: %d\n\n", len(cases))

	// детерминированная проверка
	detOK, detTotal, detBad, detBadCaught := 0, 0, 0, 0
	for _, c := range cases {
		detTotal++
		if len(critic.CheckRefs(c.Answer, c.Chunks)) == 0 {
			detOK++
		} else {
			fmt.Printf("[код] %s: ложное срабатывание на верном ответе: %v\n", c.ID, critic.CheckRefs(c.Answer, c.Chunks))
		}
		for _, m := range critic.Mutate(c.Answer, c.Chunks) {
			detBad++
			if len(critic.CheckRefs(m.Answer, c.Chunks)) > 0 {
				detBadCaught++
			} else {
				fmt.Printf("[код] %s: не поймал %s (%s)\n", c.ID, m.Kind, m.Desc)
			}
		}
	}
	fmt.Printf("\nКОД (без модели): верные прошли %d/%d, испорченные пойманы %d/%d\n\n", detOK, detTotal, detBadCaught, detBad)

	ctx := context.Background()
	for _, model := range strings.Split(*models, ",") {
		model = strings.TrimSpace(model)
		cl := retryAsker{a: polza.New(key, model), tries: 4}
		var st stat
		byKind := map[string][2]int{}
		for _, c := range cases {
			hints := critic.CheckRefs(c.Answer, c.Chunks)
			run := func(ans string, hints []critic.Issue) (critic.Verdict, bool) {
				t0 := time.Now()
				v, err := critic.Review(ctx, cl, c.Question, c.Chunks, ans, hints)
				st.dur += time.Since(t0)
				st.calls++
				if err != nil {
					st.errs++
					fmt.Printf("[%s] %s ошибка: %v\n", model, c.ID, err)
					return v, false
				}
				return v, true
			}
			if v, ok := run(c.Answer, hints); ok {
				st.okTotal++
				if v.OK {
					st.okPassed++
				} else {
					fmt.Printf("[%s] %s: ложная тревога: %+v\n", model, c.ID, v.Issues)
				}
			}
			for _, m := range critic.Mutate(c.Answer, c.Chunks) {
				v, ok := run(m.Answer, critic.CheckRefs(m.Answer, c.Chunks))
				if !ok {
					continue
				}
				st.badTotal++
				k := byKind[m.Kind]
				k[1]++
				if !v.OK {
					st.badCaught++
					k[0]++
				} else {
					fmt.Printf("[%s] %s: пропустил %s (%s)\n", model, c.ID, m.Kind, m.Desc)
				}
				byKind[m.Kind] = k
			}
		}
		avg := time.Duration(0)
		if st.calls > 0 {
			avg = st.dur / time.Duration(st.calls)
		}
		fmt.Printf("\n=== %s ===\nверные прошли: %d/%d (ложных тревог %d)\nиспорченные пойманы: %d/%d\n", model, st.okPassed, st.okTotal, st.okTotal-st.okPassed, st.badCaught, st.badTotal)
		for k, v := range byKind {
			fmt.Printf("  %-7s %d/%d\n", k, v[0], v[1])
		}
		fmt.Printf("ошибок вызова: %d, среднее время: %s\n\n", st.errs, avg.Round(100*time.Millisecond))
	}
}

type retryAsker struct {
	a     critic.Asker
	tries int
}

func (r retryAsker) AskText(ctx context.Context, system, q string) (string, error) {
	var lastErr error
	for i := 0; i < r.tries; i++ {
		if i > 0 {
			time.Sleep(time.Duration(i) * 5 * time.Second)
		}
		out, err := r.a.AskText(ctx, system, q)
		if err == nil {
			return out, nil
		}
		lastErr = err
	}
	return "", lastErr
}