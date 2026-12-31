// Package xmlverify는 저장한 읽기 결과 JSON을 원본과 확인하는 형식 독립 기반이다.
//
//   - 요소 추적: 원본 단위(Unit) 대 누락 출처·처리 합계(Check, Tally)
//   - 원본 값 보존: 순서·출처·값의 완전 일치(DiffValues)
//   - 독립 검증: 엄격한 JSON 읽기와 기대 문서 비교(Decode, Compare), 원본 읽기(ReadFile)
//
// 원본은 확인 쪽이 따로 읽고(XML 형식은 ParseWith), 결과는 JSON 바이트에서 다시
// 읽는다. 변환기의 내부 상태는 받지 않는다. 형식마다 다른 규칙(어디의 글자가 블록이
// 되는지 등)은 Expectation으로 받는다. XML이 아닌 형식은 Unit을 직접 만든다.
package xmlverify

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"kl/internal/model"
)

// 원본 단위의 종류.
const (
	Element   = "element"
	Text      = "text"
	Attribute = "attribute"
	PI        = "instruction" // 원본 단위 합계에는 넣지 않고 누락 보고만 요구한다.
)

// Unit은 대사할 원본 단위 하나다. Element는 속한 요소의 ID다.
type Unit struct{ ID, Kind, Element, Value string }

// Expectation은 형식 규칙으로 원본에서 뽑은 기대다.
type Expectation struct {
	Values    []model.SourceValue // 표시용 블록과 별도로, 순서·출처·값이 모두 일치해야 한다.
	Container map[string]string   // 요소 ID → 결과에서 속해야 하는 위치(p 번호 제외)
	MayHandle map[string]bool     // 누락 보고 없이 처리할 수 있는 요소·속성 ID
	Emit      []string            // 블록 글자가 되는 글자·속성 ID(문서 순서)
	Spans     map[string][2]int   // 표 칸 위치 → 병합(행, 열)
	Languages map[string]string   // 코드 매크로 위치 → 그 코드 블록의 언어

	Instructions []Instruction // 모두 누락에 있어야 한다.
}

// Units는 루트 아래의 요소, 공백이 아닌 글자, skip이 거짓인 속성을 문서 순서로 낸다.
func Units(root *Node, skip func(element, attribute string) bool) (units []Unit) {
	var visit func(n *Node, parent string)
	visit = func(n *Node, parent string) {
		if n.Name == "" {
			units = append(units, Unit{ID: n.ID, Kind: Text, Element: parent, Value: n.Text})
			return
		}
		units = append(units, Unit{ID: n.ID, Kind: Element, Element: n.ID})
		for _, key := range slices.Sorted(maps.Keys(n.Attrs)) {
			if !skip(n.Name, key) {
				units = append(units, Unit{ID: n.ID + "/@" + key, Kind: Attribute, Element: n.ID, Value: n.Attrs[key]})
			}
		}
		for _, k := range n.Kids {
			visit(k, n.ID)
		}
	}
	for _, k := range root.Kids {
		visit(k, "")
	}
	return units
}

// strip은 공백을 모두 지운다. 줄바꿈·연속 공백 정리와 무관하게 글자만 비교한다.
func strip(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// Missing은 detail에 없는 값의 순번을 낸다. 글자는 문서 순서대로 각각 따로 있어야
// 하므로 같은 글자 두 개에는 두 번의 출현이 필요하다. 속성 값은 있으면 된다.
func Missing(detail string, texts, attributes []string) (noText, noAttribute []int) {
	d := strip(detail)
	at := 0
	for i, v := range texts {
		v = strip(v)
		if j := strings.Index(d[at:], v); j >= 0 {
			at += j + len(v)
		} else {
			noText = append(noText, i)
		}
	}
	// 값은 대개 문서 순서로 있으므로 직전 위치부터 찾는다(큰 행에서 제곱 시간을 피한다).
	at = 0
	for i, v := range attributes {
		v = strip(v)
		if j := strings.Index(d[at:], v); j >= 0 {
			at += j + len(v)
		} else if !strings.Contains(d, v) {
			noAttribute = append(noAttribute, i)
		}
	}
	return noText, noAttribute
}

var paragraph = regexp.MustCompile(`/p\[[0-9]+\]$`)

// Check는 저장한 JSON과 원본 단위를 대사해 어긋난 점을 모두 낸다. 빈 결과면 통과다.
func Check(units []Unit, want Expectation, saved []byte) (problems []string) {
	bad := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	doc, err := Decode(saved)
	if err != nil {
		return []string{"저장 JSON을 읽을 수 없음: " + err.Error()}
	}
	if doc.Trace == nil {
		return []string{"처리 합계가 없음"}
	}
	problems = append(problems, DiffValues(want.Values, doc.SourceValues)...)
	if (doc.Status == "ok") != (len(doc.Gaps) == 0) || doc.Status != "ok" && doc.Status != "partial" {
		bad("status %q와 누락 %d건이 맞지 않음", doc.Status, len(doc.Gaps))
	}

	byID := make(map[string]Unit, len(units))
	for _, u := range units {
		byID[u.ID] = u
	}
	for i, c := range doc.Cells {
		if size, ok := want.Spans[c.Loc]; !ok || size != [2]int{c.RowSpan, c.ColSpan} {
			bad("cells[%d]: 빈 칸 위치·병합이 원본과 다름 %s", i, c.Loc)
		}
	}
	for _, p := range want.Instructions {
		byID[p.ID] = Unit{ID: p.ID, Kind: PI, Element: p.Owner, Value: p.Value}
	}
	reported := Reported(doc.Gaps)
	for i, g := range doc.Gaps {
		if g.After != "" && (g.Reason != "image" || !paragraph.MatchString(g.After) || paragraph.ReplaceAllString(g.After, "") != g.Loc) {
			bad("gaps[%d]: 그림의 문단 위치가 부모 위치와 다름 %s", i, g.After)
		}
		var texts, attrs, textIDs, attrIDs []string
		for _, id := range g.Sources {
			u, ok := byID[id]
			if !ok {
				bad("gaps[%d]: 원본에 없는 출처 %s", i, id)
				continue
			}
			if at := paragraph.ReplaceAllString(g.Loc, ""); at != want.Container[u.Element] {
				bad("gaps[%d]: 위치 %s가 원본 %s의 위치 %s와 다름", i, g.Loc, id, want.Container[u.Element])
			}
			switch u.Kind {
			case Text:
				texts, textIDs = append(texts, u.Value), append(textIDs, id)
			case Attribute:
				attrs, attrIDs = append(attrs, u.Value), append(attrIDs, id)
			case PI:
				if !strings.Contains(g.Detail, u.Value) {
					bad("gaps[%d]: 처리 지시문이 없음 %s", i, id)
				}
			}
		}
		noText, noAttr := Missing(g.Detail, texts, attrs)
		for _, j := range noText {
			bad("gaps[%d]: 내용이 없음 %s", i, textIDs[j])
		}
		for _, j := range noAttr {
			bad("gaps[%d]: 속성 값이 없음 %s", i, attrIDs[j])
		}
	}

	emitted := map[string]bool{}
	source := map[string]*strings.Builder{}
	output := map[string]*strings.Builder{}
	write := func(m map[string]*strings.Builder, at, s string) {
		if s = strip(s); s == "" {
			return
		}
		if m[at] == nil {
			m[at] = &strings.Builder{}
		}
		m[at].WriteString(s)
	}
	for _, id := range want.Emit {
		u, ok := byID[id]
		if !ok || u.Kind == Text && reported[id] {
			continue
		}
		emitted[id] = true
		write(source, want.Container[u.Element], u.Value)
	}
	for i, b := range doc.Blocks {
		at := paragraph.ReplaceAllString(b.Loc, "")
		write(output, at, b.Text)
		if b.Kind == "table_cell" {
			span := [2]int{max(b.RowSpan, 1), max(b.ColSpan, 1)}
			if w, ok := want.Spans[b.Loc]; !ok || w != span {
				bad("blocks[%d]: 표 칸 위치·병합이 원본과 다름 %s %v", i, b.Loc, span)
			}
		}
	}
	for _, p := range want.Instructions {
		if !reported[p.ID] {
			bad("누락에 없음: %s", p.ID)
		}
	}
	for i, b := range doc.Blocks {
		lang := ""
		if b.Kind == "code" {
			lang = want.Languages[paragraph.ReplaceAllString(b.Loc, "")]
		}
		if b.Language != lang {
			bad("blocks[%d]: 코드 언어가 원본과 다름 %q", i, b.Language)
		}
	}
	places := map[string]bool{}
	for at := range source {
		places[at] = true
	}
	for at := range output {
		places[at] = true
	}
	for _, at := range slices.Sorted(maps.Keys(places)) {
		var s, o string
		if source[at] != nil {
			s = source[at].String()
		}
		if output[at] != nil {
			o = output[at].String()
		}
		if s != o {
			bad("%s: 블록 글자가 원본과 다름(원본 %q, 결과 %q)", at, s, o)
		}
	}

	for _, u := range units {
		if !reported[u.ID] && !emitted[u.ID] && !want.MayHandle[u.ID] {
			bad("블록에도 누락에도 없음: %s", u.ID)
		}
	}
	totals := Tally(units, doc.Gaps, true)
	got := doc.Trace
	if got.Elements != totals.Elements || got.Texts != totals.Texts || got.Attributes != totals.Attributes {
		bad("처리 합계가 다름: 원본 %+v %+v %+v", totals.Elements, totals.Texts, totals.Attributes)
	}
	if got.Units != nil && !slices.Equal(got.Units, totals.Units) {
		bad("디버그 단위 목록이 원본과 다름")
	}
	return problems
}
