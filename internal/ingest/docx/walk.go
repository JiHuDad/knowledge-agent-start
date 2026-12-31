package docx

// 본문·머리글·각주 등 내용 부품을 걸어 블록과 누락을 만든다.

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

type walker struct {
	ctx   context.Context
	p     *pack
	doc   *model.Document
	pt    *part // 지금 걷는 내용 부품
	style styles

	headings [9]string
	textbox  map[string]int // 위치 → 지금까지의 글상자 수
	consumed map[string]bool
	reached  map[string]bool // 위치에서 처리한 관계: 부품 \x00 ID
	fields   []*field
	headers  []string // sectPr가 가리킨 순서의 머리글 부품
	footers  []string
	notes    map[string]map[string]bool // footnote/endnote → 있는 w:id
	parents  map[noteKey][]string
	noteKeys map[string]noteKey
	units    []track.Claim
}

type noteKey struct{ kind, id string }

func (w *walker) noteReference(kind, id, loc string) {
	if id == "" {
		return
	}
	key := noteKey{kind, id}
	if !slices.Contains(w.parents[key], loc) {
		w.parents[key] = append(w.parents[key], loc)
	}
}

type field struct {
	instr strings.Builder
	loc   string
	done  bool
}

// flow는 문단과 표를 차례로 담는 곳이다. join이 있으면 문단들이 블록 하나로 합쳐진다.
type flow struct {
	base               string
	paragraphs, tables int
	join               *joined
}

type joined struct {
	loc    string
	texts  []string
	depths []int
	hidden []bool
}

// paragraph는 문단 하나를 읽는 동안의 상태다.
type paragraph struct {
	loc, styleID    string
	b               strings.Builder
	visible, hidden bool
}

func (p *paragraph) add(s string, hidden bool) {
	p.b.WriteString(s)
	if strings.TrimSpace(s) != "" {
		if hidden {
			p.hidden = true
		} else {
			p.visible = true
		}
	}
}

func (w *walker) value(source, v string) {
	w.doc.SourceValues = append(w.doc.SourceValues, model.SourceValue{Source: source, Value: v})
}

func (w *walker) valueOf(n *track.Node, keys ...string) {
	for _, k := range keys {
		if v, ok := n.Attrs[k]; ok {
			w.value(n.ID+"/@"+k, v)
		}
	}
}

// gap은 원본 단위를 누락 하나에 묶는다. extra는 원본 단위가 아닌 원본 값이다.
func (w *walker) gap(loc, reason, message string, claims []track.Claim, extra ...string) {
	// 빈 문구로 시작해야 모든 글자가 원문 그대로 Detail에 남는다.
	track.AddGap(w.doc, loc, reason, "", claims...)
	g := &w.doc.Gaps[len(w.doc.Gaps)-1]
	for _, v := range extra {
		g.Detail += " {" + v + "}"
	}
	g.Detail = message + g.Detail
}

func skip(_, a string) bool { return a == "xmlns" || strings.HasPrefix(a, "xmlns:") }

func (w *walker) drop(loc, reason, message string, n *track.Node, extra ...string) {
	w.gap(loc, reason, message, track.Deep(n, skip), extra...)
}

func (w *walker) unknown(loc string, n *track.Node) {
	w.drop(loc, "unknown_element", "모르는 요소 "+n.Name, n)
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}

var commonAttrs = set(`w:rsidR w:rsidRPr w:rsidDel w:rsidP w:rsidRDefault w:rsidTr w:rsidSect w14:paraId w14:textId xml:space`)

const revision = `w:id w:author w:date w16du:dateUtc`

// 요소마다 허용하는 속성이다. 목록에 없는 속성은 누락이다.
var attrsOf = func() map[string]map[string]bool {
	m := map[string]map[string]bool{}
	for names, attrs := range map[string]string{
		"w:document": "w:conformance", "mc:Choice": "Requires", "w:hdr w:ftr w:footnotes w:endnotes w:comments": "",
		"w:ins w:del w:moveTo w:moveFrom": revision,
		"w:comment":                       "w:id w:author w:date w:initials", "w:footnote w:endnote": "w:id w:type",
		"w:hyperlink": "r:id w:anchor w:tooltip w:history w:tgtFrame w:docLocation",
		"w:fldSimple": "w:instr w:dirty w:fldLock", "w:fldChar": "w:fldCharType w:dirty w:fldLock",
		"w:br": "w:type w:clear", "w:ptab": "w:relativeTo w:alignment w:leader",
		"w:smartTag w:customXml": "w:uri w:element", "w:dir w:bdo": "w:val",
		"w:footnoteReference w:endnoteReference":                   "w:id w:customMarkFollows",
		"w:commentReference w:commentRangeStart w:commentRangeEnd": "w:id w:displacedByCustomXml",
		"w:bookmarkStart": "w:id w:name w:colFirst w:colLast w:displacedByCustomXml",
		"w:bookmarkEnd w:moveFromRangeEnd w:moveToRangeEnd w:customXmlInsRangeEnd w:customXmlDelRangeEnd": "w:id w:displacedByCustomXml",
		"w:moveFromRangeStart w:moveToRangeStart":                                                         "w:id w:name w:author w:date w:displacedByCustomXml",
		"w:customXmlInsRangeStart w:customXmlDelRangeStart":                                               revision,
		"w:proofErr":  "w:type",
		"w:permStart": "w:id w:edGrp w:ed w:colFirst w:colLast w:displacedByCustomXml",
		"w:permEnd":   "w:id w:displacedByCustomXml",
	} {
		for _, name := range strings.Fields(names) {
			m[name] = set(attrs)
		}
	}
	return m
}()

var markers = set(`w:proofErr w:bookmarkStart w:bookmarkEnd w:commentRangeStart w:commentRangeEnd w:permStart w:permEnd
	w:moveFromRangeStart w:moveFromRangeEnd w:moveToRangeStart w:moveToRangeEnd w:customXmlInsRangeStart
	w:customXmlInsRangeEnd w:customXmlDelRangeStart w:customXmlDelRangeEnd w:lastRenderedPageBreak w:commentReference
	w:footnoteRef w:endnoteRef w:annotationRef w:separator w:continuationSeparator w:softHyphen`)

// 서식·설정 요소다. w14 이후 확장 요소는 이 목록 없이 허용한다.
var properties = set(`w:pPr w:rPr w:tblPr w:trPr w:tcPr w:sectPr w:tblPrEx w:tblGrid w:sdtPr w:sdtEndPr w:customXmlPr w:smartTagPr
	w:pStyle w:rStyle w:keepNext w:keepLines w:pageBreakBefore w:framePr w:widowControl w:numPr w:ilvl w:numId
	w:suppressLineNumbers w:pBdr w:top w:left w:bottom w:right w:start w:end w:between w:bar w:shd w:tabs w:tab
	w:suppressAutoHyphens w:kinsoku w:wordWrap w:overflowPunct w:topLinePunct w:autoSpaceDE w:autoSpaceDN w:bidi
	w:adjustRightInd w:snapToGrid w:spacing w:ind w:contextualSpacing w:mirrorIndents w:suppressOverlap w:jc
	w:textDirection w:textAlignment w:textboxTightWrap w:outlineLvl w:divId w:cnfStyle w:pPrChange w:rPrChange
	w:rFonts w:b w:bCs w:i w:iCs w:caps w:smallCaps w:strike w:dstrike w:outline w:shadow w:emboss w:imprint w:noProof
	w:vanish w:webHidden w:color w:w w:kern w:position w:sz w:szCs w:highlight w:u w:effect w:bdr w:fitText
	w:vertAlign w:rtl w:cs w:em w:lang w:eastAsianLayout w:specVanish w:oMath w:ins w:del w:moveFrom w:moveTo
	w:tblStyle w:tblpPr w:tblOverlap w:bidiVisual w:tblStyleRowBandSize w:tblStyleColBandSize w:tblW w:tblCellSpacing
	w:tblInd w:tblBorders w:insideH w:insideV w:tblLayout w:tblCellMar w:tblLook w:tblCaption w:tblDescription
	w:tblPrChange w:tblPrExChange w:tblGridChange w:gridCol w:gridBefore w:gridAfter w:wBefore w:wAfter w:cantSplit
	w:trHeight w:tblHeader w:hidden w:trPrChange w:tcW w:gridSpan w:hMerge w:vMerge w:tcBorders w:tl2br w:tr2bl w:noWrap
	w:tcMar w:tcFitText w:vAlign w:hideMark w:headers w:cellIns w:cellDel w:cellMerge w:tcPrChange
	w:headerReference w:footerReference w:footnotePr w:endnotePr w:type w:pgSz w:pgMar w:paperSrc w:pgBorders
	w:lnNumType w:pgNumType w:cols w:col w:formProt w:noEndnote w:titlePg w:docGrid w:printerSettings w:sectPrChange
	w:pos w:numFmt w:numStart w:numRestart
	w:alias w:tag w:id w:lock w:placeholder w:docPart w:temporary w:showingPlcHdr w:dataBinding w:label w:tabIndex
	w:docPartObj w:docPartList w:docPartGallery w:docPartCategory w:docPartUnique w:richText w:text w:picture
	w:comboBox w:dropDownList w:listItem w:date w:dateFormat w:lid w:storeMappedDataAs w:calendar w:group
	w:bibliography w:citation w:equation w:appearance w:color w:attr w:uri w:rtlGutter`)

var extension = []string{"w14:", "w15:", "w16"}

func extended(name string) bool {
	return slices.ContainsFunc(extension, func(p string) bool { return strings.HasPrefix(name, p) })
}

var propertyPrefix = set(`w w14 w15 w16 w16se w16cid w16cex w16sdtdh w16du r mc xml wp14`)

// attributes는 구조 요소의 모르는 속성을 누락으로 적는다.
func (w *walker) attributes(loc string, n *track.Node) {
	for _, a := range n.AttrOrder {
		if !skip("", a) && !commonAttrs[a] && !attrsOf[n.Name][a] && !strings.HasPrefix(a, "mc:") {
			w.gap(loc, "unknown_element", "모르는 속성 "+a, []track.Claim{track.AttrClaim(n, a)})
		}
	}
}

func (w *walker) stray(loc string, n *track.Node) {
	w.gap(loc, "unknown_element", "있을 수 없는 글자", []track.Claim{track.TextClaim(n)})
}

// props는 서식·설정 하위 트리다. 글자가 없어야 하며 이름과 개수만 남긴다.
func (w *walker) props(loc string, n *track.Node) {
	w.doc.Ignored[n.Name]++
	for _, a := range n.AttrOrder {
		prefix, _, ok := strings.Cut(a, ":")
		if !skip("", a) && !(ok && propertyPrefix[prefix]) {
			w.gap(loc, "unknown_element", "모르는 속성 "+a, []track.Claim{track.AttrClaim(n, a)})
		}
	}
	switch n.Name {
	case "w:tblCaption", "w:tblDescription", "w:alias", "w:tag":
		w.valueOf(n, "w:val")
	case "w:headerReference", "w:footerReference":
		w.reference(n)
	}
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
			if track.IsText(k) {
				w.stray(loc, k)
			}
		case properties[k.Name] || extended(k.Name):
			w.props(loc, k)
		default:
			w.unknown(loc, k)
		}
	}
}

func (w *walker) reference(n *track.Node) {
	r, ok := w.relation(n.Attrs["r:id"])
	if !ok {
		w.gap("document", "attachment_missing", "없는 머리글·바닥글 관계", nil, n.Attrs["r:id"])
		return
	}
	list := &w.headers
	if n.Name == "w:footerReference" {
		list = &w.footers
	}
	if !slices.Contains(*list, r.target) {
		*list = append(*list, r.target)
	}
}

func (w *walker) relation(id string) (relation, bool) {
	for _, r := range w.p.rels[w.pt.name] {
		if r.id == id {
			return r, true
		}
	}
	return relation{}, false
}

// follow는 누락으로 보고할 요소가 가리키는 관계를 따라간다. 안쪽 부품의 글자를 돌려주고,
// 외부 주소와 없는 부품은 따로 누락을 적는다.
func (w *walker) follow(loc string, n *track.Node) (texts []string) {
	var visit func(*track.Node)
	visit = func(n *track.Node) {
		if n.Name == "w:txbxContent" {
			return
		}
		for _, a := range n.AttrOrder {
			if !strings.HasPrefix(a, "r:") {
				continue
			}
			r, ok := w.relation(n.Attrs[a])
			switch {
			case !ok:
				w.gap(loc, "attachment_missing", "없는 관계 "+n.Attrs[a], nil, n.Attrs[a])
			case r.external:
				w.reached[w.pt.name+"\x00"+r.id] = true
				w.gap(loc, "external_ref", "외부 링크는 열지 않음", nil, r.target)
			case w.p.parts[r.target] == nil:
				w.gap(loc, "attachment_missing", "없는 부품", nil, r.target)
			default:
				texts = append(texts, w.consume(r.target)...)
			}
		}
		for _, k := range n.Kids {
			visit(k)
		}
	}
	visit(n)
	return texts
}

// consume은 부품과 그 부품이 가리키는 부품을 처리한 것으로 적고 글자를 모은다.
func (w *walker) consume(name string) (texts []string) {
	pt := w.p.parts[name]
	if pt == nil || w.consumed[name] || w.isContent(name) {
		return nil
	}
	w.consumed[name] = true
	if pt.root != nil {
		texts = deepText(pt.root)
	}
	for _, r := range w.p.rels[name] {
		if !r.external {
			texts = append(texts, w.consume(r.target)...)
		}
	}
	return texts
}

// each는 어느 위치에서나 같은 뜻인 감싸는 요소·표식을 처리하고 나머지를 handle에 넘긴다.
func (w *walker) each(loc string, n *track.Node, handle func(k *track.Node) bool) {
	for _, k := range n.Kids {
		w.one(loc, k, handle)
	}
}

func (w *walker) one(loc string, k *track.Node, handle func(*track.Node) bool) {
	switch {
	case k.Name == "":
		if track.IsText(k) {
			w.stray(loc, k)
		}
	case markers[k.Name]:
		switch k.Name {
		case "w:commentReference", "w:commentRangeStart", "w:commentRangeEnd":
			w.noteReference("comment", k.Attrs["w:id"], loc)
		}
		w.doc.Ignored[k.Name]++
		w.attributes(loc, k)
		if k.Name == "w:bookmarkStart" {
			w.valueOf(k, "w:name")
		}
		w.each(loc, k, func(*track.Node) bool { return false })
	case k.Name == "w:sdt":
		w.attributes(loc, k)
		w.each(loc, k, func(c *track.Node) bool {
			switch c.Name {
			case "w:sdtPr", "w:sdtEndPr":
				w.props(loc, c)
			case "w:sdtContent":
				w.attributes(loc, c)
				w.each(loc, c, handle)
			default:
				return false
			}
			return true
		})
	case k.Name == "w:ins" || k.Name == "w:moveTo":
		w.attributes(loc, k)
		w.valueOf(k, "w:author", "w:date")
		w.each(loc, k, handle)
	case k.Name == "w:del" || k.Name == "w:moveFrom":
		w.drop(loc, "deleted_text", "삭제된 변경 내용", k)
	case k.Name == "w:customXml" || k.Name == "w:smartTag" || k.Name == "w:dir" || k.Name == "w:bdo":
		w.attributes(loc, k)
		w.each(loc, k, func(c *track.Node) bool {
			if c.Name == "w:customXmlPr" || c.Name == "w:smartTagPr" {
				w.props(loc, c)
				return true
			}
			w.one(loc, c, handle)
			return true
		})
	case k.Name == "mc:AlternateContent":
		w.alternate(loc, k, handle)
	case k.Name == "m:oMath" || k.Name == "m:oMathPara":
		w.drop(loc, "equation", "수식", k)
	case k.Name == "w:altChunk":
		w.drop(loc, "unsupported", "끼워 넣은 다른 문서", k, w.follow(loc, k)...)
	case k.Name == "w:subDoc":
		w.drop(loc, "external_ref", "하위 문서 연결", k, w.follow(loc, k)...)
	case k.Name == "w:contentPart":
		w.drop(loc, "unsupported", "외부 형식 내용", k, w.follow(loc, k)...)
	default:
		if !handle(k) {
			w.unknown(loc, k)
		}
	}
}

// visibleText는 대체 표현끼리 같은 내용인지 비교하는 값이다.
func visibleText(n *track.Node) string {
	var b strings.Builder
	var visit func(*track.Node)
	visit = func(n *track.Node) {
		switch n.Name {
		case "w:t", "m:t", "a:t", "w:delText", "w:instrText":
			b.WriteString(text(n))
		}
		b.WriteString(n.Attrs["string"])
		for _, k := range n.Kids {
			visit(k)
		}
	}
	visit(n)
	return strings.Join(strings.Fields(b.String()), "")
}

// covers는 other를 읽지 않아도 잃는 것이 없는지 본다. 글자가 아닌 손실 거리가
// 모두 chosen에도 있어야 한다.
func covers(chosen, other *track.Node) bool {
	have := carried(chosen)
	for feature := range carried(other) {
		if !have[feature] {
			return false
		}
	}
	return true
}

// 대체 갈래에서 글자 비교만으로 버려도 되는 내용 요소다. 서식·표식은 따로 본다.
var content = set(`mc:AlternateContent mc:Choice mc:Fallback w:p w:r w:t w:tbl w:tr w:tc w:txbxContent w:br w:tab w:ptab w:cr
	w:noBreakHyphen w:fldChar w:fldSimple w:instrText w:hyperlink w:sdt w:sdtContent w:ins w:moveTo w:smartTag w:customXml
	w:dir w:bdo w:footnoteReference w:endnoteReference w:ruby w:rt w:rubyBase`)

// 그림·개체·도형 안에서만 아는 이름공간이다.
var drawingSpaces = set(`v o w10 wp wp14 a a14 wps wpg wpc pic c dgm w14`)

var carriers = map[string]string{
	"a:blip": "image", "v:imagedata": "image", "pic:pic": "image", "c:chart": "chart", "dgm:relIds": "diagram",
	"o:OLEObject": "object", "w:control": "object", "w:object": "object", "w:sym": "symbol", "w:rubyPr": "ruby setting",
	"w:del": "deleted", "w:moveFrom": "deleted", "w:delText": "deleted", "w:delInstrText": "deleted",
}

// carried는 갈래에 담긴 손실 거리(그림, 관계, 모르는 요소, 그림 밖 글자 등)의 집합이다.
func carried(branch *track.Node) map[string]bool {
	found := map[string]bool{}
	var visit func(n *track.Node, drawing, formatting bool)
	visit = func(n *track.Node, drawing, formatting bool) {
		for _, a := range n.AttrOrder {
			if strings.HasPrefix(a, "r:") {
				found["relation "+n.Attrs[a]] = true
			}
		}
		if what := carriers[n.Name]; what != "" && !formatting {
			found[what] = true
		}
		prefix, _, _ := strings.Cut(n.Name, ":")
		switch {
		case n.Name == "w:drawing" || n.Name == "w:pict" || n.Name == "w:object":
			found["figure"] = true
			drawing = true
		case n.Name == "w:txbxContent":
			drawing = false
		case n.Name == "m:oMath" || n.Name == "m:oMathPara":
			found["equation"] = true
			return
		case formatting:
			if !properties[n.Name] && !extended(n.Name) {
				found["element "+n.Name] = true
			}
		case properties[n.Name]:
			formatting = true
		case drawing && drawingSpaces[prefix]:
		case !content[n.Name] && !markers[n.Name] && carriers[n.Name] == "":
			found["element "+n.Name] = true
		}
		for _, k := range n.Kids {
			switch {
			case k.Name != "":
				visit(k, drawing, formatting)
			case track.IsText(k) && !textual[n.Name] && !layoutText[n.Name]:
				found["text "+k.Text] = true
			}
		}
	}
	for _, k := range branch.Kids {
		if k.Name != "" {
			visit(k, false, false)
		} else if track.IsText(k) {
			found["text "+k.Text] = true
		}
	}
	return found
}

var textual = set(`w:t m:t a:t w:delText w:instrText`)

// alternate는 첫 Choice(없으면 Fallback)를 읽는다. 다른 갈래는 글자가 같고 잃는 것이 없으면 중복이다.
func (w *walker) alternate(loc string, n *track.Node, handle func(*track.Node) bool) {
	w.attributes(loc, n)
	chosen := child(n, "mc:Choice")
	if chosen == nil {
		chosen = child(n, "mc:Fallback")
	}
	for _, k := range n.Kids {
		switch {
		case k == chosen:
			w.attributes(loc, k)
			w.each(loc, k, handle)
		case k.Name == "mc:Choice" || k.Name == "mc:Fallback":
			if chosen != nil && visibleText(k) == visibleText(chosen) && covers(chosen, k) {
				w.attributes(loc, k)
				w.doc.Ignored[k.Name]++
			} else {
				w.drop(loc, "unsupported", "내용이 다른 대체 표현", k, w.follow(loc, k)...)
			}
		case k.Name == "":
			if track.IsText(k) {
				w.stray(loc, k)
			}
		default:
			w.unknown(loc, k)
		}
	}
}

// blocks는 문단·표를 담는 요소 하나를 읽는다.
func (w *walker) blocks(f *flow, n *track.Node) {
	at := f.base
	if f.join != nil {
		at = f.join.loc
	}
	w.each(at, n, func(k *track.Node) bool { return w.block(f, at, k) })
}

func (w *walker) block(f *flow, at string, k *track.Node) bool {
	if w.ctx.Err() != nil {
		return true
	}
	switch k.Name {
	case "w:p":
		f.paragraphs++
		w.paragraph(f, k)
	case "w:tbl":
		f.tables++
		base := f.base
		if f.join != nil {
			base = f.join.loc
		}
		w.table(base+"/tbl["+strconv.Itoa(f.tables)+"]", k)
	case "w:sectPr", "w:tcPr":
		w.props(at, k)
	default:
		return false
	}
	return true
}

func (w *walker) paragraph(f *flow, n *track.Node) {
	p := &paragraph{loc: f.base + "/p[" + strconv.Itoa(f.paragraphs) + "]"}
	if f.join != nil {
		p.loc = f.join.loc
	}
	w.attributes(p.loc, n)
	pPr := child(n, "w:pPr")
	p.styleID = val(pPr, "w:pStyle")
	kind, level, depth := w.style.paragraphKind(pPr)

	// 글상자 블록이 이 문단 뒤에 오도록 자리를 먼저 잡는다.
	slot := -1
	if f.join == nil {
		slot = len(w.doc.Blocks)
		w.doc.Blocks = append(w.doc.Blocks, model.Block{Loc: p.loc, Kind: kind, ListDepth: depth})
		for i, h := range w.headings {
			if h != "" && (level == 0 || i < level-1) {
				w.doc.Blocks[slot].Headings = append(w.doc.Blocks[slot].Headings, h)
			}
		}
	}
	w.each(p.loc, n, func(k *track.Node) bool { return w.inline(p, k) })

	s := p.b.String()
	empty := strings.TrimSpace(s) == ""
	if empty {
		w.doc.Ignored["p"]++
	}
	switch {
	case f.join != nil:
		if !empty {
			f.join.texts = append(f.join.texts, s)
			f.join.depths = append(f.join.depths, depth)
			f.join.hidden = append(f.join.hidden, p.hidden && !p.visible)
		}
	case empty:
		w.doc.Blocks = slices.Delete(w.doc.Blocks, slot, slot+1)
	default:
		w.doc.Blocks[slot].Text = s
		w.doc.Blocks[slot].Hidden = p.hidden && !p.visible
		if level > 0 {
			w.headings[level-1] = s
			clear(w.headings[level:])
		}
	}
}

// inline은 문단 바로 아래(또는 감싼 요소 안)의 요소다.
func (w *walker) inline(p *paragraph, k *track.Node) bool {
	handle := func(c *track.Node) bool { return w.inline(p, c) }
	switch k.Name {
	case "w:pPr":
		w.props(p.loc, k)
	case "w:r":
		w.run(p, k)
	case "w:hyperlink":
		w.attributes(p.loc, k)
		w.valueOf(k, "w:anchor", "w:tooltip", "w:docLocation")
		if id, ok := k.Attrs["r:id"]; ok {
			claim := []track.Claim{track.AttrClaim(k, "r:id")}
			switch r, found := w.relation(id); {
			case !found:
				w.gap(p.loc, "attachment_missing", "없는 링크 관계", claim)
			case r.external:
				w.reached[w.pt.name+"\x00"+r.id] = true
				w.gap(p.loc, "external_ref", "외부 링크는 열지 않음", claim, r.target)
			}
		}
		w.each(p.loc, k, handle)
	case "w:fldSimple":
		w.attributes(p.loc, k)
		w.valueOf(k, "w:instr")
		if external(k.Attrs["w:instr"]) {
			w.gap(p.loc, "external_ref", "외부를 가리키는 필드", nil, k.Attrs["w:instr"])
		}
		w.each(p.loc, k, handle)
	default:
		return false
	}
	return true
}

func external(instr string) bool {
	f := strings.Fields(instr)
	if len(f) == 0 {
		return false
	}
	switch strings.ToUpper(f[0]) {
	case "INCLUDEPICTURE", "INCLUDETEXT", "LINK", "DDE", "DDEAUTO":
		return true
	case "HYPERLINK":
		return len(f) > 1 && !strings.HasPrefix(f[1], `\l`)
	}
	return false
}

func (w *walker) endInstruction(f *field) {
	if f.done {
		return
	}
	f.done = true
	if external(f.instr.String()) {
		w.gap(f.loc, "external_ref", "외부를 가리키는 필드", nil, f.instr.String())
	}
}

func (w *walker) run(p *paragraph, n *track.Node) {
	w.attributes(p.loc, n)
	hidden := w.style.hidden(child(n, "w:rPr"), p.styleID)
	var handle func(*track.Node) bool
	// plain은 속성과 자식이 정해진 글자 요소다.
	plain := func(k *track.Node) {
		w.attributes(p.loc, k)
		w.each(p.loc, k, func(*track.Node) bool { return false })
	}
	handle = func(k *track.Node) bool {
		switch k.Name {
		case "w:rPr":
			w.props(p.loc, k)
		case "w:t":
			w.attributes(p.loc, k)
			for _, c := range k.Kids {
				if c.Name != "" {
					w.unknown(p.loc, c)
				}
			}
			s := text(k)
			p.add(s, hidden)
			if hidden && strings.TrimSpace(s) != "" {
				w.value(k.ID, s)
			}
		case "w:tab", "w:ptab":
			plain(k)
			p.add("\t", hidden)
		case "w:cr":
			plain(k)
			p.add("\n", hidden)
		case "w:br":
			plain(k)
			if t := k.Attrs["w:type"]; t == "" || t == "textWrapping" {
				p.add("\n", hidden)
			} else {
				w.doc.Ignored["w:br"]++
			}
		case "w:noBreakHyphen":
			plain(k)
			p.add("\u2011", hidden)
		case "w:fldChar":
			w.attributes(p.loc, k)
			switch k.Attrs["w:fldCharType"] {
			case "begin":
				w.fields = append(w.fields, &field{loc: p.loc})
			case "separate":
				if len(w.fields) > 0 {
					w.endInstruction(w.fields[len(w.fields)-1])
				}
			case "end":
				if len(w.fields) > 0 {
					w.endInstruction(w.fields[len(w.fields)-1])
					w.fields = w.fields[:len(w.fields)-1]
				}
			}
			// 양식 필드 설정(ffData)은 읽지 않는다.
			w.each(p.loc, k, func(*track.Node) bool { return false })
		case "w:instrText":
			w.attributes(p.loc, k)
			for _, c := range k.Kids {
				if c.Name != "" {
					w.unknown(p.loc, c)
				}
			}
			s := text(k)
			w.value(k.ID, s)
			if len(w.fields) > 0 {
				w.fields[len(w.fields)-1].instr.WriteString(s)
			}
		case "w:delText", "w:delInstrText":
			w.drop(p.loc, "deleted_text", "삭제된 변경 내용", k)
		case "w:footnoteReference", "w:endnoteReference":
			plain(k)
			w.doc.Ignored[k.Name]++
			kind := strings.TrimSuffix(strings.TrimPrefix(k.Name, "w:"), "Reference")
			w.noteReference(kind, k.Attrs["w:id"], p.loc)
			if !w.notes[kind][k.Attrs["w:id"]] {
				w.gap(p.loc, "attachment_missing", "가리키는 주석 글이 없음", nil, k.Attrs["w:id"])
			}
		case "w:drawing", "w:pict", "w:object":
			w.drawing(p.loc, k)
		case "w:sym":
			w.drop(p.loc, "unsupported", "글꼴 기호", k)
		case "w:ruby":
			w.attributes(p.loc, k)
			w.each(p.loc, k, func(c *track.Node) bool {
				switch c.Name {
				case "w:rubyPr":
					w.drop(p.loc, "unsupported", "덧말 설정", c)
				case "w:rt":
					w.drop(p.loc, "unsupported", "덧말", c)
				case "w:rubyBase":
					w.attributes(p.loc, c)
					w.each(p.loc, c, func(r *track.Node) bool { return w.inline(p, r) })
				default:
					return false
				}
				return true
			})
		default:
			return false
		}
		return true
	}
	w.each(p.loc, n, handle)
}

// 배치 값만 담는 요소다. 이 밖의 글자가 그림 안에 있으면 도형 글로 보고한다.
var layoutText = set(`wp:posOffset wp:align wp14:pctWidth wp14:pctHeight wp14:pctPosHOffset wp14:pctPosVOffset`)

type shape struct {
	ole, chart, smart, image, box, group, words bool
	boxes                                       []*track.Node
	claims                                      []track.Claim
}

func (s *shape) scan(n *track.Node) {
	switch n.Name {
	case "w:txbxContent":
		s.box = true
		s.boxes = append(s.boxes, n)
		return
	case "o:OLEObject", "w:control":
		s.ole = true
	case "c:chart":
		s.chart = true
	case "dgm:relIds":
		s.smart = true
	case "a:blip", "v:imagedata", "pic:pic":
		s.image = true
	case "wpg:wgp", "wpc:wpc", "v:group":
		s.group = true
	}
	s.claims = append(s.claims, track.Claim{ID: n.ID, Kind: track.Element})
	for _, a := range n.AttrOrder {
		if !skip("", a) {
			s.claims = append(s.claims, track.AttrClaim(n, a))
		}
		if n.Name == "v:textpath" && a == "string" {
			s.words = true
		}
	}
	for _, k := range n.Kids {
		switch {
		case k.Name != "":
			s.scan(k)
		case track.IsText(k):
			s.claims = append(s.claims, track.TextClaim(k))
			if !layoutText[n.Name] {
				s.words = true
			}
		}
	}
}

// drawing은 그림·개체·도형이다. 안의 글상자는 따로 읽는다.
func (w *walker) drawing(loc string, n *track.Node) {
	var s shape
	s.scan(n)
	var names func(*track.Node)
	names = func(n *track.Node) {
		if n.Name == "w:txbxContent" {
			return
		}
		if n.Name == "wp:docPr" {
			w.valueOf(n, "name", "title", "descr")
		}
		for _, k := range n.Kids {
			names(k)
		}
	}
	names(n)
	reason := ""
	switch {
	case s.ole || n.Name == "w:object":
		reason = "embedded_object"
	case s.chart:
		reason = "chart"
	case s.smart:
		reason = "diagram"
	case s.image:
		reason = "image"
	case s.words || s.group || !s.box:
		reason = "diagram"
	}
	if reason == "" {
		w.doc.Ignored[n.Name]++
	} else {
		texts := w.follow(loc, n)
		w.gap(loc, reason, "읽지 않는 그림·개체", s.claims, texts...)
	}
	for _, box := range s.boxes {
		w.textbox[loc]++
		at := loc + "/txbx[" + strconv.Itoa(w.textbox[loc]) + "]"
		w.attributes(at, box)
		saved := w.headings
		w.blocks(&flow{base: at}, box)
		w.headings = saved
	}
}

func (w *walker) table(loc string, n *track.Node) {
	w.attributes(loc, n)
	rows := 0
	origin := map[int]int{} // 시작 열 → 세로 병합 시작 블록(-2 이하이면 Cells의 -2-index 위치)
	w.each(loc, n, func(k *track.Node) bool {
		switch k.Name {
		case "w:tblPr", "w:tblGrid":
			w.props(loc, k)
		case "w:tr":
			rows++
			w.row(loc+"/r["+strconv.Itoa(rows)+"]", k, origin)
		default:
			return false
		}
		return true
	})
}

func number(n *track.Node, name string, fallback int) int {
	v, err := strconv.Atoi(val(n, name))
	if err != nil || v < 0 || v > 16384 {
		return fallback
	}
	return v
}

func hasContent(n *track.Node) bool {
	switch n.Name {
	case "w:drawing", "w:pict", "w:object", "m:oMath", "m:oMathPara", "w:sym":
		return true
	}
	for _, k := range n.Kids {
		if track.IsText(k) || k.Name != "" && hasContent(k) {
			return true
		}
	}
	return false
}

func (w *walker) row(loc string, n *track.Node, origin map[int]int) {
	w.attributes(loc, n)
	trPr := child(n, "w:trPr")
	column := 1
	hiddenRow := false
	if trPr != nil {
		column += number(trPr, "w:gridBefore", 0)
		if v := toggle(trPr, "w:hidden"); v != nil {
			hiddenRow = *v
		}
	}
	header := ""
	if h := toggle(trPr, "w:tblHeader"); h != nil && *h {
		header = "col"
	}
	last := -1 // 가로 병합(hMerge)의 시작 블록
	w.each(loc, n, func(k *track.Node) bool {
		switch k.Name {
		case "w:trPr", "w:tblPrEx":
			w.props(loc, k)
			return true
		case "w:tc":
		default:
			return false
		}
		tcPr := child(k, "w:tcPr")
		span, vertical, horizontal := 1, "", ""
		if tcPr != nil {
			span = max(number(tcPr, "w:gridSpan", 1), 1)
			if m := child(tcPr, "w:vMerge"); m != nil {
				vertical = m.Attrs["w:val"]
				if vertical == "" {
					vertical = "continue"
				}
			}
			if m := child(tcPr, "w:hMerge"); m != nil {
				horizontal = m.Attrs["w:val"]
				if horizontal == "" {
					horizontal = "continue"
				}
			}
		}
		at := loc + "/c[" + strconv.Itoa(column) + "]"
		start, vmerged := origin[column]
		vmerged = vmerged && vertical == "continue"
		switch {
		case vmerged || horizontal == "continue":
			if vmerged {
				if start >= 0 {
					b := &w.doc.Blocks[start]
					b.RowSpan = max(b.RowSpan, 1) + 1
				} else if start <= -2 {
					w.doc.Cells[-2-start].RowSpan++
				}
			} else if last >= 0 {
				b := &w.doc.Blocks[last]
				b.ColSpan = max(b.ColSpan, 1) + span
			} else if last <= -2 {
				w.doc.Cells[-2-last].ColSpan += span
			}
			if hasContent(k) {
				w.drop(at, "unsupported", "병합에 가려진 칸", k)
			} else {
				w.cell(at, k, false)
			}
		default:
			i := w.cell(at, k, hiddenRow)

			if i < 0 {
				i = -2 - len(w.doc.Cells)
				w.doc.Cells = append(w.doc.Cells, model.Cell{Loc: at, RowSpan: 1, ColSpan: span, Header: header})
			} else {
				w.doc.Blocks[i].Header = header
			}
			if i >= 0 && span > 1 {
				w.doc.Blocks[i].ColSpan = span
			}
			delete(origin, column)
			if vertical != "" {
				origin[column] = i
			}
			last = i
		}
		column += span
		return true
	})
}

// cell은 칸 하나를 읽고 블록 번호를 낸다. 글이 없으면 -1이다.
func (w *walker) cell(loc string, n *track.Node, hidden bool) int {
	w.attributes(loc, n)
	join := &joined{loc: loc}
	slot := len(w.doc.Blocks)
	b := model.Block{Loc: loc, Kind: "table_cell"}
	for _, h := range w.headings {
		if h != "" {
			b.Headings = append(b.Headings, h)
		}
	}
	w.doc.Blocks = append(w.doc.Blocks, b)
	saved := w.headings
	w.blocks(&flow{base: loc, join: join}, n)
	w.headings = saved
	if !w.finish(slot, join) {
		return -1
	}
	if hidden {
		w.doc.Blocks[slot].Hidden = true
	}
	return slot
}

// finish는 합친 문단을 자리에 채운다. 글이 없으면 자리를 없앤다.
func (w *walker) finish(slot int, join *joined) bool {
	if len(join.texts) == 0 {
		w.doc.Blocks = slices.Delete(w.doc.Blocks, slot, slot+1)
		return false
	}
	b := &w.doc.Blocks[slot]
	b.Text = strings.Join(join.texts, "\n")
	b.Hidden = !slices.Contains(join.hidden, false)
	if slices.ContainsFunc(join.depths, func(d int) bool { return d != 0 }) {
		b.ParagraphDepths = join.depths
	}
	return true
}
