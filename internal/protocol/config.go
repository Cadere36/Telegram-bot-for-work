// Package protocol собирает протокол заседания антитеррористической рабочей
// группы (АРГ): пошаговый опрос в боте, оформление решений моделью,
// проверки по Регламенту АРГ и сборка файла .docx.
package protocol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Роли участников в составе АРГ (как в приказе о составе).
const (
	RoleLeader    = "leader"    // руководитель АРГ
	RoleDeputy    = "deputy"    // заместитель руководителя
	RoleMember    = "member"    // член АРГ
	RoleSecretary = "secretary" // секретарь
)

// Member — участник АРГ. Name пишется в виде «И.О. Фамилия».
type Member struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Position string `json:"position"`
}

// Signature — блок подписи или утверждения: строки должности и «И.О. Фамилия».
type Signature struct {
	Lines []string `json:"lines"`
	Name  string   `json:"name"`
}

// PlanItem — вопросы плана работы АРГ на один месяц.
type PlanItem struct {
	Month     int      `json:"month"`
	Questions []string `json:"questions"`
}

// Config — настройки протокола, лежат в файле на компьютере/сервере владельца.
type Config struct {
	Members  []Member   `json:"members"`
	City     string     `json:"city"`
	Approver Signature  `json:"approver"`
	Signer   Signature  `json:"signer"`
	Plan     []PlanItem `json:"plan"`
	// StateFile — файл счётчика номеров. По умолчанию рядом с конфигом.
	StateFile string `json:"state_file"`

	dir string
}

// LoadConfig читает и проверяет файл настроек.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("разбор %s: %w", path, err)
	}
	c.dir = filepath.Dir(path)
	if c.City == "" {
		c.City = "г. Москва"
	}
	if c.StateFile == "" {
		c.StateFile = filepath.Join(c.dir, "protocol_state.json")
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate проверяет, что состав описан полностью.
func (c *Config) Validate() error {
	leaders, secs := 0, 0
	for i, m := range c.Members {
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("members[%d]: пустое имя", i)
		}
		if strings.Contains(m.Name, "Фамилия") {
			return fmt.Errorf("members[%d]: в имени остался шаблон %q — впишите настоящую фамилию", i, m.Name)
		}
		switch m.Role {
		case RoleLeader:
			leaders++
		case RoleSecretary:
			secs++
		case RoleDeputy, RoleMember:
		default:
			return fmt.Errorf("members[%d] (%s): неизвестная роль %q (нужно leader, deputy, member или secretary)", i, m.Name, m.Role)
		}
	}
	if leaders != 1 {
		return fmt.Errorf("в составе должен быть ровно один руководитель (role=leader), сейчас %d", leaders)
	}
	if secs != 1 {
		return fmt.Errorf("в составе должен быть ровно один секретарь (role=secretary), сейчас %d", secs)
	}
	if len(c.Members) < 3 {
		return fmt.Errorf("в составе меньше трёх человек")
	}
	for _, p := range c.Plan {
		if p.Month < 1 || p.Month > 12 {
			return fmt.Errorf("plan: месяц %d вне диапазона 1-12", p.Month)
		}
	}
	if len(c.Signer.Lines) == 0 || c.Signer.Name == "" {
		return fmt.Errorf("signer: заполните lines и name")
	}
	if len(c.Approver.Lines) == 0 || c.Approver.Name == "" {
		return fmt.Errorf("approver: заполните lines и name")
	}
	return nil
}

// RoleTitle — как роль пишется в тексте протокола.
func RoleTitle(role string, plural bool) string {
	switch role {
	case RoleLeader:
		return "руководитель АРГ"
	case RoleDeputy:
		if plural {
			return "заместители руководителя АРГ"
		}
		return "заместитель руководителя АРГ"
	case RoleSecretary:
		return "секретарь АРГ"
	}
	if plural {
		return "члены АРГ"
	}
	return "член АРГ"
}

// PlanFor возвращает вопросы плана на месяц.
func (c *Config) PlanFor(month int) []string {
	for _, p := range c.Plan {
		if p.Month == month {
			return p.Questions
		}
	}
	return nil
}

var stateMu sync.Mutex

// state — счётчик номеров протоколов по годам.
type state struct {
	Last map[string]int `json:"last"`
}

func (c *Config) readState() state {
	s := state{Last: map[string]int{}}
	if b, err := os.ReadFile(c.StateFile); err == nil {
		_ = json.Unmarshal(b, &s)
		if s.Last == nil {
			s.Last = map[string]int{}
		}
	}
	return s
}

// NextNumber — следующий свободный номер протокола в году.
func (c *Config) NextNumber(year int) int {
	stateMu.Lock()
	defer stateMu.Unlock()
	return c.readState().Last[fmt.Sprint(year)] + 1
}

// CommitNumber запоминает использованный номер.
func (c *Config) CommitNumber(year, n int) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	s := c.readState()
	k := fmt.Sprint(year)
	if n > s.Last[k] {
		s.Last[k] = n
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(c.StateFile, b, 0o644)
}
