package check

// 원본에서 기대 블록·원본 값·누락·제외 개수를 계산한다.

import (
	"context"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

type node = xmlverify.Node

type derived struct {
	title   string
	blocks  []model.Block
	cells   []model.Cell
	values  []model.SourceValue
	gaps    []wanted
	ignored map[string]int
	units   []xmlverify.Unit

	c              *container
	part           string // 지금 보는 내용 부품
	heads          map[int]string
	boxes          map[string]int
	seen           map[string]bool // 처리한 부품
	followed       map[string]bool // 위치에서 보고한 외부 관계
	open           []*fieldState
	order          map[string][]string // header/footer → sectPr가 가리킨 순서
	targets        map[string]string
	referencesByID map[string][]string
	noteIDs        map[string]bool // "footnote 3"
	styles         map[string]*node
}

type fieldState struct {
	code, at string
	judged   bool
}

// area는 문단과 표를 담는 곳이다. merged면 문단이 한 블록으로 합쳐진다.
type area struct {
	at           string
	merged       bool
	nP, nTbl     int
	lines        []string
	levels       []int
	visibleLines int
}

type line struct {
	at, style      string
	text           strings.Builder
	shown, covered bool
}

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}

func declaration(attr string) bool { return attr == "xmlns" || strings.HasPrefix(attr, "xmlns:") }

func children(n *node) (out []*node) {
	for _, k := range n.Kids {
		if k.Name != "" {
			out = append(out, k)
		}
	}
	return out
}

func first(n *node, name string) *node {
	if n != nil {
		for _, k := range n.Kids {
			if k.Name == name {
				return k
			}
		}
	}
	return nil
}

func setting(n *node, name string) string {
	if k := first(n, name); k != nil {
		return k.Attrs["w:val"]
	}
	return ""
}

func switched(n *node) bool { return !words("0 false off none")[n.Attrs["w:val"]] }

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

func allText(n *node) (out []string) {
	if n.Name == "" {
		return []string{n.Text}
	}
	for _, k := range n.Kids {
		out = append(out, allText(k)...)
	}
	return out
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

func (d *derived) miss(at, reason string, ids, values []string) {
	d.gaps = append(d.gaps, wanted{at, reason, ids, values})
}

func (d *derived) drop(at, reason string, n *node, extra ...string) {
	ids, values := whole(n)
	d.miss(at, reason, ids, append(values, extra...))
}

func (d *derived) strange(at string, n *node) { d.drop(at, "unknown_element", n) }

func (d *derived) loose(at string, k *node) {
	d.miss(at, "unknown_element", []string{k.ID}, []string{k.Text})
}

func (d *derived) badAttribute(at string, n *node, a string) {
	d.miss(at, "unknown_element", []string{n.ID + "/@" + a}, []string{n.Attrs[a]})
}

func (d *derived) store(source, value string) {
	d.values = append(d.values, model.SourceValue{Source: source, Value: value})
}

func (d *derived) keep(n *node, names ...string) {
	for _, a := range names {
		if v, ok := n.Attrs[a]; ok {
			d.store(n.ID+"/@"+a, v)
		}
	}
}

// 구조 요소에 허용하는 속성(ECMA-376). 여기에 없는 요소는 공통 속성만 허용한다.
var structural = map[string]string{
	"mc:Choice":  "Requires",
	"w:document": "w:conformance", "w:comment": "w:id w:author w:date w:initials",
	"w:footnote": "w:id w:type", "w:endnote": "w:id w:type",
	"w:ins": "w:id w:author w:date w16du:dateUtc", "w:del": "w:id w:author w:date w16du:dateUtc",
	"w:moveTo": "w:id w:author w:date w16du:dateUtc", "w:moveFrom": "w:id w:author w:date w16du:dateUtc",
	"w:customXmlInsRangeStart": "w:id w:author w:date w16du:dateUtc",
	"w:customXmlDelRangeStart": "w:id w:author w:date w16du:dateUtc",
	"w:hyperlink":              "r:id w:anchor w:tooltip w:history w:tgtFrame w:docLocation",
	"w:fldSimple":              "w:instr w:dirty w:fldLock", "w:fldChar": "w:fldCharType w:dirty w:fldLock",
	"w:br": "w:type w:clear", "w:ptab": "w:relativeTo w:alignment w:leader",
	"w:smartTag": "w:uri w:element", "w:customXml": "w:uri w:element", "w:dir": "w:val", "w:bdo": "w:val",
	"w:footnoteReference": "w:id w:customMarkFollows", "w:endnoteReference": "w:id w:customMarkFollows",
	"w:commentReference":  "w:id w:displacedByCustomXml",
	"w:commentRangeStart": "w:id w:displacedByCustomXml", "w:commentRangeEnd": "w:id w:displacedByCustomXml",
	"w:bookmarkStart":      "w:id w:name w:colFirst w:colLast w:displacedByCustomXml",
	"w:bookmarkEnd":        "w:id w:displacedByCustomXml",
	"w:moveFromRangeStart": "w:id w:name w:author w:date w:displacedByCustomXml",
	"w:moveToRangeStart":   "w:id w:name w:author w:date w:displacedByCustomXml",
	"w:moveFromRangeEnd":   "w:id w:displacedByCustomXml", "w:moveToRangeEnd": "w:id w:displacedByCustomXml",
	"w:customXmlInsRangeEnd": "w:id w:displacedByCustomXml", "w:customXmlDelRangeEnd": "w:id w:displacedByCustomXml",
	"w:proofErr":  "w:type",
	"w:permStart": "w:id w:edGrp w:ed w:colFirst w:colLast w:displacedByCustomXml",
	"w:permEnd":   "w:id w:displacedByCustomXml",
}

var (
	anywhere = words(`w:rsidR w:rsidRPr w:rsidDel w:rsidP w:rsidRDefault w:rsidTr w:rsidSect w14:paraId w14:textId xml:space`)
	marks    = words(`w:proofErr w:bookmarkStart w:bookmarkEnd w:commentRangeStart w:commentRangeEnd w:commentReference
		w:permStart w:permEnd w:moveFromRangeStart w:moveFromRangeEnd w:moveToRangeStart w:moveToRangeEnd
		w:customXmlInsRangeStart w:customXmlInsRangeEnd w:customXmlDelRangeStart w:customXmlDelRangeEnd
		w:lastRenderedPageBreak w:footnoteRef w:endnoteRef w:annotationRef w:separator w:continuationSeparator w:softHyphen`)
	// 서식·설정 요소. w14 이후 확장은 접두어로 허용한다.
	formatting = words(`w:pPr w:rPr w:tblPr w:trPr w:tcPr w:sectPr w:tblPrEx w:tblGrid w:sdtPr w:sdtEndPr w:customXmlPr
		w:smartTagPr w:pStyle w:rStyle w:keepNext w:keepLines w:pageBreakBefore w:framePr w:widowControl w:numPr w:ilvl
		w:numId w:suppressLineNumbers w:pBdr w:top w:left w:bottom w:right w:start w:end w:between w:bar w:shd w:tabs w:tab
		w:suppressAutoHyphens w:kinsoku w:wordWrap w:overflowPunct w:topLinePunct w:autoSpaceDE w:autoSpaceDN w:bidi
		w:adjustRightInd w:snapToGrid w:spacing w:ind w:contextualSpacing w:mirrorIndents w:suppressOverlap w:jc
		w:textDirection w:textAlignment w:textboxTightWrap w:outlineLvl w:divId w:cnfStyle w:pPrChange w:rPrChange
		w:rFonts w:b w:bCs w:i w:iCs w:caps w:smallCaps w:strike w:dstrike w:outline w:shadow w:emboss w:imprint
		w:noProof w:vanish w:webHidden w:color w:w w:kern w:position w:sz w:szCs w:highlight w:u w:effect w:bdr
		w:fitText w:vertAlign w:rtl w:cs w:em w:lang w:eastAsianLayout w:specVanish w:oMath w:ins w:del w:moveFrom
		w:moveTo w:tblStyle w:tblpPr w:tblOverlap w:bidiVisual w:tblStyleRowBandSize w:tblStyleColBandSize w:tblW
		w:tblCellSpacing w:tblInd w:tblBorders w:insideH w:insideV w:tblLayout w:tblCellMar w:tblLook w:tblCaption
		w:tblDescription w:tblPrChange w:tblPrExChange w:tblGridChange w:gridCol w:gridBefore w:gridAfter w:wBefore
		w:wAfter w:cantSplit w:trHeight w:tblHeader w:hidden w:trPrChange w:tcW w:gridSpan w:hMerge w:vMerge
		w:tcBorders w:tl2br w:tr2bl w:noWrap w:tcMar w:tcFitText w:vAlign w:hideMark w:headers w:cellIns w:cellDel
		w:cellMerge w:tcPrChange w:headerReference w:footerReference w:footnotePr w:endnotePr w:type w:pgSz w:pgMar
		w:paperSrc w:pgBorders w:lnNumType w:pgNumType w:cols w:col w:formProt w:noEndnote w:titlePg w:docGrid
		w:printerSettings w:sectPrChange w:pos w:numFmt w:numStart w:numRestart w:alias w:tag w:id w:lock
		w:placeholder w:docPart w:temporary w:showingPlcHdr w:dataBinding w:label w:tabIndex w:docPartObj
		w:docPartList w:docPartGallery w:docPartCategory w:docPartUnique w:richText w:text w:picture w:comboBox
		w:dropDownList w:listItem w:date w:dateFormat w:lid w:storeMappedDataAs w:calendar w:group w:bibliography
		w:citation w:equation w:appearance w:attr w:uri w:rtlGutter`)
	formattingSpaces = words(`w w14 w15 w16 w16se w16cid w16cex w16sdtdh w16du r mc xml wp14`)
)

func (d *derived) attributes(at string, n *node) {
	allowed := words(structural[n.Name])
	for _, a := range n.AttrOrder {
		if !declaration(a) && !anywhere[a] && !allowed[a] && !strings.HasPrefix(a, "mc:") {
			d.badAttribute(at, n, a)
		}
	}
}

// format은 서식 하위 트리를 확인한다.
func (d *derived) format(at string, n *node) {
	d.ignored[n.Name]++
	for _, a := range n.AttrOrder {
		space, _, qualified := strings.Cut(a, ":")
		if !declaration(a) && !(qualified && formattingSpaces[space]) {
			d.badAttribute(at, n, a)
		}
	}
	if words("w:tblCaption w:tblDescription w:alias w:tag")[n.Name] {
		d.keep(n, "w:val")
	}
	if kind := strings.TrimSuffix(strings.TrimPrefix(n.Name, "w:"), "Reference"); n.Name == "w:headerReference" || n.Name == "w:footerReference" {
		l, ok := d.link(n.Attrs["r:id"])
		if !ok {
			d.miss("document", "attachment_missing", nil, []string{n.Attrs["r:id"]})
		} else if !slices.Contains(d.order[kind], l.target) {
			d.order[kind] = append(d.order[kind], l.target)
		}
	}
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
			d.loose(at, k)
		case formatting[k.Name] || strings.HasPrefix(k.Name, "w14:") || strings.HasPrefix(k.Name, "w15:") || strings.HasPrefix(k.Name, "w16"):
			d.format(at, k)
		default:
			d.strange(at, k)
		}
	}
}

func (d *derived) link(id string) (link, bool) {
	for _, l := range d.c.links[d.part] {
		if l.id == id {
			return l, true
		}
	}
	return link{}, false
}

// absorb는 부품과 그 아래 부품의 글자를 모으고 처리한 것으로 적는다.
func (d *derived) absorb(name string) (out []string) {
	if d.c.raw[name] == nil || d.seen[name] || d.isContent(name) {
		return nil
	}
	d.seen[name] = true
	if root := d.c.xml[name]; root != nil {
		out = allText(root.Kids[0])
	}
	for _, l := range d.c.links[name] {
		if !l.outside {
			out = append(out, d.absorb(l.target)...)
		}
	}
	return out
}

func (d *derived) isContent(name string) bool {
	for source, list := range d.c.links {
		for _, l := range list {
			if l.outside || l.target != name {
				continue
			}
			if source == "" && l.kind == "officeDocument" || words("header footer footnotes endnotes comments")[l.kind] {
				return true
			}
		}
	}
	return false
}

// references는 누락 요소가 가리키는 관계를 따라간다.
func (d *derived) references(at string, n *node) (texts []string) {
	if n.Name == "w:txbxContent" {
		return nil
	}
	for _, a := range n.AttrOrder {
		if !strings.HasPrefix(a, "r:") {
			continue
		}
		l, ok := d.link(n.Attrs[a])
		switch {
		case !ok:
			d.miss(at, "attachment_missing", nil, []string{n.Attrs[a]})
		case l.outside:
			d.followed[d.part+"\x00"+l.id] = true
			d.miss(at, "external_ref", nil, []string{l.target})
		case d.c.raw[l.target] == nil:
			d.miss(at, "attachment_missing", nil, []string{l.target})
		default:
			texts = append(texts, d.absorb(l.target)...)
		}
	}
	for _, k := range children(n) {
		texts = append(texts, d.references(at, k)...)
	}
	return texts
}

// visit는 감싸는 요소와 표식을 처리하고 나머지를 accept에 묻는다.
func (d *derived) visit(at string, k *node, accept func(*node) bool) {
	each := func(n *node) {
		for _, c := range n.Kids {
			d.visit(at, c, accept)
		}
	}
	switch k.Name {
	case "":
		d.loose(at, k)
	case "w:sdt":
		d.attributes(at, k)
		for _, c := range k.Kids {
			d.visit(at, c, func(c *node) bool {
				switch c.Name {
				case "w:sdtPr", "w:sdtEndPr":
					d.format(at, c)
				case "w:sdtContent":
					d.attributes(at, c)
					each(c)
				default:
					return false
				}
				return true
			})
		}
	case "w:ins", "w:moveTo":
		d.attributes(at, k)
		d.keep(k, "w:author", "w:date")
		each(k)
	case "w:del", "w:moveFrom":
		d.drop(at, "deleted_text", k)
	case "w:customXml", "w:smartTag", "w:dir", "w:bdo":
		d.attributes(at, k)
		for _, c := range k.Kids {
			if c.Name == "w:customXmlPr" || c.Name == "w:smartTagPr" {
				d.format(at, c)
			} else {
				d.visit(at, c, accept)
			}
		}
	case "mc:AlternateContent":
		d.alternate(at, k, accept)
	case "m:oMath", "m:oMathPara":
		d.drop(at, "equation", k)
	case "w:altChunk":
		d.drop(at, "unsupported", k, d.references(at, k)...)
	case "w:subDoc":
		d.drop(at, "external_ref", k, d.references(at, k)...)
	case "w:contentPart":
		d.drop(at, "unsupported", k, d.references(at, k)...)
	default:
		if marks[k.Name] {
			if strings.HasPrefix(k.Name, "w:comment") {
				d.addParent("comment", k, at)
			}
			d.ignored[k.Name]++
			d.attributes(at, k)
			if k.Name == "w:bookmarkStart" {
				d.keep(k, "w:name")
			}
			d.nothing(at, k)
		} else if !accept(k) {
			d.strange(at, k)
		}
	}
}

func (d *derived) each(at string, n *node, accept func(*node) bool) {
	for _, k := range n.Kids {
		d.visit(at, k, accept)
	}
}

// nothing은 자식이 없어야 하는 요소다.
func (d *derived) nothing(at string, n *node) {
	d.each(at, n, func(*node) bool { return false })
}

func compact(n *node) string {
	var b strings.Builder
	var walk func(*node)
	walk = func(n *node) {
		if words("w:t m:t a:t w:delText w:instrText")[n.Name] {
			b.WriteString(direct(n))
		}
		b.WriteString(n.Attrs["string"])
		for _, k := range children(n) {
			walk(k)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), "")
}

var (
	// 대체 갈래에서 본문으로 아는 요소.
	flowing = words(`w:p w:r w:t w:tbl w:tr w:tc w:br w:tab w:ptab w:cr w:noBreakHyphen w:fldChar w:fldSimple w:instrText
		w:hyperlink w:sdt w:sdtContent w:ins w:moveTo w:smartTag w:customXml w:dir w:bdo w:footnoteReference
		w:endnoteReference w:ruby w:rt w:rubyBase w:txbxContent mc:AlternateContent mc:Choice mc:Fallback`)
	// 있다는 것만으로 짝이 필요한 요소.
	weighty = map[string]string{
		"w:drawing": "shape", "w:pict": "shape", "w:object": "shape ole", "o:OLEObject": "ole", "w:control": "ole",
		"a:blip": "picture", "v:imagedata": "picture", "pic:pic": "picture", "c:chart": "chart", "dgm:relIds": "smartart",
		"m:oMath": "math", "m:oMathPara": "math", "w:sym": "symbol", "w:rubyPr": "ruby", "w:del": "removed",
		"w:moveFrom": "removed", "w:delText": "removed", "w:delInstrText": "removed",
	}
	vector = words(`v o w10 wp wp14 a a14 wps wpg wpc pic c dgm w14`)
)

type zone int

const (
	inFlow zone = iota
	inShape
	inFormat
)

// inventory는 갈래 안의 그림·관계·모르는 요소·맨 글자를 센다.
func inventory(n *node, z zone, out map[string]bool) {
	for _, a := range n.AttrOrder {
		if strings.HasPrefix(a, "r:") {
			out["rel:"+n.Attrs[a]] = true
		}
	}
	if kind := weighty[n.Name]; kind != "" && z != inFormat {
		out[kind] = true
		switch {
		case kind == "math":
			return
		case strings.HasPrefix(kind, "shape"):
			z = inShape
		}
	} else {
		space, _, _ := strings.Cut(n.Name, ":")
		extension := space == "w14" || space == "w15" || strings.HasPrefix(space, "w16")
		switch {
		case n.Name == "w:txbxContent":
			z = inFlow
		case z == inFormat:
			if !formatting[n.Name] && !extension {
				out["new:"+n.Name] = true
			}
		case formatting[n.Name]:
			z = inFormat
		case z == inShape && vector[space]:
		case !flowing[n.Name] && !marks[n.Name]:
			out["new:"+n.Name] = true
		}
	}
	for _, k := range n.Kids {
		if k.Name != "" {
			inventory(k, z, out)
		} else if !words("w:t m:t a:t w:delText w:instrText")[n.Name] && !positions[n.Name] {
			if strings.TrimSpace(k.Text) != "" {
				out["chars:"+k.Text] = true
			}
		}
	}
}

// onlyIn은 other에만 있는 것이다. 갈래 요소 자체는 넣지 않는다.
func onlyIn(other, used *node) (extra []string) {
	gather := func(branch *node) map[string]bool {
		out := map[string]bool{}
		for _, k := range branch.Kids {
			if k.Name != "" {
				inventory(k, inFlow, out)
			} else if strings.TrimSpace(k.Text) != "" {
				out["chars:"+k.Text] = true
			}
		}
		return out
	}
	have := gather(used)
	for item := range gather(other) {
		if !have[item] {
			extra = append(extra, item)
		}
	}
	return extra
}

func (d *derived) alternate(at string, n *node, accept func(*node) bool) {
	d.attributes(at, n)
	used := first(n, "mc:Choice")
	if used == nil {
		used = first(n, "mc:Fallback")
	}
	for _, k := range n.Kids {
		switch {
		case k == used:
			d.attributes(at, k)
			d.each(at, k, accept)
		case k.Name == "":
			d.loose(at, k)
		case k.Name != "mc:Choice" && k.Name != "mc:Fallback":
			d.strange(at, k)
		case used != nil && compact(k) == compact(used) && len(onlyIn(k, used)) == 0:
			d.attributes(at, k)
			d.ignored[k.Name]++
		default:
			d.drop(at, "unsupported", k, d.references(at, k)...)
		}
	}
}

func (d *derived) body(a *area, n *node) {
	d.each(a.at, n, func(k *node) bool {
		switch k.Name {
		case "w:p":
			a.nP++
			d.paragraph(a, k)
		case "w:tbl":
			a.nTbl++
			d.table(a.at+"/tbl["+strconv.Itoa(a.nTbl)+"]", k)
		case "w:sectPr", "w:tcPr":
			d.format(a.at, k)
		default:
			return false
		}
		return true
	})
}

var named = regexp.MustCompile(`(?i)^(?:heading|제목) ?([1-9])$`)

// lineage는 스타일과 바탕 스타일을 가까운 순서로 낸다. 없는 스타일은 nil이다.
func (d *derived) lineage(id string) (ids []string, defs []*node) {
	for id != "" && !slices.Contains(ids, id) {
		ids = append(ids, id)
		def := d.styles[id]
		defs = append(defs, def)
		id = ""
		if def != nil {
			id = setting(def, "w:basedOn")
		}
	}
	return ids, defs
}

// classify는 문단의 종류, 제목 단계, 목록 깊이를 낸다.
func (d *derived) classify(p *node) (string, int, int) {
	ids, defs := d.lineage(setting(p, "w:pStyle"))
	outline := setting(p, "w:outlineLvl")
	number := first(p, "w:numPr")
	list, depth := setting(number, "w:numId"), setting(number, "w:ilvl")
	for _, def := range defs {
		props := first(def, "w:pPr")
		if outline == "" {
			outline = setting(props, "w:outlineLvl")
		}
		inherited := first(props, "w:numPr")
		if list == "" {
			list = setting(inherited, "w:numId")
		}
		if depth == "" {
			depth = setting(inherited, "w:ilvl")
		}
	}
	level := 0
	if outline != "" {
		if v, err := strconv.Atoi(outline); err == nil && v >= 0 && v <= 8 {
			level = v + 1
		}
	} else {
		for i, def := range defs {
			name := ids[i]
			if def != nil {
				name = setting(def, "w:name")
			}
			if m := named.FindStringSubmatch(strings.TrimSpace(name)); m != nil {
				level = int(m[1][0] - '0')
				break
			}
		}
	}
	if level > 0 {
		return "heading" + strconv.Itoa(level), level, 0
	}
	if list != "" && list != "0" {
		v, err := strconv.Atoi(depth)
		if err != nil || v < 0 || v > 8 {
			v = 0
		}
		return "list_item", 0, v + 1
	}
	return "paragraph", 0, 0
}

func (d *derived) vanished(rPr *node, paragraphStyle string) bool {
	if v := first(rPr, "w:vanish"); v != nil {
		return switched(v)
	}
	for _, id := range []string{setting(rPr, "w:rStyle"), paragraphStyle} {
		_, defs := d.lineage(id)
		for _, def := range defs {
			if v := first(first(def, "w:rPr"), "w:vanish"); v != nil {
				return switched(v)
			}
		}
	}
	return false
}

func (d *derived) under(limit int) (out []string) {
	for level := 1; level <= 9; level++ {
		if h := d.heads[level]; h != "" && (limit == 0 || level < limit) {
			out = append(out, h)
		}
	}
	return out
}

// reserve는 블록 자리를 잡는다. 안쪽 글상자·표의 블록은 그 뒤에 온다.
func (d *derived) reserve(b model.Block) int {
	d.blocks = append(d.blocks, b)
	return len(d.blocks) - 1
}

func (d *derived) paragraph(a *area, n *node) {
	l := &line{at: a.at + "/p[" + strconv.Itoa(a.nP) + "]"}
	if a.merged {
		l.at = a.at
	}
	d.attributes(l.at, n)
	props := first(n, "w:pPr")
	l.style = setting(props, "w:pStyle")
	kind, level, depth := d.classify(props)
	slot := -1
	if !a.merged {
		slot = d.reserve(model.Block{Loc: l.at, Kind: kind, ListDepth: depth, Headings: d.under(level)})
	}
	d.each(l.at, n, func(k *node) bool { return d.span(l, k) })
	s := l.text.String()
	blank := strings.TrimSpace(s) == ""
	if blank {
		d.ignored["p"]++
	}
	hidden := l.covered && !l.shown
	switch {
	case a.merged:
		if !blank {
			a.lines = append(a.lines, s)
			a.levels = append(a.levels, depth)
			if !hidden {
				a.visibleLines++
			}
		}
	case blank:
		d.blocks = slices.Delete(d.blocks, slot, slot+1)
	default:
		d.blocks[slot].Text, d.blocks[slot].Hidden = s, hidden
		if level > 0 {
			d.heads[level] = s
			for deeper := level + 1; deeper <= 9; deeper++ {
				delete(d.heads, deeper)
			}
		}
	}
}

func (d *derived) span(l *line, k *node) bool {
	inner := func(c *node) bool { return d.span(l, c) }
	switch k.Name {
	case "w:pPr":
		d.format(l.at, k)
	case "w:r":
		d.run(l, k)
	case "w:hyperlink":
		d.attributes(l.at, k)
		d.keep(k, "w:anchor", "w:tooltip", "w:docLocation")
		if id, ok := k.Attrs["r:id"]; ok {
			source := []string{k.ID + "/@r:id"}
			switch to, found := d.link(id); {
			case !found:
				d.miss(l.at, "attachment_missing", source, []string{id})
			case to.outside:
				d.followed[d.part+"\x00"+to.id] = true
				d.miss(l.at, "external_ref", source, []string{id, to.target})
			}
		}
		d.each(l.at, k, inner)
	case "w:fldSimple":
		d.attributes(l.at, k)
		d.keep(k, "w:instr")
		if outward(k.Attrs["w:instr"]) {
			d.miss(l.at, "external_ref", nil, []string{k.Attrs["w:instr"]})
		}
		d.each(l.at, k, inner)
	default:
		return false
	}
	return true
}

var (
	fetching = regexp.MustCompile(`(?i)^\s*(INCLUDEPICTURE|INCLUDETEXT|LINK|DDE|DDEAUTO)(\s|$)`)
	jumping  = regexp.MustCompile(`(?i)^\s*HYPERLINK\s+(\S+)`)
)

// outward는 필드 명령이 문서 밖을 가리키는지 본다.
func outward(code string) bool {
	if fetching.MatchString(code) {
		return true
	}
	m := jumping.FindStringSubmatch(code)
	return m != nil && !strings.HasPrefix(m[1], `\l`)
}

func (d *derived) judge(f *fieldState) {
	if !f.judged && outward(f.code) {
		d.miss(f.at, "external_ref", nil, []string{f.code})
	}
	f.judged = true
}

func (d *derived) fieldMark(at, mark string) {
	if mark == "begin" {
		d.open = append(d.open, &fieldState{at: at})
		return
	}
	if len(d.open) == 0 || mark != "separate" && mark != "end" {
		return
	}
	d.judge(d.open[len(d.open)-1])
	if mark == "end" {
		d.open = d.open[:len(d.open)-1]
	}
}

var glyphs = map[string]string{"w:tab": "\t", "w:ptab": "\t", "w:cr": "\n", "w:noBreakHyphen": "\u2011"}

func (d *derived) run(l *line, n *node) {
	d.attributes(l.at, n)
	hidden := d.vanished(first(n, "w:rPr"), l.style)
	write := func(s string) {
		l.text.WriteString(s)
		if strings.TrimSpace(s) == "" {
			return
		}
		if hidden {
			l.covered = true
		} else {
			l.shown = true
		}
	}
	leaf := func(k *node) {
		d.attributes(l.at, k)
		d.nothing(l.at, k)
	}
	// 글자만 담는 요소 안의 요소는 모르는 것이다.
	onlyText := func(k *node) string {
		d.attributes(l.at, k)
		for _, c := range children(k) {
			d.strange(l.at, c)
		}
		return direct(k)
	}
	d.each(l.at, n, func(k *node) bool {
		switch k.Name {
		case "w:rPr":
			d.format(l.at, k)
		case "w:t":
			s := onlyText(k)
			write(s)
			if hidden && strings.TrimSpace(s) != "" {
				d.store(k.ID, s)
			}
		case "w:tab", "w:ptab", "w:cr", "w:noBreakHyphen":
			leaf(k)
			write(glyphs[k.Name])
		case "w:br":
			leaf(k)
			if t := k.Attrs["w:type"]; t == "" || t == "textWrapping" {
				write("\n")
			} else {
				d.ignored["w:br"]++
			}
		case "w:fldChar":
			d.attributes(l.at, k)
			d.fieldMark(l.at, k.Attrs["w:fldCharType"])
			d.nothing(l.at, k)
		case "w:instrText":
			s := onlyText(k)
			d.store(k.ID, s)
			if len(d.open) > 0 {
				d.open[len(d.open)-1].code += s
			}
		case "w:delText", "w:delInstrText":
			d.drop(l.at, "deleted_text", k)
		case "w:footnoteReference", "w:endnoteReference":
			leaf(k)
			d.ignored[k.Name]++
			kind := "footnote"
			if k.Name == "w:endnoteReference" {
				kind = "endnote"
			}
			d.addParent(kind, k, l.at)
			if !d.noteIDs[kind+" "+k.Attrs["w:id"]] {
				d.miss(l.at, "attachment_missing", nil, []string{k.Attrs["w:id"]})
			}
		case "w:drawing", "w:pict", "w:object":
			d.figure(l.at, k)
		case "w:sym":
			d.drop(l.at, "unsupported", k)
		case "w:ruby":
			d.attributes(l.at, k)
			d.each(l.at, k, func(c *node) bool {
				switch c.Name {
				case "w:rubyPr", "w:rt":
					d.drop(l.at, "unsupported", c)
				case "w:rubyBase":
					d.attributes(l.at, c)
					d.each(l.at, c, func(r *node) bool { return d.span(l, r) })
				default:
					return false
				}
				return true
			})
		default:
			return false
		}
		return true
	})
}

var positions = words(`wp:posOffset wp:align wp14:pctWidth wp14:pctHeight wp14:pctPosHOffset wp14:pctPosVOffset`)

// figure는 그림·개체·도형을 누락으로 적고 안의 글상자를 읽는다.
func (d *derived) figure(at string, n *node) {
	found := map[string]bool{}
	var boxes []*node
	var ids, values []string
	var names []*node
	var scan func(*node)
	scan = func(e *node) {
		if e.Name == "w:txbxContent" {
			boxes = append(boxes, e)
			return
		}
		found[e.Name] = true
		if e.Name == "wp:docPr" {
			names = append(names, e)
		}
		ids = append(ids, e.ID)
		for _, a := range e.AttrOrder {
			if !declaration(a) {
				ids = append(ids, e.ID+"/@"+a)
				values = append(values, e.Attrs[a])
			}
		}
		if _, ok := e.Attrs["string"]; ok && e.Name == "v:textpath" {
			found["words"] = true
		}
		for _, k := range e.Kids {
			if k.Name != "" {
				scan(k)
				continue
			}
			ids, values = append(ids, k.ID), append(values, k.Text)
			if !positions[e.Name] {
				found["words"] = true
			}
		}
	}
	scan(n)
	for _, p := range names {
		d.keep(p, "name", "title", "descr")
	}
	any := func(list string) bool {
		for name := range words(list) {
			if found[name] {
				return true
			}
		}
		return false
	}
	reason := ""
	switch {
	case n.Name == "w:object" || any("o:OLEObject w:control"):
		reason = "embedded_object"
	case any("c:chart"):
		reason = "chart"
	case any("dgm:relIds"):
		reason = "diagram"
	case any("a:blip v:imagedata pic:pic"):
		reason = "image"
	case any("words wpg:wgp wpc:wpc v:group") || len(boxes) == 0:
		reason = "diagram"
	}
	if reason == "" {
		d.ignored[n.Name]++
	} else {
		values = append(values, d.references(at, n)...)
		d.miss(at, reason, ids, values)
	}
	for _, box := range boxes {
		d.boxes[at]++
		inside := at + "/txbx[" + strconv.Itoa(d.boxes[at]) + "]"
		d.attributes(inside, box)
		saved := maps.Clone(d.heads)
		d.body(&area{at: inside}, box)
		d.heads = saved
	}
}

// meaningful은 병합에 가려진 칸에 버릴 수 없는 내용이 있는지 본다.
func meaningful(n *node) bool {
	if n.Name == "" || words("w:drawing w:pict w:object m:oMath m:oMathPara w:sym")[n.Name] {
		return true
	}
	return slices.ContainsFunc(n.Kids, meaningful)
}

func count(n *node, name string, fallback int) int {
	v, err := strconv.Atoi(setting(n, name))
	if err != nil || v < 0 || v > 16384 {
		return fallback
	}
	return v
}

// merge는 가로·세로 병합 지정을 낸다. 값이 없으면 continue다.
func merge(props *node, name string) string {
	m := first(props, name)
	if m == nil {
		return ""
	}
	if v := m.Attrs["w:val"]; v != "" {
		return v
	}
	return "continue"
}

func (d *derived) table(at string, n *node) {
	d.attributes(at, n)
	r := 0
	tops := map[int]int{} // 열 → 세로 병합 시작 블록
	d.each(at, n, func(k *node) bool {
		switch k.Name {
		case "w:tblPr", "w:tblGrid":
			d.format(at, k)
		case "w:tr":
			r++
			d.row(at+"/r["+strconv.Itoa(r)+"]", k, tops)
		default:
			return false
		}
		return true
	})
}

func (d *derived) row(at string, n *node, tops map[int]int) {
	d.attributes(at, n)
	props := first(n, "w:trPr")
	col := 1 + count(props, "w:gridBefore", 0)
	concealed := false
	if h := first(props, "w:hidden"); h != nil {
		concealed = switched(h)
	}
	header := ""
	if flag := first(props, "w:tblHeader"); flag != nil && switched(flag) {
		header = "col"
	}
	left := -1
	d.each(at, n, func(k *node) bool {
		if k.Name == "w:trPr" || k.Name == "w:tblPrEx" {
			d.format(at, k)
			return true
		}
		if k.Name != "w:tc" {
			return false
		}
		cellProps := first(k, "w:tcPr")
		width := max(count(cellProps, "w:gridSpan", 1), 1)
		down, across := merge(cellProps, "w:vMerge"), merge(cellProps, "w:hMerge")
		here := at + "/c[" + strconv.Itoa(col) + "]"
		top, below := tops[col]
		below = below && down == "continue"
		if below || across == "continue" {
			if below && top >= 0 {
				d.blocks[top].RowSpan = max(d.blocks[top].RowSpan, 1) + 1
			} else if below && top <= -2 {
				d.cells[-top-2].RowSpan++
			} else if !below && left <= -2 {
				d.cells[-left-2].ColSpan += width
			} else if !below && left >= 0 {
				d.blocks[left].ColSpan = max(d.blocks[left].ColSpan, 1) + width
			}
			if meaningful(&node{Name: "w:tc", Kids: k.Kids}) {
				d.drop(here, "unsupported", k)
			} else {
				d.cell(here, k)
			}
		} else {
			i := d.cell(here, k)
			if i >= 0 {
				d.blocks[i].Header = header
				d.blocks[i].Hidden = d.blocks[i].Hidden || concealed
				if width > 1 {
					d.blocks[i].ColSpan = width
				}
			}
			if i < 0 {
				meta := model.Cell{Loc: here, RowSpan: 1, ColSpan: width}
				meta.Header = header
				d.cells = append(d.cells, meta)
				i = -1 - len(d.cells)
			}
			delete(tops, col)
			if down != "" {
				tops[col] = i
			}
			left = i
		}
		col += width
		return true
	})
}

func (d *derived) cell(at string, n *node) int {
	d.attributes(at, n)
	return d.merged(model.Block{Loc: at, Kind: "table_cell", Headings: d.under(0)}, n)
}

// merged는 문단을 합쳐 블록 하나를 만든다. 글이 없으면 -1이다.
func (d *derived) merged(b model.Block, n *node) int {
	a := &area{at: b.Loc, merged: true}
	slot := d.reserve(b)
	saved := maps.Clone(d.heads)
	d.body(a, n)
	d.heads = saved
	if len(a.lines) == 0 {
		d.blocks = slices.Delete(d.blocks, slot, slot+1)
		return -1
	}
	d.blocks[slot].Text = strings.Join(a.lines, "\n")
	d.blocks[slot].Hidden = a.visibleLines == 0
	if slices.Max(a.levels) > 0 {
		d.blocks[slot].ParagraphDepths = a.levels
	}
	return slot
}

// enter는 내용 부품을 원본 단위에 넣고 ID 앞에 부품 이름을 붙인다.
func (d *derived) enter(name, want string) (*node, error) {
	root := d.c.xml[name]
	if root == nil || d.seen[name] || root.Kids[0].Name != want {
		return nil, errCorrupt
	}
	d.seen[name] = true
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
	d.part, d.heads, d.open = name, map[int]string{}, nil
	return root.Kids[0], nil
}

func (d *derived) leave() {
	for _, f := range d.open {
		d.judge(f)
	}
	d.open = nil
}

func derive(ctx context.Context, file string, limits Limits) (*derived, error) {
	c, err := open(ctx, file, limits)
	if err != nil {
		return nil, err
	}
	d := &derived{c: c, blocks: []model.Block{}, ignored: map[string]int{}, boxes: map[string]int{},
		seen: map[string]bool{}, followed: map[string]bool{}, order: map[string][]string{}, noteIDs: map[string]bool{},
		targets: map[string]string{}, referencesByID: map[string][]string{},
		styles: map[string]*node{}}
	for _, name := range c.order {
		if root := c.xml[name]; root != nil && root.Comments > 0 {
			d.ignored["#comment"] += root.Comments
		}
	}
	if err := d.document(); err != nil {
		return nil, err
	}
	d.leftovers()
	d.instructions()
	if len(d.blocks) == 0 && len(d.gaps) == 0 {
		d.miss("document", "empty", nil, nil)
	}
	return d, ctx.Err()
}

func (d *derived) document() error {
	main := ""
	for _, l := range d.c.links[""] {
		if l.kind == "officeDocument" && !l.outside {
			main = l.target
		}
	}
	byKind := map[string][]string{}
	for _, l := range d.c.links[main] {
		if !l.outside && !slices.Contains(byKind[l.kind], l.target) {
			byKind[l.kind] = append(byKind[l.kind], l.target)
		}
	}
	for _, kind := range []string{"footnote", "endnote"} {
		for _, name := range byKind[kind+"s"] {
			if root := d.c.xml[name]; root != nil {
				for _, n := range children(root.Kids[0]) {
					d.noteIDs[kind+" "+n.Attrs["w:id"]] = true
				}
			}
		}
	}
	if list := byKind["styles"]; len(list) > 0 && d.c.xml[list[0]] != nil {
		for _, n := range children(d.c.xml[list[0]].Kids[0]) {
			if n.Name == "w:style" {
				d.styles[n.Attrs["w:styleId"]] = n
			}
		}
	}
	d.properties()

	root, err := d.enter(main, "w:document")
	if err != nil {
		return err
	}
	d.attributes("body", root)
	seenBody := false
	d.each("body", root, func(k *node) bool {
		if k.Name == "w:body" && !seenBody {
			seenBody = true
			d.attributes("body", k)
			d.body(&area{at: "body"}, k)
			return true
		}
		if k.Name == "w:background" && len(k.Kids) == 0 {
			d.format("body", k)
			return true
		}
		return false
	})
	d.leave()

	for _, p := range []struct{ kind, root string }{{"header", "w:hdr"}, {"footer", "w:ftr"}} {
		list := slices.Clone(d.order[p.kind])
		others := slices.Clone(byKind[p.kind])
		slices.Sort(others)
		for _, name := range others {
			if !slices.Contains(list, name) {
				list = append(list, name)
			}
		}
		for i, name := range list {
			root, err := d.enter(name, p.root)
			if err != nil {
				return err
			}
			at := p.kind + "[" + strconv.Itoa(i+1) + "]"
			d.attributes(at, root)
			d.body(&area{at: at}, root)
			d.leave()
		}
	}
	for _, kind := range []string{"footnote", "endnote", "comment"} {
		n := 0
		for _, name := range byKind[kind+"s"] {
			root, err := d.enter(name, "w:"+kind+"s")
			if err != nil {
				return err
			}
			d.attributes(kind, root)
			d.each(kind, root, func(k *node) bool {
				if k.Name != "w:"+kind {
					return false
				}
				if t := k.Attrs["w:type"]; t != "" && t != "normal" {
					if meaningful(&node{Name: k.Name, Kids: k.Kids}) {
						d.drop(kind, "unsupported", k)
					} else {
						// 글은 없어도 안의 모르는 요소는 보고해야 하므로 걷는다.
						d.attributes(kind, k)
						d.body(&area{at: kind, merged: true}, k)
					}
					return true
				}
				n++
				at := kind + "[" + strconv.Itoa(n) + "]"
				d.attributes(at, k)
				d.keep(k, "w:author", "w:date", "w:initials")
				d.heads = map[int]string{}
				d.targets[at] = kind + " " + k.Attrs["w:id"]
				d.merged(model.Block{Loc: at, Kind: kind}, k)
				return true
			})
			d.leave()
		}
	}
	for i, b := range d.blocks {
		d.blocks[i].AttachedTo = d.referencesByID[d.targets[b.Loc]]
	}
	return nil
}

func (d *derived) addParent(kind string, n *node, at string) {
	id := n.Attrs["w:id"]
	k := kind + " " + id
	if id != "" && !slices.Contains(d.referencesByID[k], at) {
		d.referencesByID[k] = append(d.referencesByID[k], at)
	}
}

// properties는 문서 속성의 글자를 원본 값으로 남긴다.
func (d *derived) properties() {
	for _, name := range d.c.order {
		root := d.c.xml[name]
		if path.Dir(name) != "docProps" || root == nil {
			continue
		}
		d.seen[name] = true
		var walk func(*node, string)
		walk = func(n *node, at string) {
			if v := n.Attrs["name"]; v != "" {
				at += "[" + v + "]"
			}
			for _, k := range n.Kids {
				if k.Name != "" {
					walk(k, at+"/"+k.Name)
					continue
				}
				d.store(at, k.Text)
				if strings.HasSuffix(n.Name, "/elements/1.1/:title") {
					d.title = k.Text
				}
			}
		}
		walk(root.Kids[0], name)
	}
}

var plainParts = words(`styles stylesWithEffects numbering settings fontTable webSettings theme themeOverride font thumbnail
	commentsExtended commentsIds commentsExtensible people customXml customXmlProps printerSettings`)

var partReasons = map[string]string{"image": "image", "chart": "chart", "chartEx": "chart",
	"oleObject": "embedded_object", "package": "embedded_object", "control": "embedded_object"}

// leftovers는 위치에서 처리하지 않은 외부 관계와 부품이다.
func (d *derived) leftovers() {
	kinds := map[string]string{}
	for _, source := range slices.Sorted(maps.Keys(d.c.links)) {
		for _, l := range d.c.links[source] {
			if l.outside {
				if !d.followed[source+"\x00"+l.id] {
					d.miss("document", "external_ref", nil, []string{l.target})
				}
			} else if kinds[l.target] == "" {
				kinds[l.target] = l.kind
			}
		}
	}
	for _, name := range d.c.order {
		if d.seen[name] || name == "[Content_Types].xml" || relationshipFile.MatchString(name) {
			continue
		}
		var texts []string
		if root := d.c.xml[name]; root != nil {
			texts = allText(root.Kids[0])
		}
		kind := kinds[name]
		if plainParts[kind] && len(texts) == 0 {
			d.ignored["part:"+kind]++
			continue
		}
		reason := partReasons[kind]
		if reason == "" {
			reason = "unsupported"
			if strings.HasPrefix(kind, "diagram") {
				reason = "diagram"
			}
		}
		d.miss("document", reason, nil, append([]string{name}, texts...))
	}
}

// instructions는 처리 지시문이다. 내용 부품의 것만 원본 단위를 가진다.
func (d *derived) instructions() {
	for _, name := range d.c.order {
		root := d.c.xml[name]
		if root == nil {
			continue
		}
		for _, p := range root.Instructions {
			var ids []string
			if d.isContent(name) && d.seen[name] {
				ids = []string{name + "#" + p.ID}
			}
			d.miss("document", "unknown_element", ids, []string{p.Value})
		}
	}
}
