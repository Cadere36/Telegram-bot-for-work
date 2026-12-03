package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Asker — то, что нужно от языковой модели (llm.Client её реализует).
type Asker interface {
	AskText(ctx context.Context, systemPrompt, question string) (string, error)
}

const formatSystem = `Ты помогаешь секретарю антитеррористической рабочей группы оформить решение по вопросу повестки в протоколе.
Тебе дают: формулировку вопроса, дату заседания и свободный текст секретаря о том, что обсуждали и решили.

Твоя задача — только оформить сказанное секретарём деловым языком. Строгие правила:
1. Ничего не придумывай. Исполнители, поручения, сроки и числа берутся ТОЛЬКО из текста секретаря. Если срок не назван — оставь поля срока пустыми. Если исполнитель не назван — executor пустая строка.
2. Поручения формулируй в инфинитиве («Провести…», «Направить…», «Обеспечить…»), сохраняя смысл и все детали. Не сокращай, не обобщай, не добавляй лишних пунктов.
3. Если назван срок-дата («до 20 апреля», «до 20.04») — deadline_date в формате YYYY-MM-DD. Год — год заседания, если секретарь не назвал другой. Если срок словесный («постоянно», «в течение года», «в период проведения мероприятий», «незамедлительно») — deadline_text, дословно. Относительные сроки («через неделю») в дату не пересчитывай, пиши в deadline_text как сказано.
4. Если секретарь написал только, что доклад принят к сведению, или поручений нет — accept_info=true, items пустой список.
5. summary — одно-два предложения: что рассмотрено (по словам секретаря), без оценок. Если секретарь о рассмотренном ничего не сообщил — пустая строка.
6. Исполнителя пиши в дательном падеже, как в протоколах («Управлению комплексной безопасности», «Руководителям структурных подразделений»).
7. Ответ — только JSON без пояснений и без markdown:
{"summary":"","accept_info":false,"items":[{"executor":"","actions":[{"text":"","deadline_date":"","deadline_text":""}]}]}`

// FormatDecision просит модель оформить решение и сразу проверяет результат.
func FormatDecision(ctx context.Context, a Asker, q Question, meeting time.Time) (Decision, []string, error) {
	user := fmt.Sprintf("Вопрос: %s\nДата заседания: %s\nТекст секретаря:\n%s", q.Title, ShortDate(meeting), q.Raw)
	var d Decision
	var lastErr error
	for try := 0; try < 2; try++ {
		out, err := a.AskText(ctx, formatSystem, user)
		if err != nil {
			lastErr = err
			continue
		}
		if err := parseJSON(out, &d); err != nil {
			lastErr = err
			continue
		}
		d, warns := CheckDecision(d, q.Raw, meeting)
		return d, warns, nil
	}
	return Decision{}, nil, fmt.Errorf("не удалось оформить решение: %w", lastErr)
}

func parseJSON(s string, v any) error {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return fmt.Errorf("в ответе модели нет JSON")
	}
	return json.Unmarshal([]byte(s[i:j+1]), v)
}

func parseISO(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }

var reNum = regexp.MustCompile(`\d+`)

const placeholderDeadline = "[СРОК — ПРОВЕРИТЬ]"

// CheckDecision проверяет оформленное решение против исходного текста секретаря:
// сроки (дата настоящая, не раньше заседания, год, названа в тексте) и числа
// (каждое должно быть в тексте секретаря). Сомнительный срок заменяется
// заметной пометкой, чтобы он не ушёл в протокол молча.
func CheckDecision(d Decision, raw string, meeting time.Time) (Decision, []string) {
	var warns []string
	rawL := strings.ToLower(raw)
	rawNums := map[string]bool{}
	for _, n := range reNum.FindAllString(raw, -1) {
		rawNums[strings.TrimLeft(n, "0")] = true
	}
	day0 := time.Date(meeting.Year(), meeting.Month(), meeting.Day(), 0, 0, 0, 0, time.UTC)

	for i := range d.Items {
		it := &d.Items[i]
		if it.Executor != "" && !stemsInText(it.Executor, rawL) {
			warns = append(warns, fmt.Sprintf("исполнитель «%s» не назван в вашем тексте — проверьте", it.Executor))
		}
		for j := range it.Actions {
			a := &it.Actions[j]
			for _, n := range reNum.FindAllString(a.Text, -1) {
				if !rawNums[strings.TrimLeft(n, "0")] {
					warns = append(warns, fmt.Sprintf("в поручении есть число %s, которого нет в вашем тексте: «%s»", n, short(a.Text)))
				}
			}
			if a.DeadlineDate == "" {
				continue
			}
			t, err := parseISO(a.DeadlineDate)
			switch {
			case err != nil:
				warns = append(warns, fmt.Sprintf("срок %q не распознан у поручения «%s»", a.DeadlineDate, short(a.Text)))
			case t.Before(day0):
				warns = append(warns, fmt.Sprintf("срок %s раньше даты заседания %s у поручения «%s»", ShortDate(t), ShortDate(meeting), short(a.Text)))
				err = fmt.Errorf("bad")
			case t.Year() != meeting.Year() && t.Year() != meeting.Year()+1:
				warns = append(warns, fmt.Sprintf("срок %s: странный год у поручения «%s»", ShortDate(t), short(a.Text)))
				err = fmt.Errorf("bad")
			case !rawNums[fmt.Sprint(t.Day())] || !monthMentioned(rawL, t.Month()):
				warns = append(warns, fmt.Sprintf("срок %s: день или месяц не названы в вашем тексте (поручение «%s»)", ShortDate(t), short(a.Text)))
				err = fmt.Errorf("bad")
			}
			if err != nil {
				a.DeadlineDate, a.DeadlineText = "", placeholderDeadline
			}
		}
	}
	if !d.AcceptInfo && len(d.Items) == 0 {
		warns = append(warns, "поручений нет, но и «принять к сведению» не указано — проверьте текст решения")
	}
	return d, warns
}

func monthMentioned(rawL string, m time.Month) bool {
	stem := []rune(monthsGen[m])
	if len(stem) > 3 {
		stem = stem[:3]
	}
	if strings.Contains(rawL, string(stem)) {
		return true
	}
	mm := fmt.Sprintf("%02d", int(m))
	return strings.Contains(rawL, "."+mm) || strings.Contains(rawL, "/"+mm)
}

func stemsInText(phrase, textL string) bool {
	for _, w := range strings.Fields(strings.ToLower(phrase)) {
		r := []rune(strings.Trim(w, ",.;:«»()"))
		if len(r) < 4 {
			continue
		}
		if len(r) > 5 {
			r = r[:5]
		}
		if strings.Contains(textL, string(r)) {
			return true
		}
	}
	return false
}

func short(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return string(r)
}
