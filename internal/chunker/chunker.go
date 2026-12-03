// Package chunker режет текст на куски для индексации.
// Если кусок начинается не с заголовка статьи/пункта (например, с подпункта
// «з)» или части «1)»), в начало добавляется строка «Контекст: …» с
// заголовком родителя, чтобы по куску можно было назвать номер пункта.
package chunker

import (
	"regexp"
	"strings"
)

var (
	reArticle = regexp.MustCompile(`^(Статья|Глава|Раздел|Приложение)[\s\x{00A0}]+(N[\s\x{00A0}]*|№[\s\x{00A0}]*)?\d+`)
	rePoint   = regexp.MustCompile(`^\d+(\.\d+)*\.[\s\x{00A0}]*\S|^\d+(\.\d+)+[\s\x{00A0}]+\S`)
	reSub     = regexp.MustCompile(`^([а-яa-z]|\d+)\)[\s\x{00A0}]`)
)

const maxContextRunes = 150

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Split делит текст на куски не длиннее maxLen рун (без учёта строки
// «Контекст:»), стараясь резать по границам абзацев.
func Split(text string, maxLen int) []string {
	var chunks []string
	var cur strings.Builder
	curLen := 0
	var article, point string

	context := func() string {
		var parts []string
		if article != "" {
			parts = append(parts, article)
		}
		if point != "" {
			parts = append(parts, point)
		}
		return strings.Join(parts, " | ")
	}

	flush := func() {
		s := strings.TrimSpace(cur.String())
		if s != "" {
			chunks = append(chunks, s)
		}
		cur.Reset()
		curLen = 0
	}

	add := func(p string, isHeader bool) {
		if curLen == 0 && !isHeader {
			if c := context(); c != "" {
				cur.WriteString("Контекст: " + c + "\n")
			}
		}
		cur.WriteString(p)
		cur.WriteString("\n")
		curLen += len([]rune(p)) + 1
	}

	for _, line := range strings.Split(text, "\n") {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		isHeader := false
		switch {
		case reArticle.MatchString(p):
			article, point, isHeader = cut(p, maxContextRunes), "", true
		case reSub.MatchString(p):
			// подпункт — заголовок не обновляет
		case rePoint.MatchString(p):
			point, isHeader = cut(p, maxContextRunes), true
		}

		r := []rune(p)
		if len(r) > maxLen {
			if curLen > 0 {
				flush()
			}
			for i := 0; i < len(r); i += maxLen {
				end := i + maxLen
				if end > len(r) {
					end = len(r)
				}
				add(string(r[i:end]), isHeader && i == 0)
				flush()
			}
			continue
		}
		if curLen+len(r)+1 > maxLen && curLen > 0 {
			flush()
		}
		add(p, isHeader)
	}
	flush()
	return chunks
}