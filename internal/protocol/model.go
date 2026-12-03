package protocol

import (
	"fmt"
	"strings"
	"time"
)

// Action — одно поручение в решении.
type Action struct {
	Text         string `json:"text"`
	DeadlineDate string `json:"deadline_date"` // YYYY-MM-DD, если срок — конкретная дата
	DeadlineText string `json:"deadline_text"` // «постоянно», «в течение года» и т.п.
}

// Item — поручения одному исполнителю (Executor может быть пустым).
type Item struct {
	Executor string   `json:"executor"`
	Actions  []Action `json:"actions"`
}

// Decision — оформленное решение по вопросу.
type Decision struct {
	Summary    string `json:"summary"`     // что рассматривалось, из слов пользователя
	AcceptInfo bool   `json:"accept_info"` // «принять к сведению» без поручений
	Items      []Item `json:"items"`
}

// Votes — итоги голосования.
type Votes struct {
	For, Against, Abstain int
}

// Question — вопрос повестки.
type Question struct {
	Title     string
	Reporters string
	Raw       string // что написал пользователь
	Votes     *Votes // nil — оставить прочерки
	Dissent   string // особое мнение, "" — нет
	Decision  Decision
}

// Protocol — всё, что нужно для сборки файла.
type Protocol struct {
	Number    string // «2/2026»
	Date      time.Time
	Mode      string // «очный» / «заочный»
	Chair     Member
	Present   []Member // присутствовали, без председателя
	Guests    []string
	Questions []Question
}

var monthsGen = [...]string{"", "января", "февраля", "марта", "апреля", "мая", "июня",
	"июля", "августа", "сентября", "октября", "ноября", "декабря"}

var monthsNom = [...]string{"", "январь", "февраль", "март", "апрель", "май", "июнь",
	"июль", "август", "сентябрь", "октябрь", "ноябрь", "декабрь"}

// LongDate — «14» апреля 2026 г.
func LongDate(t time.Time) string {
	return fmt.Sprintf("«%02d» %s %d г.", t.Day(), monthsGen[t.Month()], t.Year())
}

// ShortDate — 14.04.2026.
func ShortDate(t time.Time) string { return t.Format("02.01.2006") }

func joinNames(ms []Member) string {
	var n []string
	for _, m := range ms {
		n = append(n, m.Name)
	}
	return strings.Join(n, ", ")
}

// PresentLine — текст строки «Присутствовали».
func PresentLine(ms []Member) string {
	var parts []string
	for _, role := range []string{RoleSecretary, RoleDeputy, RoleMember, RoleLeader} {
		var g []Member
		for _, m := range ms {
			if m.Role == role {
				g = append(g, m)
			}
		}
		if len(g) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s – %s", joinNames(g), RoleTitle(role, len(g) > 1)))
	}
	return strings.Join(parts, "; ") + "."
}
