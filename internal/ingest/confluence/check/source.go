package check

// 원본 XML에서 뽑은 기대(출처·원본 값·블록 글자·표 병합)를 저장 JSON과 대사한다.

import (
	"fmt"
	"strconv"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// 읽기 코드와 값을 공유하지 않도록 상한을 여기에 따로 둔다.
const (
	maxDepth     = 256
	maxColSpan   = 1000
	maxRowSpan   = 10000
	maxGridCells = 200000
)

var inline = set("strong em b i u s strike span sub sup code small big mark abbr cite font q kbd tt var samp ins ac:inline-comment-marker")

var transparent = set("html body div ul ol blockquote ac:layout ac:layout-section ac:layout-cell")

var knownMacros = set("code noformat info note warning tip panel expand excerpt section column details")

func set(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(names) {
		m[n] = true
	}
	return m
}

func isHeading(name string) bool {
	return len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
}

func isTarget(name string) bool {
	switch name {
	case "ri:page", "ri:blog-post", "ri:content-entity", "ri:attachment", "ri:url", "ri:user", "ri:space", "ri:shortcut":
		return true
	}
	return false
}

// skipAttr는 읽을 내용이 아닌 표시·편집기용 속성이다. 여기 없는 속성은 모두 대사한다.
func skipAttr(element, key string) bool {
	switch key {
	case "style", "class", "id", "local-id", "ac:local-id", "ri:local-id", "ac:macro-id",
		"ac:schema-version", "ri:version-at-save", "data-highlight-colour":
		return true
	case "ac:type":
		return element == "ac:layout-section"
	case "ac:ref":
		return element == "ac:inline-comment-marker"
	}
	return key == "xmlns" || strings.HasPrefix(key, "xmlns:")
}

// Source는 저장 바이트를 원본 XML과 대사해 어긋난 점을 낸다.
func Source(source, saved []byte) []string {
	root, err := parse(source)
	if err != nil {
		return []string{"원본을 다시 읽을 수 없음: " + err.Error()}
	}
	return xmlverify.Check(xmlverify.Units(root, skipAttr), expectation(root), saved)
}

// expecter는 원본 트리를 걸으며 각 요소의 위치와 처리 가능 여부를 모은다.
type expecter struct{ want xmlverify.Expectation }

type place struct {
	loc        string
	tbl, macro int
}

func expectation(root *xmlverify.Node) xmlverify.Expectation {
	e := &expecter{xmlverify.Expectation{
		Container: map[string]string{"": "body"}, MayHandle: map[string]bool{}, Spans: map[string][2]int{},
		Languages: map[string]string{},
	}}
	// 미지원 요소 안의 값도 포함한다. 변환기의 순회·공백 정리 함수를 쓰지 않는다.
	var collect func(*xmlverify.Node)
	collect = func(n *xmlverify.Node) {
		for _, key := range n.AttrOrder {
			if key == "xmlns" || strings.HasPrefix(key, "xmlns:") {
				continue
			}
			e.want.Values = append(e.want.Values, model.SourceValue{Source: n.ID + "/@" + key, Value: n.Attrs[key]})
		}
		if i := strings.LastIndexByte(n.Name, ':'); i >= 0 {
			switch n.Name[i+1:] {
			case "parameter", "default-parameter":
				e.want.Values = append(e.want.Values, model.SourceValue{Source: n.ID, Value: n.Content})
			}
		}
		for _, child := range n.Kids {
			collect(child)
		}
	}
	collect(root)
	e.flow(root, &place{loc: "body"})
	e.want.Instructions = root.Instructions
	return e.want
}

// reported는 하위 트리 전체가 누락 보고 대상임을 적는다.
func (e *expecter) reported(n *xmlverify.Node, loc string) {
	if n.Name == "" {
		return
	}
	e.want.Container[n.ID] = loc
	for _, k := range n.Kids {
		e.reported(k, loc)
	}
}

func (e *expecter) handled(n *xmlverify.Node, loc string) {
	e.want.Container[n.ID] = loc
	e.want.MayHandle[n.ID] = true
}

// empty는 자식 요소와 글자가 없는지 본다. xmlverify는 공백 글자를 남기지 않는다.
func empty(n *xmlverify.Node) bool { return len(n.Kids) == 0 }

func colsOnly(n *xmlverify.Node) bool {
	for _, k := range n.Kids {
		if k.Name != "col" || !empty(k) {
			return false
		}
	}
	return true
}

func (e *expecter) flow(n *xmlverify.Node, p *place) {
	for _, k := range n.Kids {
		e.element(k, p)
	}
}

func (e *expecter) element(k *xmlverify.Node, p *place) {
	switch name := k.Name; {
	case name == "":
		e.want.Emit = append(e.want.Emit, k.ID)
	case inline[name] || transparent[name] || name == "p" || isHeading(name) || name == "li" || name == "a":
		e.handled(k, p.loc)
		e.flow(k, p)
	case name == "pre":
		e.handled(k, p.loc)
		e.plain(k, p.loc)
	case (name == "br" || name == "hr" || name == "col") && empty(k):
		e.handled(k, p.loc)
	case name == "colgroup" && colsOnly(k):
		e.handled(k, p.loc)
		for _, c := range k.Kids {
			e.handled(c, p.loc)
		}
	case name == "table":
		e.table(k, p)
	case name == "ac:link":
		e.link(k, p)
	case name == "ac:structured-macro" || name == "ac:macro":
		e.macro(k, p)
	default:
		e.reported(k, p.loc)
	}
}

// plain은 코드 블록이다. 글자와 꾸밈, 빈 줄바꿈만 블록이 된다.
func (e *expecter) plain(n *xmlverify.Node, loc string) {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
			e.want.Emit = append(e.want.Emit, k.ID)
		case k.Name == "br" && empty(k):
			e.handled(k, loc)
		case inline[k.Name]:
			e.handled(k, loc)
			e.plain(k, loc)
		default:
			e.reported(k, loc)
		}
	}
}

func (e *expecter) link(n *xmlverify.Node, p *place) {
	e.handled(n, p.loc)
	hasBody, seenBody, targeted := false, false, false
	for _, k := range n.Kids {
		if !seenBody && (k.Name == "ac:plain-text-link-body" || k.Name == "ac:link-body") {
			seenBody, hasBody = true, len(k.Kids) > 0 || k.Blank
		}
	}
	label := ""
	for _, k := range n.Kids {
		if isTarget(k.Name) {
			if targeted {
				e.reported(k, p.loc)
				continue
			}
			targeted = true
		}
		key := ""
		switch k.Name {
		case "":
			e.want.Emit = append(e.want.Emit, k.ID)
		case "ac:plain-text-link-body", "ac:link-body":
			e.handled(k, p.loc)
			e.flow(k, p)
			continue
		case "ri:page", "ri:blog-post":
			key = "ri:content-title"
		case "ri:attachment":
			key = "ri:filename"
		case "ri:url":
			key = "ri:value"
		}
		e.reported(k, p.loc)
		if key == "" {
			continue
		}
		if k.Name != "ri:url" { // 외부 주소는 반드시 누락에도 있어야 한다.
			e.want.MayHandle[k.ID] = true
		}
		label = ""
		if k.Attrs[key] != "" {
			label = k.ID + "/@" + key
		}
	}
	if !hasBody {
		if label == "" && n.Attrs["ac:anchor"] != "" {
			label = n.ID + "/@ac:anchor"
		}
		if label != "" {
			e.want.Emit = append(e.want.Emit, label)
		}
	}
}

func (e *expecter) macro(n *xmlverify.Node, p *place) {
	p.macro++
	m := &place{loc: fmt.Sprintf("%s/macro[%d]", p.loc, p.macro)}
	e.want.Container[n.ID] = m.loc
	body := false
	lang := languageParameter(n)
	if lang != nil {
		e.want.Languages[m.loc] = lang.Content
		// 블록 속성으로 저장하는 설정은 누락 없이 처리할 수 있다.
		e.want.MayHandle[lang.ID+"/@ac:name"] = true
		for _, k := range lang.Kids {
			e.want.MayHandle[k.ID] = true
		}
	}
	for _, k := range n.Kids {
		switch k.Name {
		case "":
		case "ac:parameter":
			e.handled(k, m.loc)
			e.parameter(k, m.loc)
		case "ac:rich-text-body":
			body = true
			e.handled(k, m.loc)
			e.flow(k, m)
		case "ac:plain-text-body":
			body = true
			e.handled(k, m.loc)
			e.plain(k, m.loc)
		default:
			e.reported(k, m.loc)
		}
	}
	if knownMacros[n.Attrs["ac:name"]] {
		if body {
			e.want.MayHandle[n.ID] = true
			e.want.MayHandle[n.ID+"/@ac:name"] = true
		}
	}
}

func (e *expecter) parameter(n *xmlverify.Node, loc string) {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
		case k.Name == "ac:link" || inline[k.Name]:
			e.handled(k, loc)
			e.parameter(k, loc)
		case (k.Name == "br" || k.Name == "hr") && empty(k):
			e.handled(k, loc)
		default:
			e.reported(k, loc)
		}
	}
}

func (e *expecter) table(n *xmlverify.Node, p *place) {
	p.tbl++
	loc := fmt.Sprintf("%s/tbl[%d]", p.loc, p.tbl)
	e.handled(n, loc)
	var rows []*xmlverify.Node
	var collect func(*xmlverify.Node, bool)
	collect = func(n *xmlverify.Node, top bool) {
		for _, k := range n.Kids {
			switch {
			case k.Name == "tr":
				rows = append(rows, k)
			case top && (k.Name == "thead" || k.Name == "tbody" || k.Name == "tfoot"):
				e.handled(k, loc)
				collect(k, false)
			case k.Name == "col" && empty(k), k.Name == "colgroup" && colsOnly(k):
				e.handled(k, loc)
				for _, c := range k.Kids {
					e.handled(c, loc)
				}
			default:
				e.reported(k, loc)
			}
		}
	}
	collect(n, true)
	used := map[[2]int]bool{}
	cells := 0
	for r, tr := range rows {
		row := fmt.Sprintf("%s/r[%d]", loc, r+1)
		e.handled(tr, row)
		col := 1
		for _, c := range tr.Kids {
			if c.Name != "td" && c.Name != "th" {
				e.reported(c, row)
				continue
			}
			for used[[2]int{r, col}] {
				col++
			}
			span := [2]int{1, 1}
			for i, key := range []string{"rowspan", "colspan"} {
				if v, err := strconv.Atoi(strings.TrimSpace(c.Attrs[key])); err == nil && v > 0 {
					span[i] = v
				}
				e.want.MayHandle[c.ID+"/@"+key] = true
			}
			// 독립 XML 대사는 재변환보다 먼저 실행된다. 곱셈 전에 각각 상한을 검사한다.
			if span[0] > maxRowSpan || span[1] > maxColSpan {
				return
			}
			if cells += span[0] * span[1]; cells > maxGridCells {
				return
			}
			for i := range span[0] {
				for j := range span[1] {
					used[[2]int{r + i, col + j}] = true
				}
			}
			at := fmt.Sprintf("%s/c[%d]", row, col)
			e.handled(c, at)
			if c.Name == "th" {
				e.want.MayHandle[c.ID+"/@scope"] = true
			}
			e.want.Spans[at] = span
			e.flow(c, &place{loc: at})
			col += span[1]
		}
	}
}

// languageParameter는 코드 블록의 언어가 되어야 하는 인자를 원본에서 고른다.
func languageParameter(macro *xmlverify.Node) *xmlverify.Node {
	if macro.Attrs["ac:name"] != "code" {
		return nil
	}
	var found []*xmlverify.Node
	code := false
	var visible func(*xmlverify.Node) bool
	visible = func(n *xmlverify.Node) bool {
		for _, k := range n.Kids {
			if k.Name == "" || inline[k.Name] && visible(k) {
				return true
			}
		}
		return false
	}
	for _, k := range macro.Kids {
		switch {
		case k.Name == "ac:parameter" && k.Attrs["ac:name"] == "language":
			found = append(found, k)
		case k.Name == "ac:plain-text-body" && visible(k):
			code = true
		}
	}
	if !code || len(found) != 1 || strings.TrimSpace(found[0].Content) == "" {
		return nil
	}
	for _, k := range found[0].Kids {
		if k.Name != "" {
			return nil
		}
	}
	return found[0]
}
