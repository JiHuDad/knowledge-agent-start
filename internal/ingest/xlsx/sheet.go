package xlsx

// 통합 문서 해석: 시트 순서, 셀, 병합, 숨김, 그리고 읽지 않는 것의 누락 보고.

import (
	"context"
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

const (
	maxColumn  = 16384
	maxRow     = 1048576
	maxCovered = 2_000_000 // 병합이 덮는 칸 수의 합
)

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	// 글자를 담지 않는 시트 설정. 하위 요소는 formatting에 있어야 한다.
	sheetSettings = words(`sheetPr dimension sheetViews sheetFormatPr cols phoneticPr ignoredErrors autoFilter
		sortState sheetCalcPr conditionalFormatting sheetProtection printOptions pageMargins pageSetup rowBreaks colBreaks`)
	formatting = words(`outlinePr pageSetUpPr tabColor sheetView pane selection pivotSelection col brk filterColumn
		filters filter dateGroupItem customFilters customFilter top10 dynamicFilter colorFilter iconFilter sortState
		sortCondition cfRule formula colorScale dataBar iconSet cfvo color ignoredError`)
	runFormatting = words(`rPr rFont charset family b i strike outline shadow condense extend color sz u vertAlign scheme`)
	cellAttrs     = words(`r s t cm vm ph`)
	rowAttrs      = words(`r spans s customFormat ht hidden customHeight outlineLevel collapsed thickTop thickBot ph`)
	formulaAttrs  = words(`t aca ref dt2D dtr del1 del2 r1 r2 ca si bx xml:space`)
	linkAttrs     = words(`ref r:id location display tooltip`)
	sheetAttrs    = words(`name sheetId state r:id`)
	textAttrs     = words(`xml:space`)
	// 내용을 감싸는 요소의 표준 속성. 여기 없는 속성은 누락이다.
	containerAttrs = map[string]map[string]bool{
		"workbook": words(`conformance xml:space`), "worksheet": words(`xml:space`), "sst": words(`count uniqueCount xml:space`),
		"sheetData": nil, "sheets": nil, "definedNames": nil, "hyperlinks": nil, "si": nil, "is": nil, "r": nil, "rPr": nil,
		"mergeCells": words(`count`), "extLst": nil, "ext": words(`uri`), "cols": nil, "sheetViews": nil,
		"bookViews": nil, "customWorkbookViews": nil, "functionGroups": words(`builtInGroupCount`),
		"externalReferences": nil, "pivotCaches": nil, "tableParts": words(`count`), "ignoredErrors": nil,
		"rowBreaks": words(`count manualBreakCount`), "colBreaks": words(`count manualBreakCount`),
		"headerFooter":    words(`differentOddEven differentFirst scaleWithDoc alignWithMargins`),
		"dataValidations": words(`disablePrompts xWindow yWindow count`),
		"sheetPr": words(`syncHorizontal syncVertical syncRef transitionEvaluation transitionEntry published codeName
			filterMode enableFormatConditionsCalculation`),
		"conditionalFormatting": words(`pivot sqref`), "autoFilter": words(`ref`),
		"sortState":    words(`columnSort caseSensitive sortMethod ref`),
		"filterColumn": words(`colId hiddenButton showButton`), "filters": words(`blank calendarType`),
		"customFilters": words(`and`),
		// 합계에 넣지 않는 부품의 감싸는 요소.
		"comments": nil, "authors": nil, "commentList": nil, "xdr:wsDr": nil, "Relationships": nil, "Types": nil,
	}
	// 값을 잃지 않고 건너뛰는 확장 속성의 접두사.
	ignorablePrefix = words(`x14ac xr xr2 xr3 xr6 xr10 mc`)
	// 통합 문서에서 흔한 편집기 정보. 읽을 내용이 없다.
	editorInfo = words(`x15:workbookPr x14:workbookPr xcalcf:calcFeatures xcalcf:feature x15ac:absPath xr:revisionPtr`)
)

type reader struct {
	ctx     context.Context
	doc     *model.Document
	p       *pack
	used    map[string]bool // 내용을 처리한 부품
	linked  map[string]bool // 처리한 외부 관계
	units   []track.Claim
	sources []model.SourceValue
	shared  []*track.Node
	refs    []int // 공유 문자열 참조 수
	formats []string
	covered int
}

func (r *reader) ignore(name string) { r.doc.Ignored[name]++ }

func (r *reader) value(source, v string) {
	r.sources = append(r.sources, model.SourceValue{Source: source, Value: v})
}

// report는 누락 행 하나를 적는다. 연결한 원본 단위의 값과 extra를 모두 Detail에 남긴다.
func (r *reader) report(loc, reason, label string, claims []track.Claim, extra ...string) {
	var b strings.Builder
	b.WriteString(label)
	for _, c := range claims {
		if c.Kind == track.Text || c.Kind == track.Attribute {
			b.WriteString(" {" + c.Value + "}")
		}
	}
	for _, e := range extra {
		b.WriteString(" {" + e + "}")
	}
	track.AddGap(r.doc, loc, reason, b.String(), claims...)
}

func skipAttr(_, attribute string) bool {
	return attribute == "xmlns" || strings.HasPrefix(attribute, "xmlns:")
}

func (r *reader) unknown(loc string, n *track.Node) {
	r.report(loc, "unknown_element", "모르는 요소 <"+n.Name+">", track.Deep(n, skipAttr))
}

// strays는 글자를 담지 않는 요소에 직접 쓴 글자를 보고한다.
func (r *reader) strays(loc string, n *track.Node) {
	for _, k := range n.Kids {
		if track.IsText(k) {
			r.report(loc, "unknown_element", "요소 <"+n.Name+">의 예상 밖 글자", []track.Claim{track.TextClaim(k)})
		}
	}
}

// unlisted는 허용 목록에도 건너뛰는 확장에도 없는 속성 이름을 문서 순서로 낸다.
func unlisted(n *track.Node, allowed map[string]bool) (keys []string) {
	for _, key := range n.AttrOrder {
		prefix, _, prefixed := strings.Cut(key, ":")
		if !allowed[key] && !skipAttr("", key) && !(prefixed && ignorablePrefix[prefix]) {
			keys = append(keys, key)
		}
	}
	return keys
}

func (r *reader) attrs(loc string, n *track.Node, allowed map[string]bool) {
	for _, key := range unlisted(n, allowed) {
		r.report(loc, "unknown_element", "모르는 속성 "+n.Name+"/@"+key, []track.Claim{track.AttrClaim(n, key)})
	}
}

// container는 감싸는 요소의 모르는 속성을 보고한다. 목록에 없는 요소는 검사하지 않는다.
func (r *reader) container(loc string, n *track.Node) {
	if allowed, ok := containerAttrs[n.Name]; ok {
		r.attrs(loc, n, allowed)
	}
}

// wrapper는 합계에 넣지 않는 부품의 container다. 원본 단위 없이 값만 남긴다.
func (r *reader) wrapper(loc, part string, n *track.Node) {
	allowed, ok := containerAttrs[n.Name]
	if !ok {
		return
	}
	for _, key := range unlisted(n, allowed) {
		r.report(loc, "unknown_element", "모르는 속성 "+n.Name+"/@"+key, nil, part, n.Attrs[key])
	}
}

// settings는 설정 요소와 그 하위를 ignored에 센다. 목록에 없는 하위 요소와 글자는 누락이다.
func (r *reader) settings(loc string, n *track.Node, allowed map[string]bool, formula func(string)) {
	r.ignore(n.Name)
	r.container(loc, n)
	if n.Name == "formula" && formula != nil {
		formula(text(n))
	} else {
		r.strays(loc, n)
	}
	for _, k := range elements(n) {
		if allowed[k.Name] {
			r.settings(loc, k, allowed, formula)
		} else {
			r.unknown(loc, k)
		}
	}
}

// trace는 부품을 원본 단위 대사 대상으로 등록한다.
func (r *reader) trace(pt *part) *track.Node {
	r.used[pt.name] = true
	pt.prefix()
	r.units = append(r.units, track.Claims(pt.root, skipAttr)...)
	return top(pt)
}

func (r Reader) parse(ctx context.Context, file string, doc *model.Document) error {
	p, err := load(ctx, file, r.Limits.withDefaults())
	if err != nil {
		return err
	}
	if err := p.parseAll(ctx, doc.Ignored); err != nil {
		return err
	}
	w := &reader{ctx: ctx, doc: doc, p: p, used: map[string]bool{}, linked: map[string]bool{}}
	if err := w.workbook(); err != nil {
		return err
	}
	w.leftovers()
	w.packaging()
	doc.SourceValues = w.sources
	if len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		w.report("document", "empty", "읽을 글이 없음", nil)
	}
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	doc.Trace = track.Tally(w.units, doc.Gaps, false)
	return nil
}

type sheet struct{ name, state, rel string }

func (r *reader) workbook() error {
	var main string
	for _, rel := range r.p.rels[""] {
		if rel.kind == "officeDocument" && !rel.external {
			main = rel.target
		}
	}
	book, err := r.p.required(main)
	if err != nil {
		return err
	}
	root := r.trace(book)
	if root.Name != "workbook" {
		return corrupt("통합 문서가 아님: <%s>", root.Name)
	}
	r.properties()

	var sheets []sheet
	var names []*track.Node
	date1904 := ""
	r.container("document", root)
	r.strays("document", root)
	for _, n := range elements(root) {
		switch n.Name {
		case "sheets":
			r.container("document", n)
			r.strays("document", n)
			for _, s := range elements(n) {
				if s.Name != "sheet" {
					r.unknown("document", s)
					continue
				}
				r.attrs("document", s, sheetAttrs)
				r.strays("document", s)
				for _, k := range elements(s) {
					r.unknown("document", k)
				}
				sheets = append(sheets, sheet{s.Attrs["name"], s.Attrs["state"], s.Attrs["r:id"]})
			}
		case "definedNames":
			r.container("document", n)
			r.strays("document", n)
			for _, d := range elements(n) {
				if d.Name != "definedName" {
					r.unknown("document", d)
					continue
				}
				for _, k := range elements(d) {
					r.unknown("document", k)
				}
				names = append(names, d)
			}
		case "workbookPr":
			date1904 = n.Attrs["date1904"]
			r.settings("document", n, nil, nil)
		case "fileVersion", "workbookProtection", "calcPr", "oleSize", "fileRecoveryPr", "fileSharing", "webPublishing":
			r.settings("document", n, nil, nil)
		case "bookViews":
			r.settings("document", n, words("workbookView"), nil)
		case "customWorkbookViews":
			r.settings("document", n, words("customWorkbookView"), nil)
		case "functionGroups":
			r.settings("document", n, words("functionGroup"), nil)
		case "externalReferences":
			r.settings("document", n, words("externalReference"), nil) // 내용은 관계에서 보고한다.
		case "pivotCaches":
			r.settings("document", n, words("pivotCache"), nil)
		case "extLst":
			r.container("document", n)
			r.strays("document", n)
			for _, ext := range elements(n) {
				if ext.Name == "ext" && allEditorInfo(ext) {
					r.container("document", ext)
					r.ignore("ext")
				} else {
					r.unknown("document", ext)
				}
			}
		case "mc:AlternateContent", "xr:revisionPtr":
			if editorOnly(n) {
				r.ignore(n.Name)
			} else {
				r.unknown("document", n)
			}
		default:
			r.unknown("document", n)
		}
	}
	if date1904 != "" {
		r.value("workbook/@date1904", date1904)
	}
	for i, d := range names {
		id := fmt.Sprintf("definedName[%d]", i+1)
		for _, key := range d.AttrOrder {
			if !skipAttr("", key) {
				r.value(id+"/@"+key, d.Attrs[key])
			}
		}
		r.value(id, text(d))
	}

	if err := r.styles(book.name); err != nil {
		return err
	}
	if err := r.sharedStrings(book.name); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range sheets {
		key := strings.ToLower(s.name)
		if s.name == "" || !utf8.ValidString(s.name) || strings.ContainsAny(s.name, `[]/\:*?`) || seen[key] {
			return corrupt("시트 이름이 비었거나 중복·금지 문자: %q", s.name)
		}
		seen[key] = true
		if err := r.sheet(book.name, s); err != nil {
			return err
		}
	}
	r.unreferenced()
	return nil
}

func allEditorInfo(n *track.Node) bool {
	for _, k := range n.Kids {
		if track.IsText(k) || k.Name != "" && (!editorInfo[k.Name] || !allEditorInfo(k)) {
			return false
		}
	}
	return true
}

// editorOnly는 대체 구문(mc) 안에 편집기 정보만 있는지 본다.
func editorOnly(n *track.Node) bool {
	for _, k := range n.Kids {
		switch {
		case track.IsText(k):
			return false
		case k.Name == "":
		case k.Name == "mc:Choice" || k.Name == "mc:Fallback":
			if !editorOnly(k) {
				return false
			}
		case !editorInfo[k.Name]:
			return false
		}
	}
	return true
}

// properties는 문서 속성의 글자를 원본 값으로 남긴다.
func (r *reader) properties() {
	for _, rel := range r.p.rels[""] {
		if rel.external || rel.kind != "core-properties" && rel.kind != "custom-properties" {
			continue
		}
		pt := r.p.parts[rel.target]
		if pt == nil || pt.root == nil {
			continue
		}
		r.used[pt.name] = true
		var walk func(n *track.Node, at string)
		walk = func(n *track.Node, at string) {
			if name := n.Attrs["name"]; name != "" {
				at += "[" + name + "]"
			}
			for _, k := range n.Kids {
				if track.IsText(k) {
					r.value(at, k.Text)
					if strings.HasSuffix(n.Name, ":title") {
						r.doc.Title = k.Text
					}
				} else if k.Name != "" {
					walk(k, at+"/"+k.Name)
				}
			}
		}
		walk(top(pt), rel.target)
	}
}

func (r *reader) related(source, kind string) []relation {
	var out []relation
	for _, rel := range r.p.rels[source] {
		if rel.kind == kind && !rel.external {
			out = append(out, rel)
		}
	}
	return out
}

func (r *reader) styles(book string) error {
	rels := r.related(book, "styles")
	if len(rels) == 0 {
		return nil
	}
	pt, err := r.p.required(rels[0].target)
	if err != nil {
		return err
	}
	r.used[pt.name] = true
	r.keepTexts(pt.name, pt.root)
	custom := map[string]string{}
	var xfs []string
	for _, n := range elements(top(pt)) {
		for _, k := range elements(n) {
			switch {
			case n.Name == "numFmts" && k.Name == "numFmt":
				custom[k.Attrs["numFmtId"]] = k.Attrs["formatCode"]
			case n.Name == "cellXfs" && k.Name == "xf":
				xfs = append(xfs, k.Attrs["numFmtId"])
			}
		}
	}
	for _, id := range xfs {
		switch code, ok := custom[id]; {
		case ok:
			r.formats = append(r.formats, code)
		case id == "" || id == "0":
			r.formats = append(r.formats, "")
		default:
			r.formats = append(r.formats, "builtin:"+id)
		}
	}
	return nil
}

func (r *reader) sharedStrings(book string) error {
	rels := r.related(book, "sharedStrings")
	if len(rels) == 0 {
		return nil
	}
	pt, err := r.p.required(rels[0].target)
	if err != nil {
		return err
	}
	if r.used[pt.name] {
		return corrupt("부품을 두 번 가리킴: %s", pt.name)
	}
	root := r.trace(pt)
	if root.Name != "sst" {
		return corrupt("공유 문자열 부품이 아님")
	}
	r.container("document", root)
	r.strays("document", root)
	for _, n := range elements(root) {
		switch n.Name {
		case "si":
			r.shared = append(r.shared, n)
		case "extLst":
			r.extensions("document", n)
		default:
			r.unknown("document", n)
		}
	}
	r.refs = make([]int, len(r.shared))
	return nil
}

func (r *reader) extensions(loc string, n *track.Node) {
	r.container(loc, n)
	r.strays(loc, n)
	if len(elements(n)) == 0 {
		r.ignore("extLst")
	}
	for _, ext := range elements(n) {
		r.unknown(loc, ext)
	}
}

// richText는 si와 is의 글자를 낸다. 윗주(rPh)는 셀 글자에 섞지 않는다.
func (r *reader) richText(loc string, n *track.Node) string {
	var b strings.Builder
	leaf := func(t *track.Node) {
		r.attrs(loc, t, textAttrs)
		for _, k := range elements(t) {
			r.unknown(loc, k)
		}
		b.WriteString(unescape(text(t)))
	}
	r.container(loc, n)
	r.strays(loc, n)
	for _, k := range elements(n) {
		switch k.Name {
		case "t":
			leaf(k)
		case "r":
			r.container(loc, k)
			r.strays(loc, k)
			for _, part := range elements(k) {
				switch part.Name {
				case "t":
					leaf(part)
				case "rPr":
					r.settings(loc, part, runFormatting, nil)
				default:
					r.unknown(loc, part)
				}
			}
		case "rPh":
			r.report(loc, "unsupported", "윗주(rPh)", track.Deep(k, skipAttr))
		case "phoneticPr":
			r.settings(loc, k, nil, nil)
		default:
			r.unknown(loc, k)
		}
	}
	return b.String()
}

// unescape는 OOXML 글자의 _xHHHH_ 표기를 원래 문자로 바꾼다.
func unescape(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+7 <= len(s) && s[i] == '_' && s[i+1] == 'x' && s[i+6] == '_' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil && utf8.ValidRune(rune(v)) {
				b.WriteRune(rune(v))
				i += 6
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unreferenced는 어느 셀도 가리키지 않는 공유 문자열을 보고한다.
func (r *reader) unreferenced() {
	for i, n := range r.shared {
		if r.refs[i] > 0 {
			continue
		}
		claims := track.Deep(n, skipAttr)
		if slices.ContainsFunc(claims, func(c track.Claim) bool { return c.Kind == track.Text }) {
			r.report("document", "unsupported", "참조되지 않은 공유 문자열", claims)
		} else {
			r.richText("document", n)
		}
	}
}

func column(letters string) int {
	n := 0
	for _, c := range letters {
		if c < 'A' || c > 'Z' || n > maxColumn {
			return 0
		}
		n = n*26 + int(c-'A'+1)
	}
	if n > maxColumn {
		return 0
	}
	return n
}

func letters(col int) string {
	var s string
	for ; col > 0; col = (col - 1) / 26 {
		s = string(rune('A'+(col-1)%26)) + s
	}
	return s
}

type point struct{ row, col int }

func (p point) String() string { return letters(p.col) + strconv.Itoa(p.row) }

func address(s string) (point, bool) {
	i := strings.IndexFunc(s, func(c rune) bool { return c >= '0' && c <= '9' })
	if i < 1 {
		return point{}, false
	}
	row, err := strconv.Atoi(s[i:])
	p := point{row, column(s[:i])}
	return p, err == nil && p.col > 0 && row >= 1 && row <= maxRow && p.String() == s
}

func area(s string) (from, to point, ok bool) {
	a, b, two := strings.Cut(s, ":")
	if !two {
		b = a
	}
	from, ok1 := address(a)
	to, ok2 := address(b)
	return from, to, ok1 && ok2 && from.row <= to.row && from.col <= to.col
}

func truth(s string) bool { return s == "1" || s == "true" }

type grid struct {
	name    string
	hidden  bool
	columns [][2]int
	spans   map[point][2]int // 병합 시작 칸 → 행, 열
	covered map[point]point  // 시작이 아닌 칸 → 시작 칸
	seen    map[point]bool
}

func (g *grid) loc(p point) string { return "sheet[" + g.name + "]/" + p.String() }

func (r *reader) sheet(book string, s sheet) error {
	rel, err := r.p.relation(book, s.rel)
	if err != nil {
		return err
	}
	at := "sheet[" + s.name + "]"
	r.value(at, s.name)
	if s.state != "" && s.state != "visible" {
		r.value(at+"/@state", s.state)
	}
	if rel.external {
		return corrupt("시트가 외부를 가리킴: %s", s.name)
	}
	if rel.kind == "chartsheet" || rel.kind == "dialogsheet" {
		reason := "chart"
		if rel.kind == "dialogsheet" {
			reason = "unsupported"
		}
		r.report(at, reason, rel.kind, nil, r.lossy(rel.target)...)
		return nil
	}
	if rel.kind != "worksheet" {
		return corrupt("모르는 시트 종류: %s", rel.kind)
	}
	pt, err := r.p.required(rel.target)
	if err != nil {
		return err
	}
	if r.used[pt.name] {
		return corrupt("부품을 두 번 가리킴: %s", pt.name)
	}
	root := r.trace(pt)
	if root.Name != "worksheet" {
		return corrupt("시트 부품이 아님: %s", pt.name)
	}
	g := &grid{name: s.name, hidden: s.state == "hidden" || s.state == "veryHidden",
		spans: map[point][2]int{}, covered: map[point]point{}, seen: map[point]bool{}}
	var merges []string
	if err := r.layout(g, root, &merges); err != nil {
		return err
	}

	var formulas []string
	var links, tables []*track.Node
	r.container(at, root)
	r.strays(at, root)
	for _, n := range elements(root) {
		switch {
		case n.Name == "sheetData":
			if err := r.rows(g, n); err != nil {
				return err
			}
		case n.Name == "mergeCells":
		case sheetSettings[n.Name]:
			r.settings(at, n, formatting, func(f string) { formulas = append(formulas, f) })
		case n.Name == "hyperlinks":
			r.container(at, n)
			r.strays(at, n)
			for _, h := range elements(n) {
				if h.Name == "hyperlink" {
					links = append(links, h)
				} else {
					r.unknown(at, h)
				}
			}
		case n.Name == "headerFooter":
			r.headerFooter(at, n)
		case n.Name == "dataValidations":
			r.validations(g, n)
		case n.Name == "tableParts":
			r.settings(at, n, words("tablePart"), nil)
			for _, t := range elements(n) {
				if t.Name == "tablePart" {
					tables = append(tables, t)
				}
			}
		case n.Name == "drawing" || n.Name == "legacyDrawing":
			// 내용은 관계를 따라 아래에서 읽는다.
			if _, err := r.p.relation(pt.name, n.Attrs["r:id"]); err != nil {
				return err
			}
			r.settings(at, n, nil, nil)
		case n.Name == "picture" || n.Name == "legacyDrawingHF":
			r.report(at, "image", "시트 배경 또는 머리글 그림", track.Deep(n, skipAttr))
		case n.Name == "oleObjects" || n.Name == "controls":
			r.report(at, "embedded_object", n.Name, track.Deep(n, skipAttr))
		case n.Name == "extLst":
			r.extensions(at, n)
		default:
			r.unknown(at, n)
		}
	}
	for i, m := range merges {
		r.value(fmt.Sprintf("%s/merge[%d]", at, i+1), m)
	}
	for i, f := range formulas {
		r.value(fmt.Sprintf("%s/conditionalFormatting/formula[%d]", at, i+1), f)
	}
	if err := r.hyperlinks(g, pt.name, links); err != nil {
		return err
	}
	for i, t := range tables {
		rel, err := r.p.relation(pt.name, t.Attrs["r:id"])
		if err != nil {
			return err
		}
		table, err := r.p.required(rel.target)
		if err != nil {
			return err
		}
		r.used[table.name] = true
		n := top(table)
		id := fmt.Sprintf("%s/table[%d]", at, i+1)
		r.value(id, n.Attrs["displayName"]+"!"+n.Attrs["ref"])
		r.keepTexts(id, table.root)
	}
	return r.attached(g, pt.name)
}

// keepTexts는 셀 내용이 아닌 부품의 글자(표의 열 수식 등)를 원본 값으로 남긴다.
func (r *reader) keepTexts(source string, n *track.Node) {
	for _, k := range n.Kids {
		if track.IsText(k) {
			r.value(source+"/text", k.Text)
		} else if k.Name != "" {
			r.keepTexts(source, k)
		}
	}
}

// layout은 셀보다 먼저 알아야 하는 열 숨김과 병합을 읽는다.
func (r *reader) layout(g *grid, root *track.Node, merges *[]string) error {
	at := "sheet[" + g.name + "]"
	for _, n := range elements(root) {
		switch n.Name {
		case "cols":
			for _, c := range elements(n) {
				if c.Name != "col" || !truth(c.Attrs["hidden"]) {
					continue
				}
				from, err1 := strconv.Atoi(c.Attrs["min"])
				to, err2 := strconv.Atoi(c.Attrs["max"])
				if err1 != nil || err2 != nil {
					return corrupt("열 범위 손상")
				}
				g.columns = append(g.columns, [2]int{from, to})
			}
		case "mergeCells":
			r.container(at, n)
			r.strays(at, n)
			for _, m := range elements(n) {
				if m.Name != "mergeCell" {
					r.unknown(at, m)
					continue
				}
				r.attrs(at, m, words("ref"))
				r.strays(at, m)
				for _, k := range elements(m) {
					r.unknown(at, k)
				}
				from, to, ok := area(m.Attrs["ref"])
				if !ok {
					return corrupt("병합 범위 손상: %q", m.Attrs["ref"])
				}
				rows, cols := to.row-from.row+1, to.col-from.col+1
				if r.covered += rows * cols; r.covered > maxCovered {
					return rejected("limit", "병합 칸 수 상한 초과")
				}
				for row := from.row; row <= to.row; row++ {
					for col := from.col; col <= to.col; col++ {
						p := point{row, col}
						if _, ok := g.covered[p]; ok || g.spans[p] != ([2]int{}) {
							return corrupt("겹치는 병합: %s", m.Attrs["ref"])
						}
						if p != from {
							g.covered[p] = from
						}
					}
				}
				g.spans[from] = [2]int{rows, cols}
				*merges = append(*merges, m.Attrs["ref"])
			}
		}
	}
	return nil
}

func (r *reader) rows(g *grid, data *track.Node) error {
	at := "sheet[" + g.name + "]"
	r.container(at, data)
	r.strays(at, data)
	row := 0
	for _, n := range elements(data) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if n.Name != "row" {
			r.unknown(at, n)
			continue
		}
		r.attrs(at, n, rowAttrs)
		r.strays(at, n)
		if v, ok := n.Attrs["r"]; ok {
			number, err := strconv.Atoi(v)
			if err != nil {
				return corrupt("행 번호 손상: %q", v)
			}
			row = number
		} else {
			row++
		}
		if row < 1 || row > maxRow {
			return corrupt("행 번호 범위 밖: %d", row)
		}
		col := 0
		for _, c := range elements(n) {
			if c.Name != "c" {
				r.unknown(at, c)
				continue
			}
			p := point{row, col + 1}
			if v, ok := c.Attrs["r"]; ok {
				q, valid := address(v)
				if !valid || q.row != row {
					return corrupt("셀 주소 손상: %q", v)
				}
				p = q
			}
			col = p.col
			if col > maxColumn || g.seen[p] {
				return corrupt("셀 주소가 중복이거나 범위 밖: %s", p)
			}
			g.seen[p] = true
			hidden := g.hidden || truth(n.Attrs["hidden"]) ||
				slices.ContainsFunc(g.columns, func(c [2]int) bool { return p.col >= c[0] && p.col <= c[1] })
			if err := r.cell(g, p, c, hidden); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *reader) cell(g *grid, p point, c *track.Node, hidden bool) error {
	loc := g.loc(p)
	r.attrs(loc, c, cellAttrs)
	r.strays(loc, c)
	var v, f, is *track.Node
	for _, k := range elements(c) {
		var slot **track.Node
		switch k.Name {
		case "v":
			slot = &v
		case "f":
			slot = &f
		case "is":
			slot = &is
		case "extLst":
			r.extensions(loc, k)
			continue
		default:
			r.unknown(loc, k)
			continue
		}
		if *slot != nil {
			return corrupt("%s: <%s> 중복", loc, k.Name)
		}
		*slot = k
	}
	for _, leaf := range []*track.Node{v, f} {
		if leaf != nil {
			for _, k := range elements(leaf) {
				r.unknown(loc, k)
			}
		}
	}
	if v != nil {
		r.attrs(loc, v, textAttrs)
	}
	if c.Attrs["vm"] != "" {
		r.report(loc, "embedded_object", "셀에 연결된 값 객체(vm)", []track.Claim{track.AttrClaim(c, "vm")})
	}
	if f != nil {
		r.attrs(loc, f, formulaAttrs)
		r.value(loc+"/f", text(f))
		for _, key := range f.AttrOrder {
			if !skipAttr("", key) {
				r.value(loc+"/f/@"+key, f.Attrs[key])
			}
		}
	}

	kind := c.Attrs["t"]
	var value string
	present := false
	switch {
	case kind == "inlineStr":
		if v != nil {
			r.report(loc, "unsupported", "inlineStr 셀의 <v>", track.Deep(v, skipAttr))
		}
		if is != nil {
			value, present = r.richText(loc, is), true
		}
	default:
		if is != nil {
			r.report(loc, "unsupported", "inlineStr이 아닌 셀의 <is>", track.Deep(is, skipAttr))
		}
		if v == nil {
			break
		}
		raw := text(v)
		value, present = raw, true
		switch kind {
		case "", "n":
			present = raw != ""
		case "s":
			i, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || i < 0 || i >= len(r.shared) {
				return corrupt("%s: 공유 문자열 번호 손상 %q", loc, raw)
			}
			// 첫 참조에서만 내부 요소의 누락을 보고한다.
			if r.refs[i] == 0 {
				value = r.richText(loc, r.shared[i])
			} else {
				value = plain(r.shared[i])
			}
			r.refs[i]++
		case "str":
			value = unescape(raw)
		case "b":
			switch raw {
			case "1":
				value = "TRUE"
			case "0":
				value = "FALSE"
			default:
				return corrupt("%s: 불리언 값 손상 %q", loc, raw)
			}
		case "e", "d":
		default:
			r.report(loc, "unsupported", "모르는 셀 형식", track.Deep(c, skipAttr))
			return nil
		}
	}
	if !present {
		if f != nil {
			r.report(loc, "unsupported", "수식의 계산값 없음", track.Deep(c, skipAttr))
		} else {
			r.ignore("c")
		}
		return nil
	}
	if (kind == "" || kind == "n") && c.Attrs["s"] != "" {
		i, err := strconv.Atoi(c.Attrs["s"])
		if err != nil || i < 0 || i >= len(r.formats) {
			return corrupt("%s: 서식 번호 손상 %q", loc, c.Attrs["s"])
		}
		if r.formats[i] != "" {
			r.value(loc+"/@numFmt", r.formats[i])
		}
	}
	if value == "" {
		r.ignore("c")
		return nil
	}
	if first, ok := g.covered[p]; ok {
		r.report(loc, "unsupported", "병합에 가려진 칸("+g.loc(first)+")의 값", track.Deep(c, skipAttr), value)
		return nil
	}
	block := model.Block{Loc: loc, Kind: "cell", Text: value, Hidden: hidden}
	if span, ok := g.spans[p]; ok {
		block.RowSpan, block.ColSpan = span[0], span[1]
	}
	r.doc.Blocks = append(r.doc.Blocks, block)
	return nil
}

// plain은 이미 보고한 공유 문자열의 글자만 다시 낸다.
func plain(si *track.Node) string {
	var b strings.Builder
	for _, k := range elements(si) {
		switch k.Name {
		case "t":
			b.WriteString(unescape(text(k)))
		case "r":
			for _, t := range elements(k) {
				if t.Name == "t" {
					b.WriteString(unescape(text(t)))
				}
			}
		}
	}
	return b.String()
}

func (r *reader) headerFooter(at string, n *track.Node) {
	r.ignore(n.Name)
	r.container(at, n)
	r.strays(at, n)
	known := words("oddHeader oddFooter evenHeader evenFooter firstHeader firstFooter")
	for _, k := range elements(n) {
		switch {
		case !known[k.Name] || len(elements(k)) > 0:
			r.unknown(at, k)
		case text(k) != "":
			r.report(at, "unsupported", "머리글·바닥글 "+k.Name, track.Deep(k, skipAttr))
		default:
			r.ignore(k.Name)
		}
	}
}

func (r *reader) validations(g *grid, n *track.Node) {
	at := "sheet[" + g.name + "]"
	r.ignore(n.Name)
	r.container(at, n)
	r.strays(at, n)
	for _, d := range elements(n) {
		if d.Name != "dataValidation" {
			r.unknown(at, d)
			continue
		}
		loc := at
		if fields := strings.Fields(d.Attrs["sqref"]); len(fields) > 0 {
			if from, _, ok := area(fields[0]); ok {
				loc = g.loc(from)
			}
		}
		r.report(loc, "unsupported", "데이터 유효성 검사", track.Deep(d, skipAttr))
	}
}

func (r *reader) hyperlinks(g *grid, source string, links []*track.Node) error {
	for _, h := range links {
		from, _, ok := area(h.Attrs["ref"])
		if !ok {
			return corrupt("하이퍼링크 범위 손상: %q", h.Attrs["ref"])
		}
		loc := g.loc(from)
		r.attrs(loc, h, linkAttrs)
		r.strays(loc, h)
		for _, k := range elements(h) {
			r.unknown(loc, k)
		}
		at := loc + "/hyperlink/@"
		for _, key := range []string{"ref", "location", "display", "tooltip"} {
			if v, ok := h.Attrs[key]; ok {
				r.value(at+key, v)
			}
		}
		id, ok := h.Attrs["r:id"]
		if !ok {
			continue
		}
		rel, err := r.p.relation(source, id)
		if err != nil {
			return err
		}
		r.value(at+"target", rel.target)
		if rel.external {
			r.linked[source+"\x00"+rel.id] = true
			r.report(loc, "external_ref", "외부 하이퍼링크(열지 않음)", track.Deep(h, skipAttr), rel.target)
		}
	}
	return nil
}

// lossy는 읽지 않는 부품과 그 관계를 처리한 것으로 표시하고 이름과 글자를 모두 낸다.
func (r *reader) lossy(name string) []string {
	out := []string{name}
	if r.used[name] {
		return out
	}
	r.used[name] = true
	pt := r.p.parts[name]
	if pt == nil {
		return out
	}
	if pt.root != nil {
		out = append(out, contents(pt.root)...)
	}
	for _, rel := range r.p.rels[name] {
		if rel.external {
			r.linked[name+"\x00"+rel.id] = true
			out = append(out, rel.target)
		} else {
			out = append(out, r.lossy(rel.target)...)
		}
	}
	return out
}

// contents는 하위의 글자와 대체 글(name, descr, title, text) 속성을 낸다.
func contents(n *track.Node) []string {
	var out []string
	for _, key := range []string{"name", "descr", "title", "text"} {
		if v := n.Attrs[key]; v != "" {
			out = append(out, v)
		}
	}
	for _, k := range n.Kids {
		if track.IsText(k) {
			out = append(out, k.Text)
		} else if k.Name != "" {
			out = append(out, contents(k)...)
		}
	}
	return out
}

func has(n *track.Node, names ...string) bool {
	return slices.Contains(names, n.Name) || slices.ContainsFunc(n.Kids, func(k *track.Node) bool { return has(k, names...) })
}

// attached는 시트 관계로 붙은 메모, 그림, 도형, 피벗 등을 보고한다.
func (r *reader) attached(g *grid, source string) error {
	at := "sheet[" + g.name + "]"
	comments := len(r.related(source, "comments")) > 0
	for _, rel := range r.p.rels[source] {
		if rel.external {
			continue
		}
		var err error
		switch rel.kind {
		case "comments":
			err = r.comments(g, rel.target)
		case "drawing":
			err = r.drawing(g, rel.target)
		case "vmlDrawing":
			r.vml(at, rel.target, comments)
		case "threadedComment":
			r.report(at, "unsupported", "스레드 메모", nil, r.lossy(rel.target)...)
		case "pivotTable":
			r.report(at, "unsupported", "피벗 테이블", nil, r.lossy(rel.target)...)
		case "queryTable":
			r.report(at, "external_ref", "외부 데이터 쿼리", nil, r.lossy(rel.target)...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *reader) comments(g *grid, name string) error {
	pt, err := r.p.required(name)
	if err != nil {
		return err
	}
	r.used[name] = true
	at := "sheet[" + g.name + "]"
	var authors []string
	r.wrapper(at, name, top(pt))
	r.strays(at, top(pt))
	for _, n := range elements(top(pt)) {
		r.wrapper(at, name, n)
		switch n.Name {
		case "authors":
			for _, a := range elements(n) {
				authors = append(authors, text(a))
			}
		case "commentList":
			r.strays(at, n)
			for _, c := range elements(n) {
				loc := at
				if p, ok := address(c.Attrs["ref"]); ok {
					loc = g.loc(p)
				}
				var values []string
				if i, err := strconv.Atoi(c.Attrs["authorId"]); err == nil && i >= 0 && i < len(authors) && authors[i] != "" {
					values = append(values, authors[i])
				}
				r.report(loc, "unsupported", "메모", nil, append(values, contents(c)...)...)
			}
		default:
			r.report(at, "unknown_element", "메모 부품의 모르는 요소 <"+n.Name+">", nil, contents(n)...)
		}
	}
	return nil
}

// references는 하위 요소의 r: 속성이 가리키는 부품의 내용을 모은다.
func (r *reader) references(source string, n *track.Node) []string {
	var out []string
	for _, key := range n.AttrOrder {
		if !strings.HasPrefix(key, "r:") {
			continue
		}
		rel, err := r.p.relation(source, n.Attrs[key])
		if err != nil {
			continue
		}
		if rel.external {
			r.linked[source+"\x00"+rel.id] = true
			out = append(out, rel.target)
		} else {
			out = append(out, r.lossy(rel.target)...)
		}
	}
	for _, k := range elements(n) {
		out = append(out, r.references(source, k)...)
	}
	return out
}

func (r *reader) drawing(g *grid, name string) error {
	pt, err := r.p.required(name)
	if err != nil {
		return err
	}
	r.used[name] = true
	r.wrapper("sheet["+g.name+"]", name, top(pt))
	r.strays("sheet["+g.name+"]", top(pt))
	for _, anchor := range elements(top(pt)) {
		loc := "sheet[" + g.name + "]"
		for _, from := range elements(anchor) {
			if from.Name != "xdr:from" {
				continue
			}
			row, col := -1, -1
			for _, k := range elements(from) {
				v, err := strconv.Atoi(strings.TrimSpace(text(k)))
				if err != nil {
					continue
				}
				switch k.Name {
				case "xdr:row":
					row = v
				case "xdr:col":
					col = v
				}
			}
			if row >= 0 && row < maxRow && col >= 0 && col < maxColumn {
				loc = g.loc(point{row + 1, col + 1})
			}
		}
		reason := "unknown_element"
		switch {
		case has(anchor, "c:chart"):
			reason = "chart"
		case has(anchor, "m:oMath", "m:oMathPara"):
			reason = "equation"
		case has(anchor, "xdr:pic"):
			reason = "image"
		case has(anchor, "xdr:sp", "xdr:grpSp", "xdr:cxnSp"):
			reason = "diagram"
		case has(anchor, "xdr:graphicFrame"):
			reason = "diagram"
		}
		values := append(contents(anchor), r.references(name, anchor)...)
		r.report(loc, reason, "그리기 개체 <"+anchor.Name+">", nil, values...)
	}
	return nil
}

// vml은 메모 상자가 아닌 도형을 보고한다. 메모 글은 메모 부품에서 보고한다.
func (r *reader) vml(at, name string, comments bool) {
	pt := r.p.parts[name]
	if pt == nil {
		return
	}
	r.used[name] = true
	root, instructions, err := track.Parse(r.ctx, pt.data, map[string]int{}, track.Options{MaxDepth: maxDepth,
		Entity: xml.HTMLEntity, Name: func(n xml.Name) string { return n.Local }})
	if err != nil {
		r.report(at, "unsupported", "해석할 수 없는 VML 도형", nil, name)
		return
	}
	r.instructions(name, instructions)
	var walk func(n *track.Node)
	walk = func(n *track.Node) {
		switch n.Name {
		case "shapetype", "shapelayout":
			return
		case "shape", "rect", "oval", "line", "group", "textbox", "image", "roundrect", "polyline":
			note := false
			var outside []string
			var scan func(k *track.Node)
			scan = func(k *track.Node) {
				if k.Name == "ClientData" {
					note = note || k.Attrs["ObjectType"] == "Note"
					return
				}
				if track.IsText(k) {
					outside = append(outside, k.Text)
				}
				for _, child := range k.Kids {
					scan(child)
				}
			}
			scan(n)
			if !comments || !note || len(outside) > 0 {
				r.report(at, "embedded_object", "VML 도형", nil, append([]string{name}, outside...)...)
			}
			return
		}
		if track.IsText(n) {
			r.report(at, "unsupported", "VML의 글자", nil, n.Text)
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(root)
}

// ignorable은 읽을 내용이 없는 부품의 종류를 낸다.
func ignorable(name string) string {
	switch {
	case name == "[Content_Types].xml", strings.HasSuffix(name, ".rels"):
		return "package"
	case strings.HasPrefix(name, "xl/theme/"):
		return "theme"
	case name == "xl/calcChain.xml":
		return "calcChain"
	case name == "xl/metadata.xml":
		return "metadata"
	case name == "docProps/app.xml":
		return "app"
	case strings.HasPrefix(name, "docProps/thumbnail."):
		return "thumbnail"
	case strings.HasPrefix(name, "xl/printerSettings/"):
		return "printerSettings"
	case strings.HasPrefix(name, "xl/persons/"):
		return "persons"
	}
	return ""
}

// leftovers는 지금까지 처리하지 않은 부품과 외부 관계를 모두 보고한다.
func (r *reader) leftovers() {
	// 외부 링크 부품은 캐시 값까지 한 행으로 보고한다.
	for _, name := range r.p.names {
		if !r.used[name] && !strings.HasSuffix(name, ".rels") &&
			(strings.HasPrefix(name, "xl/externalLinks/") || name == "xl/connections.xml") {
			r.report("document", "external_ref", "외부 연결(열지 않음)", nil, r.lossy(name)...)
		}
	}
	for _, name := range r.p.names {
		if r.used[name] {
			continue
		}
		if kind := ignorable(name); kind != "" {
			r.ignore("part:" + kind)
			continue
		}
		reason := "unknown_element"
		switch {
		case strings.HasPrefix(name, "xl/media/"):
			reason = "image"
		case strings.HasPrefix(name, "xl/embeddings/"), strings.HasPrefix(name, "xl/activeX/"), strings.HasPrefix(name, "xl/ctrlProps/"):
			reason = "embedded_object"
		case strings.HasPrefix(name, "xl/charts/"):
			reason = "chart"
		}
		r.report("document", reason, "읽지 않는 부품", nil, r.lossy(name)...)
	}
	for _, source := range slices.Sorted(maps.Keys(r.p.rels)) {
		for _, rel := range r.p.rels[source] {
			if rel.external && !r.linked[source+"\x00"+rel.id] {
				r.report("document", "external_ref", "외부 링크(열지 않음)", nil, rel.target)
			}
		}
	}
}

func (r *reader) instructions(name string, list []track.Instruction) {
	for _, in := range list {
		r.report("document", "unsupported", "처리 지시문",
			[]track.Claim{{ID: name + "#" + in.ID, Kind: track.Processing}}, in.Value)
	}
}

// packaging은 모든 XML 부품의 처리 지시문과, 패키지 목록·관계 파일의 모르는 내용을 보고한다.
func (r *reader) packaging() {
	for _, name := range r.p.names {
		pt := r.p.parts[name]
		if pt.root == nil {
			continue
		}
		r.instructions(name, pt.instructions)
		var known map[string]bool
		if _, ok := relsSource(name); ok {
			known = words("Relationship")
		} else if name == "[Content_Types].xml" {
			known = words("Default Override")
		} else {
			continue
		}
		root := top(pt)
		r.wrapper("document", name, root)
		r.strays("document", root)
		for _, n := range elements(root) {
			if !known[n.Name] || len(n.Kids) > 0 && (len(elements(n)) > 0 || strings.TrimSpace(text(n)) != "") {
				r.report("document", "unknown_element", "패키지 부품의 모르는 내용 <"+n.Name+">", nil, append([]string{name}, contents(n)...)...)
			}
		}
	}
}
