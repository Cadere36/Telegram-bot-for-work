package protocol

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type step int

const (
	stDate step = iota
	stMode
	stChair
	stPresent
	stGuests
	stNumber
	stPlan
	stQTitle
	stQReporters
	stQRaw
	stQVotes
	stQDissent
	stMore
	stConfirm
)

// Result — готовый протокол.
type Result struct {
	Docx     []byte
	Filename string
	Warnings []string
}

// Wizard — пошаговый опрос одного чата. Не потокобезопасен: вызывающий
// должен сериализовать вызовы для чата.
type Wizard struct {
	cfg        *Config
	ask        Asker
	now        func() time.Time
	step       step
	p          Protocol
	plan       []string // вопросы плана, ещё не разобранные
	cur        *Question
	LastActive time.Time
	// чтобы помнить, какие вопросы не из плана
	offPlan map[string]bool
	number  int
}

// NewWizard начинает опрос.
func NewWizard(cfg *Config, ask Asker, now func() time.Time) *Wizard {
	if now == nil {
		now = time.Now
	}
	return &Wizard{cfg: cfg, ask: ask, now: now, offPlan: map[string]bool{}, LastActive: now()}
}

const cancelHint = "\n(Отменить: «отмена».)"

// Start — первый вопрос.
func (w *Wizard) Start() string {
	return "Оформляем протокол заседания АРГ." + cancelHint + "\n\nКакая дата заседания? Формат ДД.ММ.ГГГГ, например 14.04.2026."
}

func (w *Wizard) membersList() string {
	var sb strings.Builder
	for i, m := range w.cfg.Members {
		fmt.Fprintf(&sb, "%d. %s — %s\n", i+1, m.Name, RoleTitle(m.Role, false))
	}
	return sb.String()
}

// Handle обрабатывает очередное сообщение. done=true — опрос завершён
// (отменён или собран файл; res не nil только во втором случае).
func (w *Wizard) Handle(ctx context.Context, text string) (reply string, res *Result, done bool) {
	w.LastActive = w.now()
	text = strings.TrimSpace(text)
	if strings.EqualFold(strings.Trim(text, ".!"), "отмена") {
		return "Отменил. Ничего не сохранено.", nil, true
	}
	if text == "" {
		return "Нужен текстовый ответ.", nil, false
	}

	switch w.step {
	case stDate:
		d, err := time.ParseInLocation("02.01.2006", text, w.now().Location())
		if err != nil {
			return "Не понял дату. Нужен формат ДД.ММ.ГГГГ, например 14.04.2026.", nil, false
		}
		today := w.now()
		td := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, d.Location())
		if d.After(td) {
			return "Эта дата ещё не наступила. Протокол оформляют после заседания. Введите дату заседания.", nil, false
		}
		if d.Year() < today.Year()-1 {
			return fmt.Sprintf("Дата %s слишком давняя. Проверьте год.", ShortDate(d)), nil, false
		}
		w.p.Date = d
		w.step = stMode
		return "Режим проведения: очный или заочный?", nil, false

	case stMode:
		l := strings.ToLower(text)
		switch {
		case strings.HasPrefix(l, "оч"):
			w.p.Mode = "очный"
		case strings.HasPrefix(l, "заоч"):
			w.p.Mode = "заочный"
		default:
			return "Ответьте «очный» или «заочный».", nil, false
		}
		w.step = stChair
		return "Кто председательствовал? Номер из списка:\n" + w.membersList(), nil, false

	case stChair:
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > len(w.cfg.Members) {
			return "Нужен номер из списка:\n" + w.membersList(), nil, false
		}
		m := w.cfg.Members[n-1]
		if m.Role == RoleSecretary || m.Role == RoleMember {
			return "Председательствует руководитель АРГ или его заместитель (Регламент, п. 4.6). Выберите другого.\n" + w.membersList(), nil, false
		}
		w.p.Chair = m
		w.step = stPresent
		return fmt.Sprintf("Председатель: %s.\nКто ещё присутствовал? Номера через запятую, «все» или «все кроме 3,5».\n%s", m.Name, w.membersList()), nil, false

	case stPresent:
		idx, err := parseSelection(text, len(w.cfg.Members))
		if err != nil {
			return err.Error() + "\n" + w.membersList(), nil, false
		}
		var present []Member
		for _, i := range idx {
			m := w.cfg.Members[i-1]
			if m.Name == w.p.Chair.Name {
				continue
			}
			present = append(present, m)
		}
		total := len(present) + 1 // с председателем
		if total*2 <= len(w.cfg.Members) {
			return fmt.Sprintf("Присутствует %d из %d. Заседание правомочно, если присутствует больше половины членов (Регламент, п. 4.5). Кворума нет, протокол не оформляю. Проверьте список.", total, len(w.cfg.Members)), nil, false
		}
		w.p.Present = present
		var warn string
		hasSec := false
		for _, m := range present {
			if m.Role == RoleSecretary {
				hasSec = true
			}
		}
		if !hasSec && w.p.Chair.Role != RoleSecretary {
			warn = "\nСекретаря в списке присутствовавших нет — проверьте."
		}
		w.step = stGuests
		return fmt.Sprintf("Присутствуют %d из %d, кворум есть.%s\nПриглашённые (ФИО через запятую) или «нет».", total, len(w.cfg.Members), warn), nil, false

	case stGuests:
		if !isNo(text) {
			for _, g := range strings.Split(text, ",") {
				if g = strings.TrimSpace(g); g != "" {
					w.p.Guests = append(w.p.Guests, g)
				}
			}
		}
		w.number = w.cfg.NextNumber(w.p.Date.Year())
		w.step = stNumber
		return fmt.Sprintf("Номер протокола: %d/%d. Подходит? «да» или напишите другой номер.", w.number, w.p.Date.Year()), nil, false

	case stNumber:
		if !isYes(text) {
			n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(text, "/", 2)[0]))
			if err != nil || n < 1 {
				return "Нужно число (номер в этом году) или «да».", nil, false
			}
			w.number = n
		}
		w.p.Number = fmt.Sprintf("%d/%d", w.number, w.p.Date.Year())
		if pl := w.cfg.PlanFor(int(w.p.Date.Month())); len(pl) > 0 {
			var sb strings.Builder
			fmt.Fprintf(&sb, "По плану АРГ на %s есть вопросы:\n", monthsNom[w.p.Date.Month()])
			for i, q := range pl {
				fmt.Fprintf(&sb, "%d. %s\n", i+1, q)
			}
			sb.WriteString("Какие рассматривались? Номера через запятую, «все» или «нет» (если только вне плана).")
			w.step = stPlan
			return sb.String(), nil, false
		}
		w.step = stQTitle
		return "В плане на этот месяц вопросов нет. Введите формулировку первого вопроса повестки.", nil, false

	case stPlan:
		pl := w.cfg.PlanFor(int(w.p.Date.Month()))
		if isNo(text) {
			w.step = stQTitle
			return "Введите формулировку вопроса повестки.", nil, false
		}
		idx, err := parseSelection(text, len(pl))
		if err != nil {
			return err.Error(), nil, false
		}
		for _, i := range idx {
			w.plan = append(w.plan, pl[i-1])
		}
		return w.nextPlanned(), nil, false

	case stQTitle:
		t := strings.Trim(text, "«» ")
		w.offPlan[t] = true
		w.cur = &Question{Title: t}
		w.step = stQReporters
		return w.reportersPrompt(), nil, false

	case stQReporters:
		w.cur.Reporters = w.parseReporters(text)
		w.step = stQRaw
		return "Что обсуждали и что решили? Напишите своими словами: поручения, исполнители, сроки. Если доклад просто приняли к сведению — так и напишите. Я оформлю, ничего не добавляя от себя.", nil, false

	case stQRaw:
		w.cur.Raw = text
		w.step = stQVotes
		return "Итоги голосования: три числа «за против воздержался», например 5 0 0. Если не хотите заполнять — «-» (останутся прочерки).", nil, false

	case stQVotes:
		if text == "-" || isNo(text) {
			w.cur.Votes = nil
		} else {
			v, err := parseVotes(text)
			if err != nil {
				return err.Error(), nil, false
			}
			if v.For+v.Against+v.Abstain > len(w.p.Present)+1 {
				return fmt.Sprintf("Сумма голосов %d больше числа присутствовавших (%d). Проверьте.", v.For+v.Against+v.Abstain, len(w.p.Present)+1), nil, false
			}
			w.cur.Votes = &v
		}
		w.step = stQDissent
		return "Было ли особое мнение (Регламент, п. 4.9)? Напишите, кто выразил, или «нет».", nil, false

	case stQDissent:
		if !isNo(text) {
			w.cur.Dissent = text
		}
		w.p.Questions = append(w.p.Questions, *w.cur)
		w.cur = nil
		if len(w.plan) > 0 {
			return w.nextPlanned(), nil, false
		}
		w.step = stMore
		return fmt.Sprintf("Вопросов в протоколе: %d. Есть ещё вопросы (вне плана)? «да» или «нет».", len(w.p.Questions)), nil, false

	case stMore:
		if isYes(text) {
			w.step = stQTitle
			return "Введите формулировку вопроса повестки.", nil, false
		}
		if !isNo(text) {
			return "Ответьте «да» или «нет».", nil, false
		}
		if len(w.p.Questions) == 0 {
			w.step = stQTitle
			return "В протоколе должен быть хотя бы один вопрос. Введите формулировку.", nil, false
		}
		w.step = stConfirm
		return w.summary(), nil, false

	case stConfirm:
		if !isYes(text) {
			return "Ответьте «да», чтобы оформить, или «отмена», чтобы начать заново командой /protocol.", nil, false
		}
		return w.finish(ctx)
	}
	return "Что-то пошло не так, начните заново: /protocol", nil, true
}

func (w *Wizard) nextPlanned() string {
	t := w.plan[0]
	w.plan = w.plan[1:]
	w.cur = &Question{Title: t}
	w.step = stQReporters
	return fmt.Sprintf("Вопрос «%s».\n%s", t, w.reportersPrompt())
}

func (w *Wizard) reportersPrompt() string {
	return fmt.Sprintf("Кто докладывал? Номера из списка через запятую или ФИО текстом, «-» если не указывать.\n%s", w.membersList())
}

func (w *Wizard) parseReporters(text string) string {
	if text == "-" || isNo(text) {
		return ""
	}
	var out []string
	for _, tok := range strings.Split(text, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= len(w.cfg.Members) {
			out = append(out, w.cfg.Members[n-1].Name)
		} else {
			out = append(out, tok)
		}
	}
	return strings.Join(out, ", ")
}

func (w *Wizard) summary() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Проверьте:\nПротокол № %s от %s, %s.\nПредседатель: %s.\nПрисутствуют: %d из %d.\n", w.p.Number, ShortDate(w.p.Date), w.p.Mode, w.p.Chair.Name, len(w.p.Present)+1, len(w.cfg.Members))
	for i, q := range w.p.Questions {
		fmt.Fprintf(&sb, "Вопрос %d: %s\n", i+1, q.Title)
	}
	sb.WriteString("\nОформляю? «да» — собрать файл (займёт около минуты), «отмена» — выйти.")
	return sb.String()
}

func (w *Wizard) finish(ctx context.Context) (string, *Result, bool) {
	var warns []string
	for i := range w.p.Questions {
		q := &w.p.Questions[i]
		d, ws, err := FormatDecision(ctx, w.ask, *q, w.p.Date)
		if err != nil {
			return fmt.Sprintf("Не получилось оформить вопрос %d: %v. Попробуйте ответить «да» ещё раз.", i+1, err), nil, false
		}
		q.Decision = d
		for _, x := range ws {
			warns = append(warns, fmt.Sprintf("Вопрос %d: %s", i+1, x))
		}
		if w.offPlan[q.Title] && len(w.cfg.PlanFor(int(w.p.Date.Month()))) > 0 {
			warns = append(warns, fmt.Sprintf("Вопрос %d не из плана на месяц — допустимо по решению руководителя АРГ (Регламент, п. 2.3).", i+1))
		}
	}
	today := w.now()
	if today.Sub(w.p.Date) > 5*24*time.Hour {
		warns = append(warns, "С заседания прошло больше пяти дней, а протокол готовится в пятидневный срок (Регламент, п. 5.1).")
	}
	docx, err := Render(&w.p, w.cfg)
	if err != nil {
		return "Не удалось собрать файл: " + err.Error(), nil, true
	}
	n, _ := strconv.Atoi(strings.SplitN(w.p.Number, "/", 2)[0])
	if err := w.cfg.CommitNumber(w.p.Date.Year(), n); err != nil {
		warns = append(warns, "Не удалось сохранить счётчик номеров: "+err.Error())
	}
	name := fmt.Sprintf("Протокол АРГ %s от %s.docx", strings.Replace(w.p.Number, "/", "-", 1), ShortDate(w.p.Date))
	return "Готово, проект протокола во вложении. Прочитайте его целиком: подписывает и утверждает человек.", &Result{Docx: docx, Filename: name, Warnings: warns}, true
}

var reSep = regexp.MustCompile(`[,\s;]+`)

// parseSelection разбирает «1,3,4», «все», «все кроме 3,5».
func parseSelection(text string, n int) ([]int, error) {
	l := strings.ToLower(strings.TrimSpace(text))
	except := map[int]bool{}
	all := false
	switch {
	case strings.HasPrefix(l, "все"):
		all = true
		rest := strings.TrimSpace(strings.TrimPrefix(l, "все"))
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "кроме"))
		if rest != "" {
			for _, t := range reSep.Split(rest, -1) {
				if t == "" {
					continue
				}
				v, err := strconv.Atoi(t)
				if err != nil || v < 1 || v > n {
					return nil, fmt.Errorf("Не понял «%s». Нужны номера от 1 до %d.", t, n)
				}
				except[v] = true
			}
		}
	}
	var out []int
	if all {
		for i := 1; i <= n; i++ {
			if !except[i] {
				out = append(out, i)
			}
		}
		return out, nil
	}
	seen := map[int]bool{}
	for _, t := range reSep.Split(l, -1) {
		if t == "" {
			continue
		}
		v, err := strconv.Atoi(t)
		if err != nil || v < 1 || v > n {
			return nil, fmt.Errorf("Не понял «%s». Нужны номера от 1 до %d через запятую, «все» или «все кроме 3,5».", t, n)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Никто не выбран.")
	}
	return out, nil
}

func parseVotes(text string) (Votes, error) {
	parts := regexp.MustCompile(`[\s/,;]+`).Split(strings.TrimSpace(text), -1)
	if len(parts) != 3 {
		return Votes{}, fmt.Errorf("Нужно три числа: за, против, воздержался. Например 5 0 0.")
	}
	var v [3]int
	for i, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return Votes{}, fmt.Errorf("Нужно три числа: за, против, воздержался. Например 5 0 0.")
		}
		v[i] = n
	}
	return Votes{For: v[0], Against: v[1], Abstain: v[2]}, nil
}

func isYes(s string) bool {
	l := strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!"))
	return l == "да" || l == "ок" || l == "ok" || l == "yes" || l == "верно" || l == "подходит"
}

func isNo(s string) bool {
	l := strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!"))
	return l == "нет" || l == "-" || l == "не было" || l == "никого"
}
