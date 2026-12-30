package docx

// styles.xml에서 제목 단계·목록·숨김에 필요한 것만 읽는다.

import (
	"regexp"
	"strconv"
	"strings"

	"kl/internal/ingest/track"
)

type style struct {
	name, base           string
	outline, numID, ilvl string
	vanish               *bool
}

type styles map[string]style

var headingName = regexp.MustCompile(`(?i)^(?:heading|제목) ?([1-9])$`)

func val(n *track.Node, name string) string {
	if n != nil {
		if k := child(n, name); k != nil {
			return k.Attrs["w:val"]
		}
	}
	return ""
}

// toggle은 켜고 끄는 속성이다. 없으면 nil이다.
func toggle(n *track.Node, name string) *bool {
	if n == nil {
		return nil
	}
	k := child(n, name)
	if k == nil {
		return nil
	}
	on := true
	switch k.Attrs["w:val"] {
	case "0", "false", "off", "none":
		on = false
	}
	return &on
}

func readStyles(root *track.Node) styles {
	s := styles{}
	for _, n := range elements(root) {
		if n.Name != "w:style" {
			continue
		}
		st := style{name: val(n, "w:name"), base: val(n, "w:basedOn"), vanish: toggle(child(n, "w:rPr"), "w:vanish")}
		if p := child(n, "w:pPr"); p != nil {
			st.outline = val(p, "w:outlineLvl")
			if num := child(p, "w:numPr"); num != nil {
				st.numID, st.ilvl = val(num, "w:numId"), val(num, "w:ilvl")
			}
		}
		s[n.Attrs["w:styleId"]] = st
	}
	return s
}

// chain은 스타일과 그 바탕 스타일을 가까운 순서로 낸다. 순환은 끊는다.
func (s styles) chain(id string) (out []style) {
	for seen := map[string]bool{}; id != "" && !seen[id]; {
		seen[id] = true
		st, ok := s[id]
		if !ok {
			st = style{name: id}
		}
		out = append(out, st)
		id = st.base
	}
	return out
}

// paragraphKind는 문단 속성에서 종류와 제목 단계, 목록 깊이를 정한다.
func (s styles) paragraphKind(pPr *track.Node) (kind string, level, depth int) {
	chain := s.chain(val(pPr, "w:pStyle"))
	outline := val(pPr, "w:outlineLvl")
	for _, st := range chain {
		if outline == "" {
			outline = st.outline
		}
	}
	if outline != "" {
		if n, err := strconv.Atoi(outline); err == nil && n >= 0 && n < 9 {
			level = n + 1
		}
	} else {
		for _, st := range chain {
			if m := headingName.FindStringSubmatch(strings.TrimSpace(st.name)); m != nil {
				level, _ = strconv.Atoi(m[1])
				break
			}
		}
	}
	numID, ilvl := "", ""
	if pPr != nil {
		if num := child(pPr, "w:numPr"); num != nil {
			numID, ilvl = val(num, "w:numId"), val(num, "w:ilvl")
		}
	}
	for _, st := range chain {
		if numID == "" {
			numID = st.numID
		}
		if ilvl == "" {
			ilvl = st.ilvl
		}
	}
	switch {
	case level > 0:
		return "heading" + strconv.Itoa(level), level, 0
	case numID != "" && numID != "0":
		n, err := strconv.Atoi(ilvl)
		if err != nil || n < 0 || n > 8 {
			n = 0
		}
		return "list_item", 0, n + 1
	}
	return "paragraph", 0, 0
}

// hidden은 직접 지정, 글자 스타일, 문단 스타일 순으로 숨김을 정한다.
func (s styles) hidden(rPr *track.Node, paragraphStyle string) bool {
	if v := toggle(rPr, "w:vanish"); v != nil {
		return *v
	}
	for _, id := range []string{val(rPr, "w:rStyle"), paragraphStyle} {
		for _, st := range s.chain(id) {
			if st.vanish != nil {
				return *st.vanish
			}
		}
	}
	return false
}
