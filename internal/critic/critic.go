package critic

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type Chunk struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

type Issue struct {
	Quote    string `json:"quote"`
	Problem  string `json:"problem"`
	Evidence string `json:"evidence,omitempty"`
}

type Verdict struct {
	OK     bool    `json:"ok"`
	Issues []Issue `json:"issues"`
}

type Asker interface {
	AskText(ctx context.Context, systemPrompt, question string) (string, error)
}

var (
	reRef = regexp.MustCompile(`(?i)(?:п\.|пп\.|пункт[а-я]*|ст\.|стать[яиюе]|раздел[а-я]*|приложени[ея])\s*(?:N\s*)?(\d+(?:\.\d+)*)`)
	reDoc = regexp.MustCompile(`(?:ГОСТ\s+(?:Р\s+)?|СП\s+|СНиП\s+|ППР\s+)(\d[\d.\-]*\d)`)
	reNum = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*(мм|см|м²|м2|м|кг|мин|секунд|минут|метр[а-я]*|лет|ч|МПа|лк|%)(?:[^\p{L}]|$)`)
)

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func HasNumber(text, num string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], num)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(num)
		prevOK := i == 0 || !(isDigit(text[i-1]) || (text[i-1] == '.' && i > 1 && isDigit(text[i-2])))
		nextOK := end >= len(text) || !(isDigit(text[end]) || (text[end] == '.' && end+1 < len(text) && isDigit(text[end+1])))
		if prevOK && nextOK {
			return true
		}
		from = i + 1
	}
}

func alltext(chunks []Chunk) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(c.Source)
		b.WriteString("\n")
		b.WriteString(c.Text)
		b.WriteString("\n")
	}
	return b.String()
}

func CheckRefs(answer string, chunks []Chunk) []Issue {
	all := alltext(chunks)
	var out []Issue
	seen := map[string]bool{}
	add := func(q, p string) {
		if !seen[q] {
			seen[q] = true
			out = append(out, Issue{Quote: q, Problem: p, Evidence: "нет во фрагментах"})
		}
	}
	for _, m := range reRef.FindAllStringSubmatch(answer, -1) {
		if !HasNumber(all, m[1]) {
			add(strings.TrimSpace(m[0]), "номер не встречается ни в одном найденном фрагменте")
		}
	}
	for _, m := range reDoc.FindAllStringSubmatch(answer, -1) {
		core := strings.TrimRight(m[1], ".-")
		if !strings.Contains(all, core) {
			add(strings.TrimSpace(m[0]), "документ не найден среди фрагментов")
		}
	}
	for _, m := range reNum.FindAllStringSubmatch(answer, -1) {
		n := m[1]
		alt := strings.NewReplacer(",", ".").Replace(n)
		alt2 := strings.NewReplacer(".", ",").Replace(n)
		if !HasNumber(all, n) && !HasNumber(all, alt) && !HasNumber(all, alt2) {
			add(strings.TrimSpace(m[1]+" "+m[2]), "значение не встречается во фрагментах")
		}
	}
	return out
}

const systemPrompt = `Ты — проверяющий ответов ассистента по пожарной безопасности. Тебе дают вопрос, найденные фрагменты нормативных документов (с номерами), ответ ассистента и список подозрений от автоматической проверки.

Проверяй ТОЛЬКО соответствие ответа фрагментам. Полноту ответа не оценивай.
Ошибка — это:
1. Ссылка на документ, статью, пункт или подпункт, которых нет во фрагментах, или номер не совпадает с фрагментом.
2. Число, единица, срок, расстояние, высота, количество, отличающиеся от фрагмента.
3. Требование приписано не тому документу.
4. Утверждение, поданное как норма, которого нет во фрагментах.
5. Искажение смысла: «запрещается» и «допускается», «не менее» и «не более» перепутаны.

Ошибкой НЕ считай: описание того, что видно на фото; рекомендации по устранению без ссылки на норму; фразу «номер пункта не виден»; осторожные «проверить на месте»; закрывающую фразу про предварительную оценку; краткий пересказ нормы близко к тексту.
Подозрения автоматической проверки могут быть ложными (например, номер указан в другой форме) — проверь их по фрагментам сам.

Ответь ТОЛЬКО JSON без пояснений вокруг:
{"ok": true|false, "issues": [{"quote": "дословная цитата из ответа", "problem": "что не так", "evidence": "номер фрагмента или 'нет во фрагментах'"}]}
Если ошибок нет: {"ok": true, "issues": []}.`

func userMessage(question string, chunks []Chunk, answer string, hints []Issue) string {
	var b strings.Builder
	b.WriteString("ВОПРОС:\n" + question + "\n\nФРАГМЕНТЫ:\n")
	for i, c := range chunks {
		fmt.Fprintf(&b, "[%d] %s\n%s\n\n", i+1, c.Source, c.Text)
	}
	b.WriteString("ОТВЕТ АССИСТЕНТА:\n" + answer + "\n\nПОДОЗРЕНИЯ АВТОМАТИЧЕСКОЙ ПРОВЕРКИ:\n")
	if len(hints) == 0 {
		b.WriteString("нет\n")
	}
	for _, h := range hints {
		fmt.Fprintf(&b, "- «%s»: %s\n", h.Quote, h.Problem)
	}
	return b.String()
}

func Review(ctx context.Context, a Asker, question string, chunks []Chunk, answer string, hints []Issue) (Verdict, error) {
	raw, err := a.AskText(ctx, systemPrompt, userMessage(question, chunks, answer, hints))
	if err != nil {
		return Verdict{}, err
	}
	return ParseVerdict(raw)
}

func ParseVerdict(raw string) (Verdict, error) {
	i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if i < 0 || j <= i {
		return Verdict{}, fmt.Errorf("в ответе критика нет JSON: %.200s", raw)
	}
	var v Verdict
	if err := json.Unmarshal([]byte(raw[i:j+1]), &v); err != nil {
		return Verdict{}, fmt.Errorf("JSON критика: %w: %.200s", err, raw)
	}
	if len(v.Issues) > 0 {
		v.OK = false
	}
	return v, nil
}

const ReviseSystem = `Ниже — твой предыдущий ответ и замечания проверяющего. Перепиши ответ, исправив только то, что указано в замечаниях: убери или поправь ссылки и числа, которых нет во фрагментах. Если номер пункта во фрагменте не виден, так и напиши. Структуру, стиль и закрывающую фразу сохрани. Выведи только исправленный ответ.`

func ReviseUser(question, answer string, issues []Issue) string {
	var b strings.Builder
	b.WriteString("ВОПРОС:\n" + question + "\n\nТВОЙ ОТВЕТ:\n" + answer + "\n\nЗАМЕЧАНИЯ:\n")
	for _, is := range issues {
		fmt.Fprintf(&b, "- «%s»: %s (%s)\n", is.Quote, is.Problem, is.Evidence)
	}
	return b.String()
}