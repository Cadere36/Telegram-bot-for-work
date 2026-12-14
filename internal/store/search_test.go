package store

import (
	"strings"
	"testing"
)

func TestRestoreHeading(t *testing.T) {
	const body = "Контекст: Приложение N 2 | 2. Кабельные сооружения…\nсписок"
	const prev = "Лишняя строка\nПримечания: 1. Обозначения.\n2. Кабельные сооружения (за исключением перечисленных):"
	got := restoreHeading(body, prev)
	if !strings.Contains(got, "Примечания:") || !strings.Contains(got, "за исключением") || !strings.HasSuffix(got, "\nсписок") || strings.Contains(got, "Лишняя") {
		t.Fatal(got)
	}
	for _, s := range []string{"", "3. Другая глава", "2. Кабельные сооружения…"} {
		if restoreHeading(body, s) != body {
			t.Fatal("чужой заголовок", s)
		}
	}
}
