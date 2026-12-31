package pptx

import (
	"fmt"
	"strconv"
	"strings"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

// scope는 자식에게만 물려준다. 같은 id의 문단·행 번호는 counter로 공유한다.
type scope struct {
	firstRow, firstCol                         bool
	loc, alt                                   string
	hidden, title, notes, placeholder, picture bool
	count                                      *counter
	row                                        *row
	cell                                       *cell
	paragraph                                  *strings.Builder
}

type row struct{ column, end int }
type cell struct {
	texts  []string
	depths []int
}

func on(value string) bool { return value == "1" || value == "true" || value == "on" }

func (w *walker) walk(n *track.Node, s scope) {
	if w.ctx.Err() != nil {
		return
	}
	if n.Name == "" {
		if track.IsText(n) {
			track.AddGap(w.doc, s.loc, "unknown_element", n.Text, track.TextClaim(n))
		}
		return
	}
	n.Loc = s.loc
	switch n.Name {
	case "p:sp", "p:cxnSp", "p:graphicFrame", "p:grpSp", "p:pic":
		if w.slide == "" {
			w.unknown(n, s.loc)
			return
		}
		w.shape(n, s)
	case "a:p":
		if s.count == nil || s.paragraph != nil {
			w.unknown(n, s.loc)
			return
		}
		w.paragraph(n, s)
	case "a:t":
		w.attributes(n, s.loc)
		if s.paragraph != nil {
			value := text(n)
			s.paragraph.WriteString(value)
			if s.hidden && !w.layout && strings.TrimSpace(value) != "" {
				w.value(n.ID, value)
			}
		} else if strings.TrimSpace(text(n)) != "" {
			w.reportText(s.loc, "unknown_element", track.Self(n, skip))
		}
		for _, k := range elements(n) {
			w.unknown(k, s.loc)
		}
	case "a:buBlip":
		s.picture = true
		w.doc.Ignored[n.Name]++
		w.inside(n, s)
	case "a:br":
		if s.paragraph != nil {
			s.paragraph.WriteByte('\n')
		}
		w.inside(n, s)
	case "a:tbl":
		for _, k := range elements(n) {
			if k.Name == "a:tblPr" {
				s.firstRow = on(k.Attrs["firstRow"])
				s.firstCol = on(k.Attrs["firstCol"])
				break
			}
		}
		w.inside(n, s)
	case "a:tr":
		if s.count == nil || s.row != nil || s.cell != nil {
			w.unknown(n, s.loc)
			return
		}
		s.count.rows++
		s.loc += fmt.Sprintf("/r[%d]", s.count.rows)
		s.row = &row{}
		w.inside(n, s)
	case "a:tc":
		if s.row == nil || s.cell != nil {
			w.unknown(n, s.loc)
			return
		}
		w.tableCell(n, s)
	case "mc:AlternateContent":
		w.alternate(n, s.loc)
	case "p:cm":
		w.reportText(s.loc, "unsupported", track.Deep(n, skip))
	case "m:oMath", "m:oMathPara", "a14:m":
		w.reportText(s.loc, "equation", track.Deep(n, skip))
	case "c:chart", "dgm:relIds":
		w.graphic(n, s)
	case "p:oleObj", "a:videoFile", "a:audioFile", "a:wavAudioFile", "a:quickTimeFile", "p14:media", "p:video", "p:audio", "p:snd", "a:snd":
		kind := n.Attrs["progId"]
		if kind == "" {
			kind = n.Name
		}
		track.AddGap(w.doc, s.loc, "embedded_object", kind, elementClaim(n))
		w.inside(n, s)
	case "p:blipFill", "a:blipFill", "a:blip", "asvg:svgBlip":
		if !s.picture {
			track.AddGap(w.doc, s.loc, "image", s.alt, elementClaim(n))
		}
		s.picture = true
		w.inside(n, s)
	case "p:timing", "p:transition":
		w.doc.Ignored[n.Name]++
		w.ignoredContent(n, s.loc)
	case "a:tableStyleId":
		w.doc.Ignored[n.Name]++
		w.attributes(n, s.loc)
		for _, k := range elements(n) {
			w.unknown(k, s.loc)
		}
	default:
		if !known(n.Name) {
			w.unknown(n, s.loc)
			return
		}
		if formatting[n.Name] {
			w.doc.Ignored[n.Name]++
		}
		w.inside(n, s)
	}
}

func (w *walker) inside(n *track.Node, s scope) {
	n.Loc = s.loc
	w.attributes(n, s.loc)
	for _, k := range n.Kids {
		w.walk(k, s)
	}
}

func elementClaim(n *track.Node) track.Claim { return track.Claim{Kind: track.Element, ID: n.ID} }

func (w *walker) reportText(loc, reason string, claims []track.Claim) {
	var texts []string
	var sources []track.Claim
	for _, c := range claims {
		if c.Kind == track.Text {
			texts = append(texts, c.Value)
		}
		if c.Kind != track.Attribute {
			sources = append(sources, c)
		}
	}
	track.AddGap(w.doc, loc, reason, strings.Join(texts, "\n"), sources...)
}

func (w *walker) unknown(n *track.Node, loc string) {
	track.AddGap(w.doc, loc, "unknown_element", "모르는 요소 "+n.Name, track.Deep(n, skip)...)
	w.references(n, loc)
}

// 묶음 안의 첫 도형에서 묶음의 id나 제목 자리를 가져오지 않는다.
func nonVisual(n *track.Node) (props, ph *track.Node) {
	for _, k := range elements(n) {
		if strings.HasPrefix(k.Name, "p:nv") {
			props = child(k, "p:cNvPr")
			if app := child(k, "p:nvPr"); app != nil {
				ph = child(app, "p:ph")
			}
			return
		}
	}
	return child(n, "p:cNvPr"), child(n, "p:ph")
}

func (w *walker) shape(n *track.Node, s scope) {
	props, ph := nonVisual(n)
	if props == nil {
		props = &track.Node{}
	}
	s.hidden = s.hidden || on(props.Attrs["hidden"])
	s.alt = props.Attrs["descr"]
	if s.alt == "" {
		s.alt = props.Attrs["name"]
	}
	s.placeholder = ph != nil
	s.title = !s.notes && ph != nil && (ph.Attrs["type"] == "title" || ph.Attrs["type"] == "ctrTitle")
	s.row, s.cell, s.paragraph = nil, nil, nil
	switch {
	case w.layout:
		s.count = &counter{}
		if s.placeholder {
			w.doc.Ignored["p:ph"]++
		}
	case s.notes:
		s.count = &w.notes
		s.loc = w.slide + "/notes"
	default:
		id, err := strconv.ParseUint(props.Attrs["id"], 10, 32)
		if err != nil {
			w.reportText(w.slide, "corrupt", track.Deep(n, skip))
			w.references(n, w.slide)
			return
		}
		s.loc = fmt.Sprintf("%s/shape[%d]", w.slide, id)
		s.count = w.counts[s.loc]
		if s.count != nil {
			track.AddGap(w.doc, s.loc, "corrupt", "중복 도형 id "+props.Attrs["id"], track.AttrClaim(props, "id"))
		} else {
			s.count = &counter{}
			w.counts[s.loc] = s.count
		}
	}
	before, gaps := len(w.doc.Blocks), len(w.doc.Gaps)
	if n.Name == "p:pic" {
		track.AddGap(w.doc, s.loc, "image", s.alt, elementClaim(n))
		s.picture = true
	}
	w.inside(n, s)
	if n.Name != "p:grpSp" && before == len(w.doc.Blocks) && gaps == len(w.doc.Gaps) && child(n, "p:txBody") == nil && !s.placeholder {
		w.doc.Ignored[n.Name]++
	}
}

func listDepth(n *track.Node) int {
	p := child(n, "a:pPr")
	if p == nil || child(p, "a:buNone") != nil {
		return 0
	}
	level, err := strconv.ParseUint(p.Attrs["lvl"], 10, 31)
	if err != nil {
		level = 0
	}
	if level > 0 || child(p, "a:buChar") != nil || child(p, "a:buAutoNum") != nil || child(p, "a:buBlip") != nil {
		return int(level) + 1
	}
	return 0
}

func (w *walker) paragraph(n *track.Node, s scope) {
	if s.cell == nil && !w.layout {
		s.count.paragraphs++
		s.loc += fmt.Sprintf("/p[%d]", s.count.paragraphs)
	}
	s.paragraph = &strings.Builder{}
	w.inside(n, s)
	value := s.paragraph.String()
	if w.layout {
		if !s.placeholder && strings.TrimSpace(value) != "" {
			w.fixed = append(w.fixed, track.Deep(n, skip)...)
		}
		return
	}
	if strings.TrimSpace(value) == "" {
		w.doc.Ignored["p"]++
		return
	}
	depth := listDepth(n)
	if s.cell != nil {
		s.cell.texts = append(s.cell.texts, value)
		s.cell.depths = append(s.cell.depths, depth)
		return
	}
	b := model.Block{Loc: s.loc, Kind: "paragraph", Text: value, Hidden: s.hidden}
	if s.title {
		b.Kind = "heading1"
	} else if depth > 0 {
		b.Kind = "list_item"
		b.ListDepth = depth
	}
	w.doc.Blocks = append(w.doc.Blocks, b)
}

func span(value string) int {
	v, err := strconv.ParseUint(value, 10, 31)
	if err != nil || v < 2 {
		return 0
	}
	return int(v)
}

func (w *walker) tableCell(n *track.Node, s scope) {
	// gridSpan 뒤에 hMerge 칸이 명시된 경우와 생략된 경우 모두 같은 열 번호를 쓴다.
	horizontal := on(n.Attrs["hMerge"])
	cols := span(n.Attrs["gridSpan"])
	if !horizontal {
		s.row.column = max(s.row.column, s.row.end)
	}
	s.row.column++
	if !horizontal {
		s.row.end = s.row.column + max(1, cols) - 1
	}
	s.loc += fmt.Sprintf("/c[%d]", s.row.column)
	s.cell = &cell{}
	w.inside(n, s)
	if len(s.cell.texts) == 0 && (horizontal || on(n.Attrs["vMerge"])) {
		return
	}
	if horizontal || on(n.Attrs["vMerge"]) {
		w.reportText(s.loc, "unsupported", track.Deep(n, skip))
		return
	}
	b := model.Block{Loc: s.loc, Kind: "table_cell", Text: strings.Join(s.cell.texts, "\n"), Hidden: s.hidden, RowSpan: span(n.Attrs["rowSpan"]), ColSpan: cols}
	if s.firstRow && s.count.rows == 1 {
		b.Header = "col"
	} else if s.firstCol && s.row.column == 1 {
		b.Header = "row"
	}
	if len(s.cell.texts) == 0 {
		w.doc.Cells = append(w.doc.Cells, model.Cell{Loc: b.Loc, Header: b.Header, RowSpan: max(1, b.RowSpan), ColSpan: max(1, b.ColSpan)})
		return
	}
	for _, d := range s.cell.depths {
		if d != 0 {
			b.ParagraphDepths = s.cell.depths
			break
		}
	}
	w.doc.Blocks = append(w.doc.Blocks, b)
}
