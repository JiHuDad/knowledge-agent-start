package check

// 원본에서 기대 블록·원본 값·누락·제외 개수를 계산한다.

import (
	"context"
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

type node = xmlverify.Node

type derived struct {
	title   string
	blocks  []model.Block
	values  []model.SourceValue
	gaps    []wanted
	ignored map[string]int
	units   []xmlverify.Unit

	c        *container
	done     map[string]bool // 내용을 처리한 부품
	reached  map[string]bool // 처리한 외부 관계
	strings  []*node
	uses     []int
	formats  []string
	covering int
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}

// 부모 종류별로 허용하는 글자 없는 설정 요소다.
var (
	sheetFormat = set(`outlinePr pageSetUpPr tabColor sheetView pane selection pivotSelection col brk filterColumn
		filters filter dateGroupItem customFilters customFilter top10 dynamicFilter colorFilter iconFilter sortState
		sortCondition cfRule formula colorScale dataBar iconSet cfvo color ignoredError`)
	sheetRoots = set(`sheetPr dimension sheetViews sheetFormatPr cols phoneticPr ignoredErrors autoFilter sortState
		sheetCalcPr conditionalFormatting sheetProtection printOptions pageMargins pageSetup rowBreaks colBreaks`)
	fontFormat = set(`rPr rFont charset family b i strike outline shadow condense extend color sz u vertAlign scheme`)
	bookPlain  = map[string]string{
		"workbookPr": "", "fileVersion": "", "workbookProtection": "", "calcPr": "", "oleSize": "",
		"fileRecoveryPr": "", "fileSharing": "", "webPublishing": "",
		"bookViews": "workbookView", "customWorkbookViews": "customWorkbookView", "functionGroups": "functionGroup",
		"externalReferences": "externalReference", "pivotCaches": "pivotCache",
	}
	editor   = set(`x15:workbookPr x14:workbookPr xcalcf:calcFeatures xcalcf:feature x15ac:absPath xr:revisionPtr`)
	skipped  = set(`x14ac xr xr2 xr3 xr6 xr10 mc`)
	allowFor = map[string]map[string]bool{
		"c":         set(`r s t cm vm ph`),
		"row":       set(`r spans s customFormat ht hidden customHeight outlineLevel collapsed thickTop thickBot ph`),
		"f":         set(`t aca ref dt2D dtr del1 del2 r1 r2 ca si bx xml:space`),
		"hyperlink": set(`ref r:id location display tooltip`),
		"sheet":     set(`name sheetId state r:id`),
		"t":         set(`xml:space`),
		"v":         set(`xml:space`),
		"mergeCell": set(`ref`),
	}
	// 감싸는 요소의 표준 속성(ECMA-376). 목록에 있는 요소만 검사한다.
	enclosing = map[string]string{
		"workbook": "conformance xml:space", "worksheet": "xml:space", "sst": "count uniqueCount xml:space",
		"sheetData": "", "sheets": "", "definedNames": "", "hyperlinks": "", "mergeCells": "count",
		"si": "", "is": "", "r": "", "rPr": "", "extLst": "", "ext": "uri",
		"cols": "", "sheetViews": "", "bookViews": "", "customWorkbookViews": "", "externalReferences": "", "pivotCaches": "",
		"functionGroups": "builtInGroupCount", "tableParts": "count", "ignoredErrors": "",
		"rowBreaks": "count manualBreakCount", "colBreaks": "count manualBreakCount",
		"headerFooter":    "differentOddEven differentFirst scaleWithDoc alignWithMargins",
		"dataValidations": "disablePrompts xWindow yWindow count",
		"sheetPr": "syncHorizontal syncVertical syncRef transitionEvaluation transitionEntry published codeName " +
			"filterMode enableFormatConditionsCalculation",
		"conditionalFormatting": "pivot sqref", "autoFilter": "ref", "sortState": "columnSort caseSensitive sortMethod ref",
		"filterColumn": "colId hiddenButton showButton", "filters": "blank calendarType", "customFilters": "and",
		"comments": "", "authors": "", "commentList": "", "xdr:wsDr": "", "Relationships": "", "Types": "",
	}
)

func declaration(attr string) bool { return attr == "xmlns" || strings.HasPrefix(attr, "xmlns:") }

func children(n *node) (out []*node) {
	for _, k := range n.Kids {
		if k.Name != "" {
			out = append(out, k)
		}
	}
	return out
}

// direct는 직접 쓴 글자를 공백까지 그대로 잇는다.
func direct(n *node) string {
	var b strings.Builder
	for _, k := range n.Flow {
		if k.Name == "" {
			b.WriteString(k.Text)
		}
	}
	return b.String()
}

// whole은 하위 트리의 원본 단위 ID와 글자·속성 값이다.
func whole(n *node) (ids, values []string) {
	for _, u := range xmlverify.Units(&node{Kids: []*node{n}}, func(_, a string) bool { return declaration(a) }) {
		ids = append(ids, u.ID)
		if u.Kind != xmlverify.Element {
			values = append(values, u.Value)
		}
	}
	return ids, values
}

func (d *derived) miss(loc, reason string, ids, values []string) {
	d.gaps = append(d.gaps, wanted{loc, reason, ids, values})
}

// drop은 하위 트리 전체가 누락이어야 함을 적는다.
func (d *derived) drop(loc, reason string, n *node, extra ...string) {
	ids, values := whole(n)
	d.miss(loc, reason, ids, append(values, extra...))
}

func (d *derived) strange(loc string, n *node) { d.drop(loc, "unknown_element", n) }

func (d *derived) loose(loc string, n *node) {
	for _, k := range n.Kids {
		if k.Name == "" {
			d.miss(loc, "unknown_element", []string{k.ID}, []string{k.Text})
		}
	}
}

func foreign(n *node, allowed map[string]bool) (names []string) {
	for _, a := range n.AttrOrder {
		prefix, _, ok := strings.Cut(a, ":")
		if !allowed[a] && !declaration(a) && !(ok && skipped[prefix]) {
			names = append(names, a)
		}
	}
	return names
}

func (d *derived) attributes(loc string, n *node) {
	for _, a := range foreign(n, allowFor[n.Name]) {
		d.miss(loc, "unknown_element", []string{n.ID + "/@" + a}, []string{n.Attrs[a]})
	}
}

// enclosure는 합계에 넣는 부품의 감싸는 요소 속성을 확인한다.
func (d *derived) enclosure(loc string, n *node) {
	if list, ok := enclosing[n.Name]; ok {
		for _, a := range foreign(n, set(list)) {
			d.miss(loc, "unknown_element", []string{n.ID + "/@" + a}, []string{n.Attrs[a]})
		}
	}
}

// outer는 합계에 넣지 않는 부품의 감싸는 요소다. 원본 단위 없이 값만 요구한다.
func (d *derived) outer(loc, part string, n *node) {
	if list, ok := enclosing[n.Name]; ok {
		for _, a := range foreign(n, set(list)) {
			d.miss(loc, "unknown_element", nil, []string{part, n.Attrs[a]})
		}
	}
}

func (d *derived) format(loc string, n *node, allowed map[string]bool, formulas *[]string) {
	d.ignored[n.Name]++
	d.enclosure(loc, n)
	if n.Name == "formula" && formulas != nil {
		*formulas = append(*formulas, direct(n))
	} else {
		d.loose(loc, n)
	}
	for _, k := range children(n) {
		if allowed[k.Name] {
			d.format(loc, k, allowed, formulas)
		} else {
			d.strange(loc, k)
		}
	}
}

func (d *derived) store(source, value string) {
	d.values = append(d.values, model.SourceValue{Source: source, Value: value})
}

// trace는 부품을 원본 단위 합계에 넣고 ID 앞에 부품 이름을 붙인다.
func (d *derived) trace(name string) (*node, error) {
	root := d.c.xml[name]
	if root == nil || d.done[name] {
		return nil, errCorrupt
	}
	d.done[name] = true
	var rename func(*node)
	rename = func(n *node) {
		if n.ID != "" {
			n.ID = name + "#" + n.ID
		}
		for _, k := range n.Kids {
			rename(k)
		}
	}
	rename(root)
	d.units = append(d.units, xmlverify.Units(root, func(_, a string) bool { return declaration(a) })...)
	return root.Kids[0], nil
}

func (d *derived) related(source, kind string) (out []link) {
	for _, l := range d.c.links[source] {
		if l.kind == kind && !l.outside {
			out = append(out, l)
		}
	}
	return out
}

func (d *derived) lookup(source, id string) (link, error) {
	for _, l := range d.c.links[source] {
		if l.id == id {
			return l, nil
		}
	}
	return link{}, errCorrupt
}

func derive(ctx context.Context, path string, limits Limits) (*derived, error) {
	c, err := open(ctx, path, limits)
	if err != nil {
		return nil, err
	}
	d := &derived{c: c, blocks: []model.Block{}, ignored: map[string]int{}, done: map[string]bool{}, reached: map[string]bool{}}
	for _, name := range c.order {
		if root := c.xml[name]; root != nil && root.Comments > 0 {
			d.ignored["#comment"] += root.Comments
		}
	}
	if err := d.workbook(ctx); err != nil {
		return nil, err
	}
	d.rest()
	d.packaging()
	if len(d.blocks) == 0 && len(d.gaps) == 0 {
		d.miss("document", "empty", nil, nil)
	}
	return d, ctx.Err()
}

func onlyEditor(n *node, wrappers bool) bool {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
			return false
		case wrappers && (k.Name == "mc:Choice" || k.Name == "mc:Fallback"):
			if !onlyEditor(k, true) {
				return false
			}
		case !editor[k.Name]:
			return false
		case !wrappers && !onlyEditor(k, false):
			return false
		}
	}
	return true
}

func (d *derived) workbook(ctx context.Context) error {
	main := ""
	for _, l := range d.c.links[""] {
		if l.kind == "officeDocument" && !l.outside {
			main = l.target
		}
	}
	root, err := d.trace(main)
	if err != nil || root.Name != "workbook" {
		return errCorrupt
	}
	d.properties()
	var sheets, names []*node
	date1904 := ""
	d.enclosure("document", root)
	d.loose("document", root)
	for _, n := range children(root) {
		child, plain := bookPlain[n.Name]
		switch {
		case n.Name == "sheets" || n.Name == "definedNames":
			d.enclosure("document", n)
			d.loose("document", n)
			want := map[string]string{"sheets": "sheet", "definedNames": "definedName"}[n.Name]
			for _, k := range children(n) {
				if k.Name != want {
					d.strange("document", k)
					continue
				}
				if want == "sheet" {
					d.attributes("document", k)
					d.loose("document", k)
					sheets = append(sheets, k)
				} else {
					names = append(names, k)
				}
				for _, extra := range children(k) {
					d.strange("document", extra)
				}
			}
		case plain:
			if n.Name == "workbookPr" {
				date1904 = n.Attrs["date1904"]
			}
			d.format("document", n, set(child), nil)
		case n.Name == "extLst":
			d.enclosure("document", n)
			d.loose("document", n)
			for _, ext := range children(n) {
				if ext.Name == "ext" && onlyEditor(ext, false) {
					d.enclosure("document", ext)
					d.ignored["ext"]++
				} else {
					d.strange("document", ext)
				}
			}
		case (n.Name == "mc:AlternateContent" || n.Name == "xr:revisionPtr") && onlyEditor(n, true):
			d.ignored[n.Name]++
		default:
			d.strange("document", n)
		}
	}
	if date1904 != "" {
		d.store("workbook/@date1904", date1904)
	}
	for i, n := range names {
		id := "definedName[" + strconv.Itoa(i+1) + "]"
		for _, a := range n.AttrOrder {
			if !declaration(a) {
				d.store(id+"/@"+a, n.Attrs[a])
			}
		}
		d.store(id, direct(n))
	}
	if err := d.styles(main); err != nil {
		return err
	}
	if err := d.sharedStrings(main); err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, s := range sheets {
		name := s.Attrs["name"]
		low := strings.ToLower(name)
		if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, `[]/\:*?`) || taken[low] {
			return errCorrupt
		}
		taken[low] = true
		if err := d.sheet(ctx, main, name, s.Attrs["state"], s.Attrs["r:id"]); err != nil {
			return err
		}
	}
	for i, si := range d.strings {
		if d.uses[i] > 0 {
			continue
		}
		ids, values := whole(si)
		if slices.ContainsFunc(xmlverify.Units(&node{Kids: []*node{si}}, func(_, a string) bool { return true }),
			func(u xmlverify.Unit) bool { return u.Kind == xmlverify.Text }) {
			d.miss("document", "unsupported", ids, values)
		} else {
			d.rich("document", si, true)
		}
	}
	return nil
}

func (d *derived) properties() {
	for _, l := range d.c.links[""] {
		root := d.c.xml[l.target]
		if l.outside || l.kind != "core-properties" && l.kind != "custom-properties" || root == nil {
			continue
		}
		d.done[l.target] = true
		var visit func(*node, string)
		visit = func(n *node, at string) {
			if name := n.Attrs["name"]; name != "" {
				at += "[" + name + "]"
			}
			for _, k := range n.Kids {
				if k.Name != "" {
					visit(k, at+"/"+k.Name)
					continue
				}
				d.store(at, k.Text)
				if strings.HasSuffix(n.Name, ":title") {
					d.title = k.Text
				}
			}
		}
		visit(root.Kids[0], l.target)
	}
}

func (d *derived) styles(book string) error {
	l := d.related(book, "styles")
	if len(l) == 0 {
		return nil
	}
	root := d.c.xml[l[0].target]
	if root == nil {
		return errCorrupt
	}
	d.done[l[0].target] = true
	d.keepTexts(l[0].target, root)
	codes := map[string]string{}
	var ids []string
	for _, group := range children(root.Kids[0]) {
		for _, n := range children(group) {
			if group.Name == "numFmts" && n.Name == "numFmt" {
				codes[n.Attrs["numFmtId"]] = n.Attrs["formatCode"]
			}
			if group.Name == "cellXfs" && n.Name == "xf" {
				ids = append(ids, n.Attrs["numFmtId"])
			}
		}
	}
	for _, id := range ids {
		code, custom := codes[id]
		if !custom && id != "" && id != "0" {
			code = "builtin:" + id
		}
		d.formats = append(d.formats, code)
	}
	return nil
}

func (d *derived) sharedStrings(book string) error {
	l := d.related(book, "sharedStrings")
	if len(l) == 0 {
		return nil
	}
	root, err := d.trace(l[0].target)
	if err != nil || root.Name != "sst" {
		return errCorrupt
	}
	d.enclosure("document", root)
	d.loose("document", root)
	for _, n := range children(root) {
		switch n.Name {
		case "si":
			d.strings = append(d.strings, n)
		case "extLst":
			d.extensions("document", n)
		default:
			d.strange("document", n)
		}
	}
	d.uses = make([]int, len(d.strings))
	return nil
}

func (d *derived) extensions(loc string, n *node) {
	d.enclosure(loc, n)
	d.loose(loc, n)
	if len(children(n)) == 0 {
		d.ignored["extLst"]++
	}
	for _, k := range children(n) {
		d.strange(loc, k)
	}
}

// decodeEscapes는 _xHHHH_ 표기를 문자로 바꾼다.
func decodeEscapes(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "_x")
		if i < 0 || len(s) < i+7 {
			b.WriteString(s)
			return b.String()
		}
		v, err := strconv.ParseUint(s[i+2:i+6], 16, 32)
		if err != nil || s[i+6] != '_' || !utf8.ValidRune(rune(v)) {
			b.WriteString(s[:i+1])
			s = s[i+1:]
			continue
		}
		b.WriteString(s[:i])
		b.WriteRune(rune(v))
		s = s[i+7:]
	}
}

// rich는 si·is의 셀 글자를 낸다. report가 거짓이면 이미 적은 누락을 다시 적지 않는다.
func (d *derived) rich(loc string, n *node, report bool) string {
	scratch := &derived{ignored: map[string]int{}}
	to := d
	if !report {
		to = scratch
	}
	var b strings.Builder
	leaf := func(t *node) {
		to.attributes(loc, t)
		for _, k := range children(t) {
			to.strange(loc, k)
		}
		b.WriteString(decodeEscapes(direct(t)))
	}
	to.enclosure(loc, n)
	to.loose(loc, n)
	for _, k := range children(n) {
		switch k.Name {
		case "t":
			leaf(k)
		case "r":
			to.enclosure(loc, k)
			to.loose(loc, k)
			for _, p := range children(k) {
				switch p.Name {
				case "t":
					leaf(p)
				case "rPr":
					to.format(loc, p, fontFormat, nil)
				default:
					to.strange(loc, p)
				}
			}
		case "rPh":
			to.drop(loc, "unsupported", k)
		case "phoneticPr":
			to.format(loc, k, nil, nil)
		default:
			to.strange(loc, k)
		}
	}
	return b.String()
}

type cellPos struct{ row, col int }

func colName(n int) (s string) {
	for n > 0 {
		n--
		s = string(rune('A'+n%26)) + s
		n /= 26
	}
	return s
}

// position은 정규 표기(대문자 열 + 0 없는 행)의 셀 주소만 받는다.
func position(s string) (cellPos, bool) {
	i := 0
	col := 0
	for ; i < len(s) && s[i] >= 'A' && s[i] <= 'Z' && col <= 16384; i++ {
		col = col*26 + int(s[i]-'A'+1)
	}
	row, err := strconv.Atoi(s[i:])
	ok := err == nil && col >= 1 && col <= 16384 && row >= 1 && row <= 1048576 && strconv.Itoa(row) == s[i:]
	return cellPos{row, col}, ok
}

func rectangle(s string) (a, b cellPos, ok bool) {
	first, last, two := strings.Cut(s, ":")
	if !two {
		last = first
	}
	a, x := position(first)
	b, y := position(last)
	return a, b, x && y && a.row <= b.row && a.col <= b.col
}

type table struct {
	name   string
	hidden bool
	cols   [][2]int
	merges []struct{ a, b cellPos }
	cells  map[cellPos]bool
	owner  map[cellPos]int // 병합에 속한 칸 → merges 번호
}

func (t *table) at(p cellPos) string {
	return "sheet[" + t.name + "]/" + colName(p.col) + strconv.Itoa(p.row)
}

func flag(s string) bool { return s == "1" || s == "true" }

func (d *derived) sheet(ctx context.Context, book, name, state, id string) error {
	l, err := d.lookup(book, id)
	if err != nil {
		return err
	}
	here := "sheet[" + name + "]"
	d.store(here, name)
	if state != "" && state != "visible" {
		d.store(here+"/@state", state)
	}
	switch {
	case l.outside:
		return errCorrupt
	case l.kind == "chartsheet":
		d.miss(here, "chart", nil, d.consume(l.target))
		return nil
	case l.kind == "dialogsheet":
		d.miss(here, "unsupported", nil, d.consume(l.target))
		return nil
	case l.kind != "worksheet":
		return errCorrupt
	}
	root, err := d.trace(l.target)
	if err != nil || root.Name != "worksheet" {
		return errCorrupt
	}
	t := &table{name: name, hidden: state == "hidden" || state == "veryHidden", cells: map[cellPos]bool{}, owner: map[cellPos]int{}}
	var merged []string
	for _, n := range children(root) {
		if n.Name == "cols" {
			for _, c := range children(n) {
				if c.Name == "col" && flag(c.Attrs["hidden"]) {
					lo, e1 := strconv.Atoi(c.Attrs["min"])
					hi, e2 := strconv.Atoi(c.Attrs["max"])
					if e1 != nil || e2 != nil {
						return errCorrupt
					}
					t.cols = append(t.cols, [2]int{lo, hi})
				}
			}
		}
		if n.Name != "mergeCells" {
			continue
		}
		d.enclosure(here, n)
		d.loose(here, n)
		for _, m := range children(n) {
			if m.Name != "mergeCell" {
				d.strange(here, m)
				continue
			}
			d.attributes(here, m)
			d.loose(here, m)
			for _, k := range children(m) {
				d.strange(here, k)
			}
			a, b, ok := rectangle(m.Attrs["ref"])
			if !ok {
				return errCorrupt
			}
			if d.covering += (b.row - a.row + 1) * (b.col - a.col + 1); d.covering > 2_000_000 {
				return errLimit
			}
			for r := a.row; r <= b.row; r++ {
				for c := a.col; c <= b.col; c++ {
					p := cellPos{r, c}
					if _, dup := t.owner[p]; dup {
						return errCorrupt
					}
					t.owner[p] = len(t.merges)
				}
			}
			t.merges = append(t.merges, struct{ a, b cellPos }{a, b})
			merged = append(merged, m.Attrs["ref"])
		}
	}

	var formulas []string
	var links, parts []*node
	d.enclosure(here, root)
	d.loose(here, root)
	for _, n := range children(root) {
		switch {
		case n.Name == "sheetData":
			if err := d.rows(ctx, t, n); err != nil {
				return err
			}
		case n.Name == "mergeCells":
		case sheetRoots[n.Name]:
			d.format(here, n, sheetFormat, &formulas)
		case n.Name == "hyperlinks":
			d.enclosure(here, n)
			d.loose(here, n)
			for _, h := range children(n) {
				if h.Name != "hyperlink" {
					d.strange(here, h)
					continue
				}
				links = append(links, h)
			}
		case n.Name == "headerFooter":
			d.ignored[n.Name]++
			d.enclosure(here, n)
			d.loose(here, n)
			for _, k := range children(n) {
				known := set(`oddHeader oddFooter evenHeader evenFooter firstHeader firstFooter`)[k.Name]
				switch {
				case !known || len(children(k)) > 0:
					d.strange(here, k)
				case direct(k) != "":
					d.drop(here, "unsupported", k)
				default:
					d.ignored[k.Name]++
				}
			}
		case n.Name == "dataValidations":
			d.ignored[n.Name]++
			d.enclosure(here, n)
			d.loose(here, n)
			for _, v := range children(n) {
				if v.Name != "dataValidation" {
					d.strange(here, v)
					continue
				}
				loc := here
				if list := strings.Fields(v.Attrs["sqref"]); len(list) > 0 {
					if a, _, ok := rectangle(list[0]); ok {
						loc = t.at(a)
					}
				}
				d.drop(loc, "unsupported", v)
			}
		case n.Name == "tableParts":
			d.format(here, n, set("tablePart"), nil)
			for _, k := range children(n) {
				if k.Name == "tablePart" {
					parts = append(parts, k)
				}
			}
		case n.Name == "drawing" || n.Name == "legacyDrawing":
			if _, err := d.lookup(l.target, n.Attrs["r:id"]); err != nil {
				return err
			}
			d.format(here, n, nil, nil)
		case n.Name == "picture" || n.Name == "legacyDrawingHF":
			d.drop(here, "image", n)
		case n.Name == "oleObjects" || n.Name == "controls":
			d.drop(here, "embedded_object", n)
		case n.Name == "extLst":
			d.extensions(here, n)
		default:
			d.strange(here, n)
		}
	}
	for i, m := range merged {
		d.store(fmt.Sprintf("%s/merge[%d]", here, i+1), m)
	}
	for i, f := range formulas {
		d.store(fmt.Sprintf("%s/conditionalFormatting/formula[%d]", here, i+1), f)
	}
	for _, h := range links {
		a, _, ok := rectangle(h.Attrs["ref"])
		if !ok {
			return errCorrupt
		}
		loc := t.at(a)
		d.attributes(loc, h)
		d.loose(loc, h)
		for _, k := range children(h) {
			d.strange(loc, k)
		}
		for _, key := range []string{"ref", "location", "display", "tooltip"} {
			if v, ok := h.Attrs[key]; ok {
				d.store(loc+"/hyperlink/@"+key, v)
			}
		}
		if rid, ok := h.Attrs["r:id"]; ok {
			target, err := d.lookup(l.target, rid)
			if err != nil {
				return err
			}
			d.store(loc+"/hyperlink/@target", target.target)
			if target.outside {
				d.reached[l.target+"|"+target.id] = true
				d.drop(loc, "external_ref", h, target.target)
			}
		}
	}
	for i, p := range parts {
		target, err := d.lookup(l.target, p.Attrs["r:id"])
		if err != nil {
			return err
		}
		x := d.c.xml[target.target]
		if x == nil {
			return errCorrupt
		}
		d.done[target.target] = true
		id := fmt.Sprintf("%s/table[%d]", here, i+1)
		d.store(id, x.Kids[0].Attrs["displayName"]+"!"+x.Kids[0].Attrs["ref"])
		d.keepTexts(id, x)
	}
	return d.attachments(t, l.target)
}

func (d *derived) keepTexts(source string, n *node) {
	for _, k := range n.Kids {
		if k.Name == "" {
			d.store(source+"/text", k.Text)
		} else {
			d.keepTexts(source, k)
		}
	}
}

func (d *derived) rows(ctx context.Context, t *table, data *node) error {
	here := "sheet[" + t.name + "]"
	d.enclosure(here, data)
	d.loose(here, data)
	row := 0
	for _, r := range children(data) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.Name != "row" {
			d.strange(here, r)
			continue
		}
		d.attributes(here, r)
		d.loose(here, r)
		row++
		if s, ok := r.Attrs["r"]; ok {
			n, err := strconv.Atoi(s)
			if err != nil {
				return errCorrupt
			}
			row = n
		}
		if row < 1 || row > 1048576 {
			return errCorrupt
		}
		col := 0
		for _, c := range children(r) {
			if c.Name != "c" {
				d.strange(here, c)
				continue
			}
			col++
			if s, ok := c.Attrs["r"]; ok {
				p, valid := position(s)
				if !valid || p.row != row {
					return errCorrupt
				}
				col = p.col
			}
			p := cellPos{row, col}
			if col > 16384 || t.cells[p] {
				return errCorrupt
			}
			t.cells[p] = true
			hidden := t.hidden || flag(r.Attrs["hidden"])
			for _, span := range t.cols {
				hidden = hidden || col >= span[0] && col <= span[1]
			}
			if err := d.cell(t, p, c, hidden); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *derived) cell(t *table, p cellPos, c *node, hidden bool) error {
	loc := t.at(p)
	d.attributes(loc, c)
	d.loose(loc, c)
	found := map[string]*node{}
	for _, k := range children(c) {
		switch k.Name {
		case "v", "f", "is":
			if found[k.Name] != nil {
				return errCorrupt
			}
			found[k.Name] = k
		case "extLst":
			d.extensions(loc, k)
		default:
			d.strange(loc, k)
		}
	}
	v, f, is := found["v"], found["f"], found["is"]
	for _, leaf := range []*node{v, f} {
		if leaf != nil {
			for _, k := range children(leaf) {
				d.strange(loc, k)
			}
		}
	}
	if v != nil {
		d.attributes(loc, v)
	}
	if c.Attrs["vm"] != "" {
		d.miss(loc, "embedded_object", []string{c.ID + "/@vm"}, []string{c.Attrs["vm"]})
	}
	if f != nil {
		d.attributes(loc, f)
		d.store(loc+"/f", direct(f))
		for _, a := range f.AttrOrder {
			if !declaration(a) {
				d.store(loc+"/f/@"+a, f.Attrs[a])
			}
		}
	}

	kind, value, present := c.Attrs["t"], "", false
	if kind == "inlineStr" {
		if v != nil {
			d.drop(loc, "unsupported", v)
		}
		if is != nil {
			value, present = d.rich(loc, is, true), true
		}
	} else {
		if is != nil {
			d.drop(loc, "unsupported", is)
		}
		if v != nil {
			value, present = direct(v), true
			switch kind {
			case "", "n":
				present = value != ""
			case "s":
				i, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || i < 0 || i >= len(d.strings) {
					return errCorrupt
				}
				value = d.rich(loc, d.strings[i], d.uses[i] == 0)
				d.uses[i]++
			case "str":
				value = decodeEscapes(value)
			case "b":
				word, ok := map[string]string{"0": "FALSE", "1": "TRUE"}[value]
				if !ok {
					return errCorrupt
				}
				value = word
			case "e", "d":
			default:
				d.drop(loc, "unsupported", c)
				return nil
			}
		}
	}
	if !present {
		if f != nil {
			d.drop(loc, "unsupported", c)
		} else {
			d.ignored["c"]++
		}
		return nil
	}
	if (kind == "" || kind == "n") && c.Attrs["s"] != "" {
		i, err := strconv.Atoi(c.Attrs["s"])
		if err != nil || i < 0 || i >= len(d.formats) {
			return errCorrupt
		}
		if d.formats[i] != "" {
			d.store(loc+"/@numFmt", d.formats[i])
		}
	}
	if value == "" {
		d.ignored["c"]++
		return nil
	}
	b := model.Block{Loc: loc, Kind: "cell", Text: value, Hidden: hidden}
	if i, ok := t.owner[p]; ok {
		m := t.merges[i]
		if m.a != p {
			d.drop(loc, "unsupported", c, value)
			return nil
		}
		b.RowSpan, b.ColSpan = m.b.row-m.a.row+1, m.b.col-m.a.col+1
	}
	d.blocks = append(d.blocks, b)
	return nil
}

// texts는 대체 글 속성과 하위 글자를 모은다.
func texts(n *node) (out []string) {
	for _, a := range []string{"name", "descr", "title", "text"} {
		if n.Attrs[a] != "" {
			out = append(out, n.Attrs[a])
		}
	}
	for _, k := range n.Kids {
		if k.Name == "" {
			out = append(out, k.Text)
		} else {
			out = append(out, texts(k)...)
		}
	}
	return out
}

// consume은 읽지 않는 부품과 거기서 이어지는 부품의 이름·글자를 모은다.
func (d *derived) consume(name string) []string {
	out := []string{name}
	if d.done[name] {
		return out
	}
	d.done[name] = true
	if _, ok := d.c.raw[name]; !ok {
		return out
	}
	if x := d.c.xml[name]; x != nil {
		out = append(out, texts(x)...)
	}
	for _, l := range d.c.links[name] {
		if l.outside {
			d.reached[name+"|"+l.id] = true
			out = append(out, l.target)
		} else {
			out = append(out, d.consume(l.target)...)
		}
	}
	return out
}

func (d *derived) follow(source string, n *node) (out []string) {
	for _, a := range n.AttrOrder {
		if !strings.HasPrefix(a, "r:") {
			continue
		}
		l, err := d.lookup(source, n.Attrs[a])
		switch {
		case err != nil:
		case l.outside:
			d.reached[source+"|"+l.id] = true
			out = append(out, l.target)
		default:
			out = append(out, d.consume(l.target)...)
		}
	}
	for _, k := range children(n) {
		out = append(out, d.follow(source, k)...)
	}
	return out
}

func within(n *node, seen map[string]bool) {
	seen[n.Name] = true
	for _, k := range children(n) {
		within(k, seen)
	}
}

func anchorReason(n *node) string {
	seen := map[string]bool{}
	within(n, seen)
	for _, rule := range [][2]string{{"c:chart", "chart"}, {"m:oMath", "equation"}, {"m:oMathPara", "equation"},
		{"xdr:pic", "image"}, {"xdr:sp", "diagram"}, {"xdr:grpSp", "diagram"}, {"xdr:cxnSp", "diagram"}, {"xdr:graphicFrame", "diagram"}} {
		if seen[rule[0]] {
			return rule[1]
		}
	}
	return "unknown_element"
}

func anchorLoc(t *table, anchor *node) string {
	loc := "sheet[" + t.name + "]"
	for _, from := range children(anchor) {
		if from.Name != "xdr:from" {
			continue
		}
		at := map[string]int{}
		for _, k := range children(from) {
			if v, err := strconv.Atoi(strings.TrimSpace(direct(k))); err == nil {
				at[k.Name] = v
			}
		}
		row, hasRow := at["xdr:row"]
		col, hasCol := at["xdr:col"]
		if hasRow && hasCol && row >= 0 && row < 1048576 && col >= 0 && col < 16384 {
			loc = t.at(cellPos{row + 1, col + 1})
		}
	}
	return loc
}

func (d *derived) attachments(t *table, source string) error {
	here := "sheet[" + t.name + "]"
	hasComments := len(d.related(source, "comments")) > 0
	for _, l := range d.c.links[source] {
		if l.outside {
			continue
		}
		switch l.kind {
		case "comments":
			x := d.c.xml[l.target]
			if x == nil {
				return errCorrupt
			}
			d.done[l.target] = true
			var authors []string
			d.outer(here, l.target, x.Kids[0])
			d.loose(here, x.Kids[0])
			for _, n := range children(x.Kids[0]) {
				d.outer(here, l.target, n)
				switch n.Name {
				case "authors":
					for _, a := range children(n) {
						authors = append(authors, direct(a))
					}
				case "commentList":
					d.loose(here, n)
					for _, c := range children(n) {
						loc := here
						if p, ok := position(c.Attrs["ref"]); ok {
							loc = t.at(p)
						}
						var values []string
						if i, err := strconv.Atoi(c.Attrs["authorId"]); err == nil && i >= 0 && i < len(authors) && authors[i] != "" {
							values = []string{authors[i]}
						}
						d.miss(loc, "unsupported", nil, append(values, texts(c)...))
					}
				default:
					d.miss(here, "unknown_element", nil, texts(n))
				}
			}
		case "drawing":
			x := d.c.xml[l.target]
			if x == nil {
				return errCorrupt
			}
			d.done[l.target] = true
			d.outer(here, l.target, x.Kids[0])
			d.loose(here, x.Kids[0])
			for _, anchor := range children(x.Kids[0]) {
				values := append(texts(anchor), d.follow(l.target, anchor)...)
				d.miss(anchorLoc(t, anchor), anchorReason(anchor), nil, values)
			}
		case "vmlDrawing":
			d.vml(here, l.target, hasComments)
		case "threadedComment", "pivotTable":
			d.miss(here, "unsupported", nil, d.consume(l.target))
		case "queryTable":
			d.miss(here, "external_ref", nil, d.consume(l.target))
		}
	}
	return nil
}

func (d *derived) instructions(name string, root *node) {
	for _, in := range root.Instructions {
		id := in.ID
		if !strings.HasPrefix(id, name+"#") {
			id = name + "#" + id
		}
		d.miss("document", "unsupported", []string{id}, []string{in.Value})
	}
}

func (d *derived) vml(here, name string, hasComments bool) {
	data, ok := d.c.raw[name]
	if !ok {
		return
	}
	d.done[name] = true
	root, err := readXML(data, func(n xml.Name) string { return n.Local }, xml.HTMLEntity)
	if err != nil {
		d.miss(here, "unsupported", nil, []string{name})
		return
	}
	d.instructions(name, root)
	shapes := set(`shape rect oval line group textbox image roundrect polyline`)
	var visit func(*node)
	visit = func(n *node) {
		switch {
		case n.Name == "shapetype" || n.Name == "shapelayout":
		case shapes[n.Name]:
			note := false
			var outside []string
			var scan func(*node)
			scan = func(k *node) {
				if k.Name == "ClientData" {
					note = note || k.Attrs["ObjectType"] == "Note"
					return
				}
				if k.Name == "" {
					outside = append(outside, k.Text)
				}
				for _, child := range k.Kids {
					scan(child)
				}
			}
			scan(n)
			if !hasComments || !note || len(outside) > 0 {
				d.miss(here, "embedded_object", nil, append([]string{name}, outside...))
			}
		default:
			if n.Name == "" && strings.TrimSpace(n.Text) != "" {
				d.miss(here, "unsupported", nil, []string{n.Text})
			}
			for _, k := range n.Kids {
				visit(k)
			}
		}
	}
	visit(root)
}

var quiet = []struct {
	match func(string) bool
	kind  string
}{
	{func(n string) bool { return n == "[Content_Types].xml" || strings.HasSuffix(n, ".rels") }, "package"},
	{func(n string) bool { return strings.HasPrefix(n, "xl/theme/") }, "theme"},
	{func(n string) bool { return n == "xl/calcChain.xml" }, "calcChain"},
	{func(n string) bool { return n == "xl/metadata.xml" }, "metadata"},
	{func(n string) bool { return n == "docProps/app.xml" }, "app"},
	{func(n string) bool { return strings.HasPrefix(n, "docProps/thumbnail.") }, "thumbnail"},
	{func(n string) bool { return strings.HasPrefix(n, "xl/printerSettings/") }, "printerSettings"},
	{func(n string) bool { return strings.HasPrefix(n, "xl/persons/") }, "persons"},
}

// rest는 남은 부품과 외부 관계를 누락으로 요구한다.
func (d *derived) rest() {
	for _, name := range d.c.order {
		connection := strings.HasPrefix(name, "xl/externalLinks/") || name == "xl/connections.xml"
		if connection && !d.done[name] && !strings.HasSuffix(name, ".rels") {
			d.miss("document", "external_ref", nil, d.consume(name))
		}
	}
next:
	for _, name := range d.c.order {
		if d.done[name] {
			continue
		}
		for _, q := range quiet {
			if q.match(name) {
				d.ignored["part:"+q.kind]++
				continue next
			}
		}
		reason := "unknown_element"
		for prefix, r := range map[string]string{"xl/media/": "image", "xl/charts/": "chart",
			"xl/embeddings/": "embedded_object", "xl/activeX/": "embedded_object", "xl/ctrlProps/": "embedded_object"} {
			if strings.HasPrefix(name, prefix) {
				reason = r
			}
		}
		d.miss("document", reason, nil, d.consume(name))
	}
	for _, source := range slices.Sorted(maps.Keys(d.c.links)) {
		for _, l := range d.c.links[source] {
			if l.outside && !d.reached[source+"|"+l.id] {
				d.miss("document", "external_ref", nil, []string{l.target})
			}
		}
	}
}

func (d *derived) packaging() {
	for _, name := range d.c.order {
		root := d.c.xml[name]
		if root == nil {
			continue
		}
		d.instructions(name, root)
		var known map[string]bool
		switch {
		case strings.HasSuffix(name, ".rels") && strings.Contains(name, "_rels/"):
			known = set("Relationship")
		case name == "[Content_Types].xml":
			known = set("Default Override")
		default:
			continue
		}
		top := root.Kids[0]
		d.outer("document", name, top)
		d.loose("document", top)
		for _, n := range children(top) {
			if !known[n.Name] || len(children(n)) > 0 || strings.TrimSpace(direct(n)) != "" {
				d.miss("document", "unknown_element", nil, append([]string{name}, texts(n)...))
			}
		}
	}
}
