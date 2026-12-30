package pptx

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

type walker struct {
	ctx               context.Context
	p                 *pack
	doc               *model.Document
	name              string // 지금 읽는 내용 부품
	units             []track.Claim
	consumed, reached map[string]bool
	alternates        map[*track.Node]*track.Node
	slide             string
	counts            map[string]*counter
	notes             counter
	layout            bool
	fixed             []track.Claim
}

type counter struct{ paragraphs, rows int }

func skip(_, key string) bool { return key == "xmlns" || strings.HasPrefix(key, "xmlns:") }

func (w *walker) value(source, v string) {
	w.doc.SourceValues = append(w.doc.SourceValues, model.SourceValue{Source: source, Value: v})
}

// open은 내용 부품마다 한 번만 원본 단위를 등록한다. 대체 표현을 고르기 전의 ID를 유지한다.
func (w *walker) open(name, root string) (*track.Node, error) {
	pt := w.p.parts[name]
	if top(pt).Name != root || w.consumed[name] {
		return nil, corrupt("필요한 부품이 없거나 중복 또는 잘못된 루트(%s): %s", root, name)
	}
	w.consumed[name] = true
	w.name = name
	var prefix func(*track.Node)
	prefix = func(n *track.Node) {
		if n.ID != "" {
			n.ID = name + "#" + n.ID
		}
		for _, k := range n.Kids {
			prefix(k)
		}
	}
	prefix(pt.root)
	for i := range pt.instructions {
		pt.instructions[i].ID = name + "#" + pt.instructions[i].ID
	}
	w.units = append(w.units, track.Claims(pt.root, skip)...)
	n := top(pt)
	w.selectBranches(n)
	return n, nil
}

func (r Reader) parse(ctx context.Context, file string, doc *model.Document) error {
	p, err := load(ctx, file, r.Limits.withDefaults())
	if err != nil {
		return err
	}
	if err := p.parseAll(ctx, doc.Ignored); err != nil {
		return err
	}
	w := walker{ctx: ctx, p: p, doc: doc, consumed: map[string]bool{}, reached: map[string]bool{}, alternates: map[*track.Node]*track.Node{}}
	w.coreProperties()
	main := ""
	for _, rel := range p.rels[""] {
		if rel.kind == "officeDocument" && !rel.external {
			main = rel.target
		}
	}
	root, err := w.open(main, "p:presentation")
	if err != nil {
		return err
	}
	w.walk(root, scope{loc: "document"})
	count, empty := 0, 0
	for _, list := range elements(root) {
		if list.Name != "p:sldIdLst" {
			continue
		}
		for _, id := range elements(list) {
			if id.Name != "p:sldId" {
				continue
			}
			rel := p.find(main, id.Attrs["r:id"])
			if rel.kind != "slide" || rel.external {
				return corrupt("잘못된 슬라이드 관계: %s", id.Attrs["r:id"])
			}
			count++
			before := len(doc.Blocks)
			if err := w.readSlide(count, rel.target); err != nil {
				return err
			}
			if len(doc.Blocks) == before {
				empty++
			}
		}
	}
	if empty > 0 && empty < count {
		doc.Ignored["empty_slide"] += empty
	}
	w.rest()
	for _, name := range p.names {
		for _, pi := range p.parts[name].instructions {
			var claims []track.Claim
			if strings.HasPrefix(pi.ID, name+"#") {
				claims = []track.Claim{{ID: pi.ID, Kind: track.Processing}}
			}
			track.AddGap(doc, "document", "unknown_element", pi.Value, claims...)
		}
	}
	if count == 0 || len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		track.AddGap(doc, "document", "empty", "읽을 글이 없음")
	}
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	doc.Trace = track.Tally(w.units, doc.Gaps, false)
	return ctx.Err()
}

func (p *pack) find(name, id string) relation {
	for _, r := range p.rels[name] {
		if r.id == id {
			return r
		}
	}
	return relation{}
}

func (w *walker) readSlide(num int, name string) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	n, err := w.open(name, "p:sld")
	if err != nil {
		return err
	}
	w.slide = fmt.Sprintf("slide[%d]", num)
	w.counts = map[string]*counter{}
	w.notes = counter{}
	start := len(w.doc.Blocks)
	s := scope{loc: w.slide, hidden: n.Attrs["show"] == "0" || n.Attrs["show"] == "false"}
	w.walk(n, s)
	for _, r := range w.p.rels[name] {
		if r.external {
			continue
		}
		switch r.kind {
		case "notesSlide":
			notes, err := w.open(r.target, "p:notes")
			if err != nil {
				return err
			}
			w.walk(notes, scope{loc: w.slide + "/notes", hidden: s.hidden, notes: true})
		case "comments":
			comments, err := w.open(r.target, "p:cmLst")
			if err != nil {
				return err
			}
			w.walk(comments, s)
		case "slideLayout", "slideMaster":
			if err := w.readLayout(r); err != nil {
				return err
			}
		}
	}
	// 제목이 맨 뒤에 있어도 앞의 본문과 표, 발표자 노트에 똑같이 적용한다.
	blocks := w.doc.Blocks[start:]
	var titles []string
	for _, b := range blocks {
		if b.Kind == "heading1" {
			titles = append(titles, b.Text)
		}
	}
	if len(titles) > 0 {
		title := strings.Join(titles, "\n")
		for i := range blocks {
			if blocks[i].Kind != "heading1" {
				blocks[i].Headings = []string{title}
			}
		}
	}
	return nil
}

// 실제 슬라이드가 쓰는 레이아웃과 그 마스터만 따라간다.
func (w *walker) readLayout(r relation) error {
	if w.consumed[r.target] {
		return nil
	}
	root := "p:sldLayout"
	if r.kind == "slideMaster" {
		root = "p:sldMaster"
	}
	n, err := w.open(r.target, root)
	if err != nil {
		return err
	}
	w.layout = true
	w.fixed = nil
	w.walk(n, scope{loc: "document"})
	w.layout = false
	if len(w.fixed) > 0 {
		w.reportText("document", "unsupported", w.fixed)
	}
	if r.kind == "slideLayout" {
		for _, m := range w.p.rels[r.target] {
			if !m.external && m.kind == "slideMaster" {
				if err := w.readLayout(m); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var formatKinds = set(`theme themeOverride thumbnail font tableStyles presProps viewProps printerSettings
 commentAuthors customXml customXmlProps tags slideLayout slideMaster notesMaster handoutMaster`)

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
	case kind == "oleObject" || kind == "package" || kind == "control" || kind == "audio" || kind == "video" || kind == "media":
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
					track.AddGap(w.doc, "document", "external_ref", r.target)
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
		kind := kinds[name]
		if pt := w.p.parts[name]; pt.root != nil {
			switch kind {
			case "slideLayout", "slideMaster", "notesMaster", "handoutMaster":
				texts = nonPlaceholderText(pt.root)
			default:
				texts = deepText(pt.root)
			}
		}
		if formatKinds[kind] && len(texts) == 0 {
			w.doc.Ignored["part:"+kind]++
			continue
		}
		track.AddGap(w.doc, "document", reasonFor(kind), name+"\n"+strings.Join(texts, "\n"))
	}
}

// 마스터는 실제로 쓰지 않는 레이아웃도 관계 목록에 넣는다.
// 안내 글은 제외하되 나머지 글자는 참조되지 않은 부품에도 남긴다.
func nonPlaceholderText(n *track.Node) (texts []string) {
	if n.Name == "p:sp" {
		if _, ph := nonVisual(n); ph != nil {
			return nil
		}
	}
	if track.IsText(n) {
		return []string{n.Text}
	}
	for _, k := range n.Kids {
		texts = append(texts, nonPlaceholderText(k)...)
	}
	return texts
}
