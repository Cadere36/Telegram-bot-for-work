package rag

import (
	"strings"
	"unicode"

	"pb-bot/internal/store"
)

// Отрицательные перечисления из описания снимка иначе уводят поиск
// к оборудованию, которое вне кадра. Сам вопрос пользователя сохраняем.
func observations(query string) string {
	lines := strings.Split(strings.ToLower(query), "\n")
	var keep []string
	for i, line := range lines {
		if strings.HasPrefix(line, "проверь фото на соответствие требованиям пожарной безопасности") {
			continue
		}
		if i == len(lines)-1 {
			keep = append(keep, line)
			continue
		}
		for _, part := range strings.Split(line, ";") {
			if strings.Contains(part, "на фото не видно") || strings.Contains(part, "в кадре не видно") || strings.Contains(part, "в кадре нет") || strings.Contains(part, "на фото нет") {
				continue
			}
			keep = append(keep, part)
		}
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Строгий поиск с логическим «И». Не даём случайному общему слову
// из длинного описания стать единственным основанием для ответа.
func keywords(query string) []store.TextQuery {
	var terms []string
	seen := map[string]bool{}
	for _, w := range words(query) {
		if len([]rune(w)) < 3 || seen[w] {
			continue
		}
		switch w {
		case "как", "где", "когда", "что", "какая", "какие", "какой", "каков", "какую", "каких", "каком", "какова", "каковы", "нужно", "нужны", "надо", "можно", "должен", "должна", "должны", "через", "часто", "сколько", "раз", "для", "или", "при", "это", "требования", "требование", "согласно", "есть", "пожалуйста", "расскажи", "подскажи", "покажи", "фото", "видно", "видны", "виден", "кадре", "проверь", "проверить", "нарушение", "нарушения", "быть", "каким", "какими", "перед", "после", "между", "находится", "расположен", "рядом":
			continue
		}
		seen[w] = true
		terms = append(terms, w)
		if len(terms) > 10 {
			return nil
		}
	}
	if len(terms) < 2 {
		return nil
	}
	return []store.TextQuery{{Phrase: strings.Join(terms, " ")}}
}
