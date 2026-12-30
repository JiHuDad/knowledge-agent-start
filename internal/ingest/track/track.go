// Package track은 변환기 쪽의 원본 단위 추적과 원본 값 보존이다.
//
// 원본 단위(요소·글자·속성)마다 ID를 붙이고, 누락 행에 연결하고, 처리 합계를 낸다.
// 어떤 요소를 읽고 어떤 속성을 건너뛰는지는 형식별 Reader가 정해서 넘긴다.
//
// 저장 결과의 확인(xmlverify 패키지)과는 코드를 공유하지 않는다. 같은 규칙을 양쪽이 따로
// 구현해야 한쪽의 잘못이 다른 쪽에서 드러난다.
//
// XML이 아닌 형식은 Claim을 직접 만들어 AddGap과 Tally를 쓴다.
package track

import (
	"maps"
	"slices"
	"strings"

	"kl/internal/model"
)

// 원본 단위의 종류.
const (
	Element     = "element"
	Text        = "text"
	Attribute   = "attribute"
	Processing  = "instruction" // 합계에는 넣지 않는다.
	searchLimit = 64
)

// Claim은 누락 행이 보고하는 원본 단위 하나다.
type Claim struct{ ID, Kind, Name, Value string }

// Skip은 읽을 내용이 아닌 속성이면 참이다. nil이면 모든 속성이 원본 단위다.
type Skip func(element, attribute string) bool

func (s Skip) keys(n *Node) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(n.Attrs)), func(k string) bool { return s != nil && s(n.Name, k) })
}

// IsText는 원본 단위가 되는 글자인지 본다.
func IsText(n *Node) bool { return n.Name == "" && strings.TrimSpace(n.Text) != "" }

func TextClaim(n *Node) Claim { return Claim{ID: n.ID, Kind: Text, Value: n.Text} }

func AttrClaim(n *Node, key string) Claim {
	return Claim{ID: n.ID + "/@" + key, Kind: Attribute, Name: key, Value: n.Attrs[key]}
}

// Self는 요소와 그 속성, 직접 쓴 글자를 낸다.
func Self(n *Node, skip Skip) []Claim {
	c := []Claim{{ID: n.ID, Kind: Element}}
	for _, key := range skip.keys(n) {
		c = append(c, AttrClaim(n, key))
	}
	for _, k := range n.Kids {
		if IsText(k) {
			c = append(c, TextClaim(k))
		}
	}
	return c
}

// Deep은 하위 트리의 모든 원본 단위를 문서 순서로 낸다.
func Deep(n *Node, skip Skip) []Claim {
	if n.Name == "" {
		if IsText(n) {
			return []Claim{TextClaim(n)}
		}
		return nil
	}
	c := []Claim{{ID: n.ID, Kind: Element}}
	for _, key := range skip.keys(n) {
		c = append(c, AttrClaim(n, key))
	}
	for _, k := range n.Kids {
		c = append(c, Deep(k, skip)...)
	}
	return c
}

// AddGap은 누락 행 하나를 적고 그 행이 보고하는 원본 단위를 연결한다.
// Detail에 아직 없는 원본 값은 뒤에 붙여, 행만 읽어도 무엇이 빠졌는지 남게 한다.
func AddGap(doc *model.Document, loc, reason, detail string, claims ...Claim) {
	g := model.Gap{Loc: loc, Reason: reason}
	var b strings.Builder
	b.WriteString(detail)
	seen := map[string]bool{}
	rest := detail
	// 큰 행의 모든 속성을 반복 검색하지 않는다. 이때는 값을 모두 덧붙인다.
	searches := 0
	for _, c := range claims {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		g.Sources = append(g.Sources, c.ID)
		switch c.Kind {
		case Text:
			if _, after, ok := strings.Cut(rest, strings.TrimSpace(c.Value)); ok {
				rest = after
			} else {
				b.WriteString(" {" + c.Value + "}")
				rest = ""
			}
		case Attribute:
			searches++
			if searches > searchLimit || !strings.Contains(detail, c.Value) {
				b.WriteString(" {" + c.Name + "=" + c.Value + "}")
			}
		}
	}
	g.Detail = b.String()
	doc.Gaps = append(doc.Gaps, g)
}

// Reported는 누락 행에 연결된 원본 단위다.
func Reported(gaps []model.Gap) map[string]bool {
	reported := map[string]bool{}
	for _, g := range gaps {
		for _, id := range g.Sources {
			reported[id] = true
		}
	}
	return reported
}

// Sweep은 블록(Use)에도 누락에도 가지 못한 속성을 요소마다 report에 넘기고, 위치가
// 없는 노드의 Loc를 부모의 위치로 채운다. shown은 "이름=값"을 공백으로 이은 것이다.
func Sweep(root *Node, loc string, skip Skip, gaps []model.Gap, report func(n *Node, loc, shown string, claims []Claim)) {
	reported := Reported(gaps)
	var walk func(*Node, string)
	walk = func(n *Node, loc string) {
		if n.Loc != "" {
			loc = n.Loc
		} else {
			n.Loc = loc // 처리 지시문의 위치에 쓴다.
		}
		if n.Name != "" {
			var left []Claim
			var text []string
			for _, key := range skip.keys(n) {
				c := AttrClaim(n, key)
				if !n.used[key] && !reported[c.ID] {
					left = append(left, c)
					text = append(text, key+"="+c.Value)
				}
			}
			if len(left) > 0 {
				report(n, loc, strings.Join(text, " "), left)
			}
		}
		for _, k := range n.Kids {
			walk(k, loc)
		}
	}
	walk(root, loc)
}

// Claims는 루트 아래 모든 원본 단위를 문서 순서로 낸다.
func Claims(root *Node, skip Skip) (out []Claim) {
	for _, k := range root.Kids {
		out = append(out, Deep(k, skip)...)
	}
	return out
}

// Tally는 처리 합계를 만든다. 누락 행에 연결되지 않은 단위는 처리로 센다.
// 이 값의 옳고 그름은 저장한 JSON을 원본과 다시 대조할 때 확인한다.
func Tally(units []Claim, gaps []model.Gap, debug bool) *model.Trace {
	reported := Reported(gaps)
	t := &model.Trace{}
	for _, u := range units {
		var c *model.Count
		switch u.Kind {
		case Element:
			c = &t.Elements
		case Text:
			c = &t.Texts
		case Attribute:
			c = &t.Attributes
		default:
			continue
		}
		c.Total++
		if reported[u.ID] {
			c.Reported++
		} else {
			c.Handled++
		}
		if debug {
			t.Units = append(t.Units, model.Unit{ID: u.ID, Reported: reported[u.ID]})
		}
	}
	return t
}

// Values는 블록·누락을 만들기 전에 XML 순서대로 원본 값을 보존한다. 공백을 자르거나
// 줄이지 않는다. 표시용 속성과 식별자가 겹칠 수 있으므로 네임스페이스 선언만 제외한다.
// content가 참인 요소는 하위 글자를 구분자 없이 이어 한 값으로 남긴다.
func Values(root *Node, content func(element string) bool) (out []model.SourceValue) {
	var text func(*Node, *strings.Builder)
	text = func(n *Node, b *strings.Builder) {
		b.WriteString(n.Text)
		for _, child := range n.Kids {
			text(child, b)
		}
	}
	var visit func(*Node)
	visit = func(n *Node) {
		for _, key := range n.AttrOrder {
			if key != "xmlns" && !strings.HasPrefix(key, "xmlns:") {
				out = append(out, model.SourceValue{Source: n.ID + "/@" + key, Value: n.Attrs[key]})
			}
		}
		if content != nil && content(n.Name) {
			var b strings.Builder
			text(n, &b)
			out = append(out, model.SourceValue{Source: n.ID, Value: b.String()})
		}
		for _, k := range n.Kids {
			if k.Name != "" {
				visit(k)
			}
		}
	}
	visit(root)
	return out
}
