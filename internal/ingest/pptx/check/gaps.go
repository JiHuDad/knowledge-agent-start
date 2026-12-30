package check

import (
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

func (d *audit) gap(loc, reason, detail string, ids ...string) {
	d.doc.Gaps = append(d.doc.Gaps, model.Gap{Loc: loc, Reason: reason, Detail: detail, Sources: ids})
}

// 여러 요소를 한 행에 보고할 때도 요소와 글자 ID는 XML 순서로 남긴다.
func (s *section) omitted(loc, reason string, nodes ...*node) {
	var ids, lines []string
	for _, u := range xmlverify.Units(&node{Kids: nodes}, declaration) {
		if u.Kind == xmlverify.Attribute {
			continue
		}
		ids = append(ids, s.prefix+u.ID)
		if u.Kind == xmlverify.Text {
			lines = append(lines, u.Value)
		}
	}
	s.gap(loc, reason, strings.Join(lines, "\n"), ids...)
}

// 미지 요소와 선택되지 않은 표현은 속성까지 보고한다. 안내에 없는 원본 값은
// 중괄호로 덧붙인다. 65번째 속성부터는 검색 없이 항상 붙이는 저장 규칙이다.
func (s *section) unhandled(n *node, loc, reason, label string) {
	var ids []string
	var detail strings.Builder
	detail.WriteString(label)
	cursor, attrs := 0, 0
	for _, u := range xmlverify.Units(&node{Kids: []*node{n}}, declaration) {
		ids = append(ids, s.prefix+u.ID)
		switch u.Kind {
		case xmlverify.Attribute:
			attrs++
			if attrs > 64 || !strings.Contains(label, u.Value) {
				key := strings.TrimPrefix(u.ID, u.Element+"/@")
				detail.WriteString(" {" + key + "=" + u.Value + "}")
			}
		case xmlverify.Text:
			v := strings.TrimSpace(u.Value)
			if i := strings.Index(label[cursor:], v); i >= 0 {
				cursor += i + len(v)
			} else {
				cursor = len(label)
				detail.WriteString(" {" + u.Value + "}")
			}
		}
	}
	s.gap(loc, reason, detail.String(), ids...)
	s.scanRefs(n, loc)
}

func (s *section) strange(n *node, loc string) {
	s.unhandled(n, loc, "unknown_element", "모르는 요소 "+n.Name)
}

var preserved = words("action name descr title tooltip progId tgtFrame")
var hyperlinks = words("a:hlinkClick a:hlinkHover a:hlinkMouseOver")
var drawing = map[string]string{"c:chart": "chart", "dgm:relIds": "diagram"}
var accessories = words("chartStyle chartColorStyle image diagramDrawing package audio video media")

func (s *section) fields(n *node, loc string) {
	for _, k := range n.AttrOrder {
		if declaration("", k) {
			continue
		}
		id := s.prefix + n.ID + "/@" + k
		v := n.Attrs[k]
		if !permitted(n.Name, k) {
			s.gap(loc, "unknown_element", "모르는 속성 "+k+"="+v, id)
		}
		if k == "action" && strings.HasPrefix(strings.ToLower(v), "ppaction://macro") {
			s.gap(loc, "macro", v, id)
		}
		if preserved[k] {
			s.value(id, v)
		}
		if strings.HasPrefix(k, "r:") && drawing[n.Name] == "" && n.Name != "p:sldId" {
			s.reference(n, k, loc)
		}
	}
}

func (s *section) reference(n *node, k, loc string) []string {
	v := n.Attrs[k]
	if v == "" && n.Attrs["action"] != "" {
		return nil
	}
	e := s.byID[s.file][v]
	attr := s.prefix + n.ID + "/@" + k
	switch {
	case e == nil:
		s.gap(loc, "attachment_missing", "없는 관계 "+v, attr)
	case e.external:
		e.reported = true
		s.gap(loc, "external_ref", e.raw, s.prefix+n.ID)
	case s.files[e.target] == nil:
		s.gap(loc, "attachment_missing", "없는 부품 "+e.target, attr)
	case hyperlinks[n.Name]:
		s.value(attr, v)
		s.value(e.source, e.raw)
	case medium(e.kind) != "unsupported":
		var lines []string
		s.media(e.target, &lines)
		return lines
	}
	return nil
}

func (d *audit) media(name string, lines *[]string) {
	p := d.files[name]
	if p == nil {
		return
	}
	if p.tree != nil {
		collect(p.root(), false, lines)
	}
	if p.used {
		return
	}
	p.used = true
	for _, e := range d.outgoing[name] {
		if other := d.files[e.target]; !e.external && accessories[e.kind] && other != nil && !other.used {
			d.media(e.target, lines)
		}
	}
}

func (s *section) graphic(n *node, loc string) {
	var lines []string
	for _, k := range n.AttrOrder {
		if strings.HasPrefix(k, "r:") {
			lines = append(lines, s.reference(n, k, loc)...)
		}
	}
	s.gap(loc, drawing[n.Name], strings.Join(lines, "\n"), s.prefix+n.ID)
}

// 본문으로 쓰지 않는 하위 트리에서도 참조한 부품을 확인한다.
func (s *section) scanRefs(n *node, loc string) {
	if drawing[n.Name] != "" {
		s.graphic(n, loc)
		s.descend(n, position{loc: loc})
		return
	}
	for _, k := range n.AttrOrder {
		if strings.HasPrefix(k, "r:") {
			s.reference(n, k, loc)
		}
	}
	for _, k := range n.Kids {
		s.scanRefs(k, loc)
	}
}
