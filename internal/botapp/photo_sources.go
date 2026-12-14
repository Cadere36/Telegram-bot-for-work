package botapp

import (
	"fmt"
	"regexp"
	"strings"

	"pb-bot/internal/rag"
)

// ID имеют смысл только внутри одного ответа. Номер из перекрёстной
// ссылки в середине абзаца сам по себе не становится основанием.
type photoEvidence struct {
	citation string
	body     string
}
type photoSources map[string]photoEvidence

var (
	standardName = regexp.MustCompile(`^((?:СП\s+\d+(?:\.\d+)+(?:-\d{4})?|ГОСТ(?:\s+(?:Р|ИСО|МЭК|EN|IEC|ISO|ЕН))*\s+\d+(?:\.\d+)*[-–](?:\d{2}|\d{4})))(?:[.,_\s(]|$)`)
	actName      = regexp.MustCompile(`^((?:Постановление Правительства РФ|Приказ [А-Яа-яЁё ]+|Указ Президента РФ) от \d{2}\.\d{2}\.\d{4} (?:N|№)\s*\d+[а-яА-Я-]*)(?:[.,\s(]|$)`)
	lawNumber    = regexp.MustCompile(`(?:^|[\s№])(\d+-ФЗ)(?:[.,\s(]|$)`)
	articleHead  = regexp.MustCompile(`^Статья\s+(\d+(?:\.\d+)*)\.?(?:\s|$)`)
	pointHead    = regexp.MustCompile(`^([А-Я]\.)?(\d+(?:\.\d+)*)(\.?)\s+\S`)
	subHead      = regexp.MustCompile(`^([а-яё]|\d+)\)\s+\S`)
	sectionHead  = regexp.MustCompile(`^(?:Приложение|Глава|Раздел|Таблица|Рисунок|Примечани[ея])(?:\s|$)|^[IVXLCDM]+\.\s`)
)

func photoSourceName(source string) string {
	name := strings.Join(strings.Fields(source), " ")
	switch name {
	case "ППР 1479", "ППР РФ № 1479", "ППР РФ №1479":
		return "ППР РФ № 1479"
	}
	for _, re := range []*regexp.Regexp{standardName, actName} {
		if m := re.FindStringSubmatch(name); m != nil {
			return m[1]
		}
	}
	if strings.HasPrefix(name, "Федеральный закон") || strings.HasPrefix(name, "ФЗ ") {
		if m := lawNumber.FindStringSubmatch(name); m != nil {
			return "Федеральный закон № " + m[1]
		}
	}
	// В базе встречаются обрезанные заголовки без номера документа.
	return ""
}

type photoLocation struct {
	article string
	point   string
}

// Читаем заголовки в том же порядке, что и chunker.Split.
// Не переносим родителя между фрагментами даже одного документа.
func (loc *photoLocation) read(line string, law bool) string {
	switch {
	case sectionHead.MatchString(line):
		*loc = photoLocation{}
		return ""
	case articleHead.MatchString(line):
		*loc = photoLocation{article: "ст. " + articleHead.FindStringSubmatch(line)[1]}
		return loc.article
	case pointHead.MatchString(line):
		m := pointHead.FindStringSubmatch(line)
		loc.point = ""
		if m[3] == "" && m[1] == "" && !strings.Contains(m[2], ".") {
			return ""
		}
		if law {
			if loc.article == "" {
				return ""
			}
			loc.point = "ч. " + m[2] + " " + loc.article
		} else {
			loc.point = "п. " + m[1] + m[2]
		}
		return loc.point
	case loc.point != "" && subHead.MatchString(line):
		key := subHead.FindStringSubmatch(line)[1]
		if key[0] >= '0' && key[0] <= '9' {
			if law {
				return "п. " + key + " " + loc.point
			}
			return "подп. " + key + " " + loc.point
		}
		return "подп. «" + key + "» " + loc.point
	}
	return ""
}

// Каждый абзац относится только к своему заголовку. Ненумерованные
// условия после двоеточия входят в тот же пункт. Для буквенных
// подпунктов повторяем вводную строку, чтобы сохранить смысл запрета.
func photoContext(chunks []rag.Chunk) (string, photoSources) {
	refs := make(photoSources)
	var out strings.Builder
	for _, ch := range chunks {
		name := photoSourceName(ch.Source)
		if name == "" {
			continue
		}
		law := strings.HasPrefix(name, "Федеральный закон")
		var loc photoLocation
		var active, intro, body string
		flush := func() {
			if active != "" && body != "" && !strings.HasSuffix(body, ":") {
				id := fmt.Sprintf("R%d", len(refs)+1)
				refs[id] = photoEvidence{name + ", " + active, body}
				fmt.Fprintf(&out, "\n[%s] [%s]\n%s\n", id, name, body)
			}
			active, body = "", ""
		}
		for _, raw := range strings.Split(ch.Text, "\n") {
			line := strings.Join(strings.Fields(raw), " ")
			if line == "" {
				continue
			}
			parts := []string{line}
			if rest, ok := strings.CutPrefix(line, "Контекст: "); ok {
				flush()
				loc, intro = photoLocation{}, ""
				parts = strings.Split(rest, " | ")
			}
			for _, part := range parts {
				sub := subHead.MatchString(part)
				header := pointHead.MatchString(part) || articleHead.MatchString(part) || sectionHead.MatchString(part)
				if header || sub {
					flush()
				}
				if header {
					intro = ""
				}
				if strings.HasSuffix(part, "…") || strings.ContainsRune(part, '�') ||
					strings.Contains(part, "Утратил силу") || strings.Contains(part, "Утратила силу") || strings.Contains(part, "Утратило силу") {
					loc = photoLocation{}
					active, body, intro = "", "", ""
					continue
				}
				if label := loc.read(part, law); label != "" {
					active, body = label, part
					if sub && intro != "" {
						body = intro + "\n" + part
					}
					if header && strings.HasSuffix(part, ":") {
						intro = part
					}
				} else if !sub && !header && active != "" {
					body += "\n" + part
				}
			}
		}
		flush()
	}
	return out.String(), refs
}

// Числа с единицами (включая проценты) сверяем с выбранными абзацами,
// исключая номера пунктов, даты правок и соседние фрагменты.
var measure = regexp.MustCompile(`(\d+(?:[.,]\d+)?\s*(?:%|мм|см|м²|м³|м2|м3|мин|сек|кг|кВт|м|ч))(?:$|[^\p{L}\d])`)

func measures(s string) []string {
	var values []string
	for _, match := range measure.FindAllStringSubmatch(s, -1) {
		value := match[1]
		values = append(values, strings.ReplaceAll(strings.Join(strings.Fields(value), ""), ",", "."))
	}
	return values
}

func (refs photoSources) supports(ids []string, text string) bool {
	bounds := measures(text)
	if len(bounds) == 0 {
		return true
	}
	known := map[string]bool{}
	for _, id := range ids {
		for _, value := range measures(refs[id].body) {
			known[value] = true
		}
	}
	for _, v := range bounds {
		if !known[v] {
			return false
		}
	}
	return true
}
