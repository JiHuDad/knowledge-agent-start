package check

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

type edge struct {
	kind, target, raw, source string
	external, reported        bool
}

type audit struct {
	ctx      context.Context
	doc      model.Document
	files    map[string]*part
	order    []*part
	outgoing map[string][]*edge
	byID     map[string]map[string]*edge
	units    []xmlverify.Unit
}

func (d *audit) index() error {
	types := d.files["[Content_Types].xml"]
	if types.root() == nil || types.root().Name != "Types" {
		return invalid("[Content_Types].xml 손상 또는 없음")
	}
	types.used = true
	for _, n := range types.root().Kids {
		value := n.Attrs["ContentType"]
		for _, s := range []string{"vbaproject", "vbadata", "macroenabled"} {
			if strings.Contains(strings.ToLower(value), s) {
				return deny("macro", "매크로 콘텐츠 형식: %s", value)
			}
		}
	}
	d.outgoing = map[string][]*edge{}
	d.byID = map[string]map[string]*edge{}
	for _, p := range d.order {
		dir, base := path.Split(p.name)
		folder, ok := strings.CutSuffix(dir, "_rels/")
		file, rels := strings.CutSuffix(base, ".rels")
		if !ok || !rels {
			continue
		}
		p.used = true
		if p.root() == nil || p.root().Name != "Relationships" {
			return invalid("잘못된 관계 부품: %s", p.name)
		}
		owner := folder + file
		if d.byID[owner] == nil {
			d.byID[owner] = map[string]*edge{}
		}
		for _, n := range p.root().Kids {
			if n.Name != "Relationship" {
				continue
			}
			id := n.Attrs["Id"]
			if id == "" || d.byID[owner][id] != nil {
				return invalid("관계 ID가 없거나 중복: %s", p.name)
			}
			e := &edge{kind: path.Base(n.Attrs["Type"]), raw: n.Attrs["Target"], source: p.name + "#" + n.ID + "/@Target", external: strings.EqualFold(n.Attrs["TargetMode"], "External")}
			if strings.EqualFold(e.kind, "vbaProject") {
				return deny("macro", "매크로 관계: %s", p.name)
			}
			e.target = e.raw
			if !e.external {
				t, _, _ := strings.Cut(e.raw, "#")
				parent := path.Dir(owner)
				if strings.HasPrefix(t, "/") {
					parent = ""
				}
				e.target = path.Clean(path.Join(parent, strings.TrimPrefix(t, "/")))
				if strings.ContainsAny(t, ":\\\x00") || strings.HasPrefix(t, "//") || e.target == ".." || strings.HasPrefix(e.target, "../") {
					return deny("unsupported", "패키지 밖을 가리키는 관계: %q", e.raw)
				}
			}
			d.byID[owner][id] = e
			d.outgoing[owner] = append(d.outgoing[owner], e)
		}
	}
	return nil
}

func (d *audit) value(id, v string) {
	d.doc.SourceValues = append(d.doc.SourceValues, model.SourceValue{Source: id, Value: v})
}

func (d *audit) properties(n *node, key string) {
	if name := n.Attrs["name"]; name != "" {
		key += "[" + name + "]"
	}
	for _, k := range n.Kids {
		if k.Name != "" {
			d.properties(k, key+"/"+k.Name)
			continue
		}
		d.value(key, k.Text)
		if strings.HasSuffix(n.Name, "/elements/1.1/:title") {
			d.doc.Title = k.Text
		}
	}
}

func (d *audit) derive(file string, l Limits) error {
	if err := d.load(file, l); err != nil {
		return err
	}
	for _, p := range d.order {
		if path.Dir(p.name) == "docProps" && p.tree != nil {
			p.used = true
			d.properties(p.root(), p.name)
		}
	}
	main := ""
	for _, e := range d.outgoing[""] {
		if !e.external && e.kind == "officeDocument" {
			main = e.target
		}
	}
	root, err := d.inspect(main, "p:presentation", nil, false)
	if err != nil {
		return err
	}
	slides, blank := 0, 0
	for _, list := range root.Kids {
		if list.Name != "p:sldIdLst" {
			continue
		}
		for _, item := range list.Kids {
			if item.Name != "p:sldId" {
				continue
			}
			id := item.Attrs["r:id"]
			e := d.byID[main][id]
			if e == nil || e.external || e.kind != "slide" {
				return invalid("잘못된 슬라이드 관계: %s", id)
			}
			slides++
			start := len(d.doc.Blocks)
			if err := d.page(e.target, slides); err != nil {
				return err
			}
			if start == len(d.doc.Blocks) {
				blank++
			}
		}
	}
	if blank != 0 && blank < slides {
		d.doc.Ignored["empty_slide"] = blank
	}
	d.remaining()
	if slides == 0 || len(d.doc.Blocks)+len(d.doc.Gaps) == 0 {
		d.gap("document", "empty", "읽을 글이 없음")
	}
	d.doc.Status = "ok"
	if len(d.doc.Gaps) != 0 {
		d.doc.Status = "partial"
	}
	d.doc.Trace = xmlverify.Tally(d.units, d.doc.Gaps, false)
	return nil
}

type page struct {
	loc     string
	numbers map[string]int
	titles  []string
}

func (d *audit) page(name string, number int) error {
	pg := &page{loc: fmt.Sprintf("slide[%d]", number), numbers: map[string]int{}}
	begin := len(d.doc.Blocks)
	root, err := d.inspect(name, "p:sld", pg, false)
	if err != nil {
		return err
	}
	hidden := hiddenSlide(root)
	for _, e := range d.outgoing[name] {
		if e.external {
			continue
		}
		switch e.kind {
		case "notesSlide":
			_, err = d.inspect(e.target, "p:notes", pg, hidden)
		case "comments":
			_, err = d.inspect(e.target, "p:cmLst", pg, hidden)
		case "slideLayout", "slideMaster":
			err = d.template(e, pg)
		}
		if err != nil {
			return err
		}
	}
	if len(pg.titles) > 0 {
		heading := strings.Join(pg.titles, "\n")
		for i := begin; i < len(d.doc.Blocks); i++ {
			b := &d.doc.Blocks[i]
			if b.Kind != "heading1" {
				b.Headings = []string{heading}
			}
		}
	}
	return nil
}

func (d *audit) template(e *edge, pg *page) error {
	if p := d.files[e.target]; p != nil && p.used {
		return nil
	}
	if e.kind == "slideMaster" {
		_, err := d.inspect(e.target, "p:sldMaster", pg, false)
		return err
	}
	if _, err := d.inspect(e.target, "p:sldLayout", pg, false); err != nil {
		return err
	}
	for _, master := range d.outgoing[e.target] {
		if master.kind == "slideMaster" && !master.external {
			if err := d.template(master, pg); err != nil {
				return err
			}
		}
	}
	return nil
}

var optional = words("font theme themeOverride tableStyles thumbnail presProps viewProps printerSettings commentAuthors customXml customXmlProps tags notesMaster handoutMaster slideMaster slideLayout")
var templates = words("notesMaster handoutMaster slideMaster slideLayout")

func medium(kind string) string {
	switch kind {
	case "chartEx", "chart":
		return "chart"
	case "image":
		return "image"
	case "control", "audio", "video", "media", "oleObject", "package":
		return "embedded_object"
	}
	if strings.HasPrefix(kind, "diagram") {
		return "diagram"
	}
	return "unsupported"
}

func collect(n *node, skipHints bool, out *[]string) {
	if n.Name == "" {
		*out = append(*out, n.Text)
		return
	}
	if skipHints && n.Name == "p:sp" {
		if _, ph := shapeInfo(n); ph != nil {
			return
		}
	}
	for _, k := range n.Kids {
		collect(k, skipHints, out)
	}
}

func (d *audit) remaining() {
	kinds := map[string]string{}
	for _, owner := range slices.Sorted(maps.Keys(d.outgoing)) {
		for _, e := range d.outgoing[owner] {
			if e.external {
				if !e.reported {
					d.gap("document", "external_ref", e.raw)
				}
			} else if kinds[e.target] == "" {
				kinds[e.target] = e.kind
			}
		}
	}
	for _, p := range d.order {
		if p.used {
			continue
		}
		kind := kinds[p.name]
		var lines []string
		if p.tree != nil {
			collect(p.root(), templates[kind], &lines)
		}
		if optional[kind] && len(lines) == 0 {
			d.doc.Ignored["part:"+kind]++
		} else {
			d.gap("document", medium(kind), p.name+"\n"+strings.Join(lines, "\n"))
		}
	}
	for _, p := range d.order {
		if p.tree == nil {
			continue
		}
		for _, pi := range p.tree.Instructions {
			var ids []string
			if p.tracked {
				ids = []string{p.name + "#" + pi.ID}
			}
			d.gap("document", "unknown_element", pi.Value, ids...)
		}
	}
}
