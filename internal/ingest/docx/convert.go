package docx

// 패키지에서 내용 부품을 골라 차례로 걷고, 남은 부품과 관계를 보고한다.

import (
	"context"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

// 글이 없으면 서식·설정으로 보는 부품의 관계 종류다.
var formatKinds = set(`styles stylesWithEffects numbering settings fontTable webSettings theme themeOverride font thumbnail
	commentsExtended commentsIds commentsExtensible people customXml customXmlProps printerSettings`)

var contentKinds = []string{"header", "footer", "footnotes", "endnotes", "comments"}

var rootOf = map[string]string{"header": "w:hdr", "footer": "w:ftr", "footnotes": "w:footnotes",
	"endnotes": "w:endnotes", "comments": "w:comments"}

func (w *walker) isContent(name string) bool {
	for _, r := range w.p.rels[""] {
		if r.kind == "officeDocument" && r.target == name {
			return true
		}
	}
	for _, list := range w.p.rels {
		for _, r := range list {
			if !r.external && r.target == name && slices.Contains(contentKinds, r.kind) {
				return true
			}
		}
	}
	return false
}

// open은 내용 부품을 원본 단위에 넣고 ID 앞에 부품 이름을 붙인다.
func (w *walker) open(name, root string) (*track.Node, error) {
	pt := w.p.parts[name]
	if pt == nil || pt.root == nil || w.consumed[name] || top(pt).Name != root {
		return nil, corrupt("필요한 부품이 없거나 루트가 %s가 아님: %s", root, name)
	}
	w.consumed[name] = true
	var walk func(*track.Node)
	walk = func(n *track.Node) {
		if n.ID != "" {
			n.ID = name + "#" + n.ID
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(pt.root)
	for i := range pt.instructions {
		pt.instructions[i].ID = name + "#" + pt.instructions[i].ID
	}
	w.units = append(w.units, track.Claims(pt.root, skip)...)
	w.pt = pt
	w.headings = [9]string{}
	w.fields = nil
	return top(pt), nil
}

func (w *walker) closeFields() {
	for _, f := range w.fields {
		w.endInstruction(f)
	}
	w.fields = nil
}

func (r Reader) parse(ctx context.Context, file string, doc *model.Document) error {
	p, err := load(ctx, file, r.Limits.withDefaults())
	if err != nil {
		return err
	}
	if err := p.parseAll(ctx, doc.Ignored); err != nil {
		return err
	}
	w := &walker{ctx: ctx, p: p, doc: doc, textbox: map[string]int{}, consumed: map[string]bool{},
		parents: map[noteKey][]string{}, noteKeys: map[string]noteKey{}, reached: map[string]bool{}, notes: map[string]map[string]bool{}}
	main := ""
	for _, rel := range p.rels[""] {
		if rel.kind == "officeDocument" && !rel.external {
			main = rel.target
		}
	}
	// 같은 종류의 부품 목록(본문 관계 순).
	related := map[string][]string{}
	for _, rel := range p.rels[main] {
		if !rel.external && !slices.Contains(related[rel.kind], rel.target) {
			related[rel.kind] = append(related[rel.kind], rel.target)
		}
	}
	for _, kind := range []string{"footnote", "endnote"} {
		w.notes[kind] = map[string]bool{}
		for _, name := range related[kind+"s"] {
			for _, n := range elements(top(p.parts[name])) {
				w.notes[kind][n.Attrs["w:id"]] = true
			}
		}
	}
	if len(related["styles"]) > 0 {
		w.style = readStyles(top(p.parts[related["styles"][0]]))
	}
	w.coreProperties()

	root, err := w.open(main, "w:document")
	if err != nil {
		return err
	}
	w.attributes("body", root)
	bodies := 0
	w.each("body", root, func(k *track.Node) bool {
		switch {
		case k.Name == "w:body" && bodies == 0:
			bodies++
			w.attributes("body", k)
			w.blocks(&flow{base: "body"}, k)
		case k.Name == "w:background" && len(k.Kids) == 0:
			w.props("body", k)
		default:
			return false
		}
		return true
	})
	w.closeFields()

	for _, kind := range []string{"header", "footer"} {
		order := w.headers
		if kind == "footer" {
			order = w.footers
		}
		rest := slices.Clone(related[kind])
		slices.Sort(rest)
		for _, name := range rest {
			if !slices.Contains(order, name) {
				order = append(order, name)
			}
		}
		for i, name := range order {
			root, err := w.open(name, rootOf[kind])
			if err != nil {
				return err
			}
			at := kind + "[" + strconv.Itoa(i+1) + "]"
			w.attributes(at, root)
			w.blocks(&flow{base: at}, root)
			w.closeFields()
		}
	}
	for _, kind := range []string{"footnotes", "endnotes", "comments"} {
		one := strings.TrimSuffix(kind, "s")
		count := 0
		for _, name := range related[kind] {
			root, err := w.open(name, rootOf[kind])
			if err != nil {
				return err
			}
			w.attributes(one, root)
			w.each(one, root, func(k *track.Node) bool {
				if k.Name != "w:"+one {
					return false
				}
				// 구분선 주석은 번호를 매기지 않는다.
				if t := k.Attrs["w:type"]; t != "" && t != "normal" {
					if hasContent(k) {
						w.drop(one, "unsupported", "구분선 주석의 내용", k)
					} else {
						// 글은 없어도 안의 모르는 요소는 보고해야 하므로 걷는다.
						w.attributes(one, k)
						w.blocks(&flow{base: one, join: &joined{loc: one}}, k)
					}
					return true
				}
				count++
				w.note(one+"["+strconv.Itoa(count)+"]", one, k)
				return true
			})
			w.closeFields()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 주석 번호는 출력 순서다. 참조는 종류별 XML id로 모든 부품을 읽은 뒤 연결한다.
	for i, b := range doc.Blocks {
		if key, ok := w.noteKeys[b.Loc]; ok {
			doc.Blocks[i].AttachedTo = w.parents[key]
		}
	}
	w.rest()

	// 처리 지시문은 읽지 않는다.
	for _, name := range p.names {
		for _, pi := range p.parts[name].instructions {
			var claims []track.Claim
			if w.isContent(name) && w.consumed[name] {
				claims = []track.Claim{{ID: pi.ID, Kind: track.Processing}}
			}
			w.gap("document", "unknown_element", "처리 지시문 "+name, claims, pi.Value)
		}
	}
	if len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		w.gap("document", "empty", "읽을 글이 없음", nil)
	}
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	doc.Trace = track.Tally(w.units, doc.Gaps, false)
	return nil
}

func (w *walker) note(loc, kind string, n *track.Node) {
	w.attributes(loc, n)
	w.valueOf(n, "w:author", "w:date", "w:initials")
	w.noteKeys[loc] = noteKey{kind, n.Attrs["w:id"]}
	join := &joined{loc: loc}
	slot := len(w.doc.Blocks)
	w.doc.Blocks = append(w.doc.Blocks, model.Block{Loc: loc, Kind: kind})
	w.headings = [9]string{}
	w.blocks(&flow{base: loc, join: join}, n)
	w.finish(slot, join)
}

// coreProperties는 문서 속성의 글자를 원본 값으로 남긴다.
func (w *walker) coreProperties() {
	for _, name := range w.p.names {
		if path.Dir(name) != "docProps" || w.p.parts[name].root == nil {
			continue
		}
		w.consumed[name] = true
		var visit func(*track.Node, string)
		visit = func(n *track.Node, at string) {
			if v := n.Attrs["name"]; v != "" {
				at += "[" + v + "]"
			}
			for _, k := range n.Kids {
				if k.Name != "" {
					visit(k, at+"/"+k.Name)
				} else if track.IsText(k) {
					w.value(at, k.Text)
					if strings.HasSuffix(n.Name, "/elements/1.1/:title") {
						w.doc.Title = k.Text
					}
				}
			}
		}
		visit(top(w.p.parts[name]), name)
	}
}

func reasonFor(kind string) string {
	switch {
	case kind == "image":
		return "image"
	case kind == "chart" || kind == "chartEx":
		return "chart"
	case strings.HasPrefix(kind, "diagram"):
		return "diagram"
	case kind == "oleObject" || kind == "package" || kind == "control":
		return "embedded_object"
	}
	return "unsupported"
}

// rest는 위치에서 처리하지 않은 부품과 외부 관계를 문서 위치의 누락으로 적는다.
func (w *walker) rest() {
	kinds := map[string]string{}
	for _, source := range slices.Sorted(maps.Keys(w.p.rels)) {
		for _, r := range w.p.rels[source] {
			switch {
			case r.external:
				if !w.reached[source+"\x00"+r.id] {
					w.gap("document", "external_ref", "외부 링크는 열지 않음 "+r.kind, nil, r.target)
				}
			case kinds[r.target] == "":
				kinds[r.target] = r.kind
			}
		}
	}
	for _, name := range w.p.names {
		if _, isRels := relsSource(name); isRels || name == "[Content_Types].xml" || w.consumed[name] {
			continue
		}
		var texts []string
		if pt := w.p.parts[name]; pt.root != nil {
			texts = deepText(pt.root)
		}
		kind := kinds[name]
		if formatKinds[kind] && len(texts) == 0 {
			w.doc.Ignored["part:"+kind]++
			continue
		}
		w.gap("document", reasonFor(kind), "읽지 않는 부품", nil, append([]string{name}, texts...)...)
	}
}
