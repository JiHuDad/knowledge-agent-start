package check

import (
	"fmt"
	"strconv"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// section은 한 XML 부품만 다룬다. 문단·행 번호와 제목은 슬라이드 단위로 공유한다.
type section struct {
	*audit
	pg                  *page
	file, prefix        string
	notes, templatePart bool
	fixed               []*node
}

type position struct {
	firstRow, firstCol                bool
	loc, alt                          string
	shape, title, hint, hidden, image bool
	line                              *strings.Builder
	row                               *columns
	cell                              *cellText
}
type columns struct{ next, covered int }
type cellText struct {
	lines  []string
	levels []int
	listed bool
}

func hiddenSlide(root *node) bool {
	v := root.Attrs["show"]
	return v == "0" || v == "false"
}

func (d *audit) inspect(file, tag string, pg *page, hidden bool) (*node, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	p := d.files[file]
	root := p.root()
	if root == nil || root.Name != tag || p.used {
		return nil, invalid("필요한 부품이 없거나 중복 또는 잘못된 루트(%s): %s", tag, file)
	}
	p.used, p.tracked = true, true
	s := section{audit: d, pg: pg, file: file, prefix: file + "#",
		notes: tag == "p:notes", templatePart: tag == "p:sldLayout" || tag == "p:sldMaster"}
	// 추적 대상에는 선택되지 않은 표현도 포함된다.
	units := xmlverify.Units(p.tree, declaration)
	for i := range units {
		units[i].ID = s.prefix + units[i].ID
	}
	d.units = append(d.units, units...)
	project(root)
	at := position{loc: "document", hidden: hidden}
	if pg != nil && !s.templatePart {
		at.loc = pg.loc
	}
	if s.notes {
		at.loc += "/notes"
	}
	if tag == "p:sld" {
		at.hidden = hiddenSlide(root)
	}
	s.visit(root, at)
	if len(s.fixed) > 0 {
		s.omitted("document", "unsupported", s.fixed...)
	}
	return root, d.ctx.Err()
}

func (s *section) descend(n *node, pos position) {
	s.fields(n, pos.loc)
	for _, k := range n.Kids {
		s.visit(k, pos)
	}
}

var shapes = words("p:graphicFrame p:cxnSp p:pic p:sp p:grpSp")
var embedded = words("a:audioFile a:wavAudioFile a:videoFile a:quickTimeFile p:oleObj p14:media p:video p:audio p:snd a:snd")
var images = words("a:blip asvg:svgBlip p:blipFill a:blipFill")

func (s *section) visit(n *node, pos position) {
	if s.ctx.Err() != nil {
		return
	}
	tag, loc := n.Name, pos.loc
	switch {
	case tag == "":
		s.gap(loc, "unknown_element", n.Text, s.prefix+n.ID)
		return
	case schema[tag].class == unknown:
		s.strange(n, loc)
		return
	case shapes[tag]:
		if s.pg == nil {
			s.strange(n, loc)
		} else {
			s.figure(n, pos)
		}
		return
	case tag == "a:p":
		if !pos.shape || pos.line != nil {
			s.strange(n, loc)
		} else {
			s.paragraph(n, pos)
		}
		return
	case tag == "a:tbl":
		for _, prop := range n.Kids {
			if prop.Name == "a:tblPr" {
				pos.firstRow = yes(prop.Attrs["firstRow"])
				pos.firstCol = yes(prop.Attrs["firstCol"])
				break
			}
		}
	case tag == "a:tr":
		if !pos.shape || pos.row != nil {
			s.strange(n, loc)
			return
		}
		pos.loc = s.number(loc, "r")
		pos.firstRow = pos.firstRow && strings.HasSuffix(pos.loc, "/r[1]")
		pos.row = &columns{next: 1}
	case tag == "a:tc":
		if pos.row == nil || pos.cell != nil {
			s.strange(n, loc)
		} else {
			s.tableCell(n, pos)
		}
		return
	case tag == "a:t" || tag == "a:tableStyleId":
		s.literal(n, pos)
		return
	case tag == "a:br":
		if pos.line != nil {
			pos.line.WriteByte('\n')
		}
	case tag == "mc:AlternateContent":
		s.alternatives(n, loc)
		return
	case tag == "p:cm":
		s.omitted(loc, "unsupported", n)
		return
	case tag == "a14:m" || tag == "m:oMathPara" || tag == "m:oMath":
		s.omitted(loc, "equation", n)
		return
	case tag == "p:transition" || tag == "p:timing":
		s.doc.Ignored[tag]++
		s.animation(n, loc)
		return
	case drawing[tag] != "":
		s.graphic(n, loc)
	case embedded[tag]:
		detail := n.Attrs["progId"]
		if detail == "" {
			detail = tag
		}
		s.gap(loc, "embedded_object", detail, s.prefix+n.ID)
	case images[tag]:
		if !pos.image {
			s.gap(loc, "image", pos.alt, s.prefix+n.ID)
		}
		pos.image = true
	case schema[tag].class == style:
		s.doc.Ignored[tag]++
		if tag == "a:buBlip" {
			pos.image = true
		}
	}
	s.descend(n, pos)
}

func (s *section) animation(n *node, loc string) {
	s.fields(n, loc)
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
			if n.Name != "p:attrName" {
				s.gap(loc, "unsupported", k.Text, s.prefix+k.ID)
			}
		case schema[k.Name].class == effect:
			s.animation(k, loc)
		default:
			s.visit(k, position{loc: loc})
		}
	}
}

// a:t의 직접 글자만 쓴다. Kids와 달리 Flow에는 공백 전용 토큰도 있다.
func (s *section) literal(n *node, pos position) {
	s.fields(n, pos.loc)
	if n.Name == "a:tableStyleId" {
		s.doc.Ignored[n.Name]++
	} else {
		var b strings.Builder
		for _, k := range n.Flow {
			if k.Name == "" {
				b.WriteString(k.Text)
			}
		}
		value := b.String()
		if pos.line != nil {
			pos.line.WriteString(value)
		}
		if strings.TrimSpace(value) != "" {
			if pos.line == nil {
				direct := *n
				direct.Kids = nil
				for _, k := range n.Kids {
					if k.Name == "" {
						direct.Kids = append(direct.Kids, k)
					}
				}
				s.omitted(pos.loc, "unknown_element", &direct)
			} else if pos.hidden && !s.templatePart {
				s.value(s.prefix+n.ID, value)
			}
		}
	}
	for _, k := range n.Kids {
		if k.Name != "" {
			s.strange(k, pos.loc)
		}
	}
}

func shapeInfo(n *node) (*node, *node) {
	for _, k := range n.Kids {
		if strings.HasPrefix(k.Name, "p:nv") {
			return first(k, "p:cNvPr"), first(first(k, "p:nvPr"), "p:ph")
		}
	}
	return first(n, "p:cNvPr"), first(n, "p:ph")
}

func yes(v string) bool { return v == "true" || v == "1" || v == "on" }

func (s *section) figure(n *node, parent position) {
	prop, ph := shapeInfo(n)
	if prop == nil {
		prop = &node{}
	}
	a := prop.Attrs
	pos := position{shape: true, loc: parent.loc, hint: ph != nil, image: parent.image, hidden: parent.hidden || yes(a["hidden"]), alt: a["descr"]}
	if pos.alt == "" {
		pos.alt = a["name"]
	}
	if ph != nil && !s.notes {
		kind := ph.Attrs["type"]
		pos.title = kind == "title" || kind == "ctrTitle"
	}
	switch {
	case s.notes:
		pos.loc = s.pg.loc + "/notes"
	case s.templatePart:
		if pos.hint {
			s.doc.Ignored["p:ph"]++
		}
	default:
		id, err := strconv.ParseUint(a["id"], 10, 32)
		if err != nil {
			s.omitted(s.pg.loc, "corrupt", n)
			s.scanRefs(n, s.pg.loc)
			return
		}
		pos.loc = fmt.Sprintf("%s/shape[%d]", s.pg.loc, id)
		if s.pg.numbers[pos.loc] > 0 {
			s.gap(pos.loc, "corrupt", "중복 도형 id "+a["id"], s.prefix+prop.ID+"/@id")
		}
		s.pg.numbers[pos.loc]++
	}
	outputs := len(s.doc.Blocks) + len(s.doc.Gaps)
	if n.Name == "p:pic" {
		s.gap(pos.loc, "image", pos.alt, s.prefix+n.ID)
		pos.image = true
	}
	s.descend(n, pos)
	if outputs == len(s.doc.Blocks)+len(s.doc.Gaps) && !pos.hint && n.Name != "p:grpSp" && first(n, "p:txBody") == nil {
		s.doc.Ignored[n.Name]++
	}
}

func (s *section) number(loc, kind string) string {
	key := loc + "/" + kind
	s.pg.numbers[key]++
	return fmt.Sprintf("%s[%d]", key, s.pg.numbers[key])
}

func numeric(v string) int {
	n, err := strconv.ParseUint(v, 10, 31)
	if err != nil {
		return 0
	}
	return int(n)
}

func depth(n *node) int {
	props := first(n, "a:pPr")
	if props == nil {
		return 0
	}
	level := numeric(props.Attrs["lvl"])
	bullet := level > 0
	for _, k := range props.Kids {
		switch k.Name {
		case "a:buNone":
			return 0
		case "a:buAutoNum", "a:buBlip", "a:buChar":
			bullet = true
		}
	}
	if bullet {
		return level + 1
	}
	return 0
}

func (s *section) paragraph(n *node, pos position) {
	if pos.cell == nil && !s.templatePart {
		pos.loc = s.number(pos.loc, "p")
	}
	pos.line = new(strings.Builder)
	s.descend(n, pos)
	text := pos.line.String()
	empty := strings.TrimSpace(text) == ""
	switch {
	case s.templatePart:
		if !pos.hint && !empty {
			s.fixed = append(s.fixed, n)
		}
	case empty:
		s.doc.Ignored["p"]++
	case pos.cell != nil:
		c := pos.cell
		level := depth(n)
		c.lines = append(c.lines, text)
		c.levels = append(c.levels, level)
		c.listed = c.listed || level > 0
	default:
		b := model.Block{Loc: pos.loc, Hidden: pos.hidden, Text: text, Kind: "paragraph"}
		if pos.title {
			b.Kind = "heading1"
			s.pg.titles = append(s.pg.titles, text)
		} else if level := depth(n); level != 0 {
			b.Kind = "list_item"
			b.ListDepth = level
		}
		s.doc.Blocks = append(s.doc.Blocks, b)
	}
}

func (s *section) tableCell(n *node, pos position) {
	a := n.Attrs
	width, height := numeric(a["gridSpan"]), numeric(a["rowSpan"])
	// gridSpan이 예약한 자리에서는 hMerge만 열 하나씩 소비한다.
	r := pos.row
	cover := yes(a["hMerge"])
	if !cover {
		r.next = max(r.next, r.covered)
		r.covered = r.next + max(width, 1)
	}
	pos.loc += fmt.Sprintf("/c[%d]", r.next)
	r.next++
	c := new(cellText)
	pos.cell = c
	s.descend(n, pos)
	if len(c.lines) == 0 && (cover || yes(a["vMerge"])) {
		return
	}
	if cover || yes(a["vMerge"]) {
		s.omitted(pos.loc, "unsupported", n)
		return
	}
	b := model.Block{Loc: pos.loc, Kind: "table_cell", Text: strings.Join(c.lines, "\n"), Hidden: pos.hidden}
	if pos.firstRow {
		b.Header = "col"
	} else if pos.firstCol && r.next == 2 {
		b.Header = "row"
	}
	if len(c.lines) == 0 {
		s.doc.Cells = append(s.doc.Cells, model.Cell{Loc: b.Loc, Header: b.Header, RowSpan: max(1, height), ColSpan: max(1, width)})
		return
	}
	if c.listed {
		b.ParagraphDepths = c.levels
	}
	if width > 1 {
		b.ColSpan = width
	}
	if height > 1 {
		b.RowSpan = height
	}
	s.doc.Blocks = append(s.doc.Blocks, b)
}
