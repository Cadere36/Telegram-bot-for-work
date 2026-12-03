package protocol

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// Параметры страницы и шрифта взяты из прошлогодних протоколов АРГ:
// А4, поля 25/15/12.5/30 мм, Times New Roman 14.
const (
	textWidth = 9637 // ширина текста в twips: 11906 - 1418 - 851
	rightInd  = 5812 // отступ блока «УТВЕРЖДАЮ»
)

type run struct {
	text            string
	bold, italic    bool
	underline, tabs bool // tabs: перед текстом вставить табуляцию
}

type para struct {
	runs      []run
	align     string // left, center, both, right
	left      int
	firstLine int
	after     int // отступ после абзаца, twips
	keepNext  bool
	rightTab  bool
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (p para) xml() string {
	var sb strings.Builder
	sb.WriteString("<w:p><w:pPr>")
	if p.keepNext {
		sb.WriteString("<w:keepNext/>")
	}
	if p.rightTab {
		fmt.Fprintf(&sb, `<w:tabs><w:tab w:val="right" w:pos="%d"/></w:tabs>`, textWidth)
	}
	fmt.Fprintf(&sb, `<w:spacing w:before="0" w:after="%d"/>`, p.after)
	if p.left != 0 || p.firstLine != 0 {
		fmt.Fprintf(&sb, `<w:ind w:left="%d" w:firstLine="%d"/>`, p.left, p.firstLine)
	}
	if p.align != "" {
		fmt.Fprintf(&sb, `<w:jc w:val="%s"/>`, p.align)
	}
	sb.WriteString("</w:pPr>")
	for _, r := range p.runs {
		sb.WriteString("<w:r><w:rPr>")
		if r.bold {
			sb.WriteString("<w:b/><w:bCs/>")
		}
		if r.italic {
			sb.WriteString("<w:i/><w:iCs/>")
		}
		if r.underline {
			sb.WriteString(`<w:u w:val="single"/>`)
		}
		if strings.Contains(r.text, placeholderDeadline) {
			sb.WriteString(`<w:highlight w:val="yellow"/>`)
		}
		sb.WriteString("</w:rPr>")
		if r.tabs {
			sb.WriteString("<w:tab/>")
		}
		fmt.Fprintf(&sb, `<w:t xml:space="preserve">%s</w:t></w:r>`, esc(r.text))
	}
	sb.WriteString("</w:p>")
	return sb.String()
}

func plain(text string) []run { return []run{{text: text}} }

// Render собирает .docx протокола.
func Render(p *Protocol, cfg *Config) ([]byte, error) {
	var ps []para

	// Блок «УТВЕРЖДАЮ» справа.
	ps = append(ps, para{runs: []run{{text: "УТВЕРЖДАЮ", bold: true}}, left: rightInd})
	for _, l := range cfg.Approver.Lines {
		ps = append(ps, para{runs: plain(l), left: rightInd})
	}
	ps = append(ps, para{runs: plain("___________ " + cfg.Approver.Name), left: rightInd})
	ps = append(ps, para{runs: []run{{text: LongDate(p.Date), bold: true}}, left: rightInd, after: 240})

	// Заголовок.
	ps = append(ps, para{runs: []run{{text: "ПРОТОКОЛ № " + p.Number, bold: true}}, align: "center"})
	for _, l := range []string{
		"заседания антитеррористической рабочей группы",
		"Государственного бюджетного учреждения города Москвы",
		"«Мой социальный помощник»",
	} {
		ps = append(ps, para{runs: []run{{text: l, bold: true}}, align: "center"})
	}
	ps = append(ps, para{after: 120})

	ps = append(ps, para{runs: []run{{text: LongDate(p.Date)}, {text: cfg.City, tabs: true}}, rightTab: true, after: 120})

	lead := func(label, rest string) para {
		return para{runs: []run{{text: label, underline: true}, {text: rest}}, align: "both", firstLine: 709}
	}
	ps = append(ps, lead("Режим проведения:", " "+p.Mode+"."))
	chairPos := RoleTitle(p.Chair.Role, false)
	ps = append(ps, lead("Председатель:", fmt.Sprintf(" %s – %s ГБУ «МСП».", p.Chair.Name, chairPos)))
	ps = append(ps, lead("Присутствовали:", " "+PresentLine(p.Present)))
	if len(p.Guests) > 0 {
	g := strings.Join(p.Guests, ", ")
if !strings.HasSuffix(g, ".") {
	g += "."
}
ps = append(ps, lead("Приглашённые:", " "+g))
	}
	ps = append(ps, para{after: 120})

	ps = append(ps, para{runs: []run{{text: "ПОВЕСТКА ДНЯ:", bold: true}}, align: "center", after: 120, keepNext: true})

	for i, q := range p.Questions {
		n := i + 1
		ps = append(ps, para{runs: []run{{text: fmt.Sprintf("Вопрос № %d: «%s»", n, q.Title), bold: true}}, align: "both", firstLine: 709, keepNext: true})
		if q.Reporters != "" {
			ps = append(ps, para{runs: []run{{text: "(" + q.Reporters + ")", italic: true}}, align: "center", after: 120, keepNext: true})
		}
		ps = append(ps, decisionParas(q.Decision)...)

		ps = append(ps, para{runs: plain(fmt.Sprintf("Итоги голосования по вопросу № %d повестки дня:", n)), firstLine: 709, keepNext: true})
		v := "«За» – ___; «Против» – ___; «Воздержался» – ___."
		if q.Votes != nil {
			v = fmt.Sprintf("«За» – %d; «Против» – %d; «Воздержался» – %d.", q.Votes.For, q.Votes.Against, q.Votes.Abstain)
		}
		ps = append(ps, para{runs: plain(v), firstLine: 709, after: 120})
		ps = append(ps, para{runs: []run{{text: "Решили:", bold: true}, {text: " принять содержание и обоснование принятого антитеррористической рабочей группой ГБУ «МСП» решения."}}, align: "both", firstLine: 709, after: 120})
		if q.Dissent != "" {
			ps = append(ps, para{runs: plain("Особое мнение выразил: " + q.Dissent), align: "both", firstLine: 709, after: 120})
		}
	}

	// Подпись.
	ps = append(ps, para{after: 240})
	for i, l := range cfg.Signer.Lines {
		pp := para{runs: plain(l), keepNext: i < len(cfg.Signer.Lines)-1}
		if i == len(cfg.Signer.Lines)-1 {
			pp.runs = append(pp.runs, run{text: cfg.Signer.Name, tabs: true})
			pp.rightTab = true
		}
		ps = append(ps, pp)
	}

	var body strings.Builder
	for _, p := range ps {
		body.WriteString(p.xml())
	}
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="851" w:bottom="709" w:left="1418" w:header="709" w:footer="709" w:gutter="0"/></w:sectPr>` +
		`</w:body></w:document>`

	return zipDocx(doc)
}

func decisionParas(d Decision) []para {
	var ps []para
	just := func(t string) para { return para{runs: plain(t), align: "both", firstLine: 709, after: 60} }
	if d.AcceptInfo && len(d.Items) == 0 {
		if d.Summary != "" {
			ps = append(ps, just(d.Summary))
		}
		ps = append(ps, just("1. Доклад принять к сведению."))
		return ps
	}
	if d.Summary != "" {
		ps = append(ps, just(d.Summary))
	}
	if len(d.Items) > 0 {
		ps = append(ps, para{runs: []run{{text: "АРГ решила:"}}, firstLine: 709, after: 60, keepNext: true})
	}
	for i, it := range d.Items {
		n := i + 1
		if it.Executor != "" {
			ps = append(ps, para{runs: []run{{text: fmt.Sprintf("%d. %s:", n, it.Executor), bold: true}}, align: "both", firstLine: 709, after: 60, keepNext: true})
			for j, a := range it.Actions {
				ps = append(ps, just(fmt.Sprintf("%d.%d. %s", n, j+1, strings.TrimSpace(a.Text))))
				if t := deadlineText(a); t != "" {
					ps = append(ps, para{runs: []run{{text: "Срок исполнения: " + t, italic: true}}, firstLine: 709, after: 60})
				}
			}
			continue
		}
		for _, a := range it.Actions {
			ps = append(ps, just(fmt.Sprintf("%d. %s", n, strings.TrimSpace(a.Text))))
			if t := deadlineText(a); t != "" {
				ps = append(ps, para{runs: []run{{text: "Срок исполнения: " + t, italic: true}}, firstLine: 709, after: 60})
			}
		}
	}
	return ps
}

func deadlineText(a Action) string {
	if a.DeadlineDate != "" {
		if t, err := parseISO(a.DeadlineDate); err == nil {
			return "до " + ShortDate(t) + "."
		}
	}
	if a.DeadlineText != "" {
		return strings.TrimSuffix(strings.TrimSpace(a.DeadlineText), ".") + "."
	}
	return ""
}

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="Times New Roman" w:cs="Times New Roman"/><w:sz w:val="28"/><w:szCs w:val="28"/><w:lang w:val="ru-RU"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style></w:styles>`

func zipDocx(doc string) ([]byte, error) {
	files := []struct{ name, data string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/_rels/document.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"word/styles.xml", stylesXML},
		{"word/document.xml", doc},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.data)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
