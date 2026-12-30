package pptx

import (
	"strings"

	"kl/internal/ingest/track"
)

func (w *walker) attributes(n *track.Node, loc string) {
	for _, key := range n.AttrOrder {
		if skip("", key) {
			continue
		}
		value := n.Attrs[key]
		if !allowed(n.Name, key) {
			track.AddGap(w.doc, loc, "unknown_element", "모르는 속성 "+key+"="+value, track.AttrClaim(n, key))
		}
		switch key {
		case "action":
			if strings.HasPrefix(strings.ToLower(value), "ppaction://macro") {
				track.AddGap(w.doc, loc, "macro", value, track.AttrClaim(n, key))
			}
			fallthrough
		case "name", "descr", "title", "tooltip", "progId", "tgtFrame":
			w.value(n.ID+"/@"+key, value)
		}
		if strings.HasPrefix(key, "r:") && n.Name != "p:sldId" && n.Name != "c:chart" && n.Name != "dgm:relIds" {
			if target := w.follow(n, key, loc); target != "" {
				w.consume(target)
			}
		}
	}
}

// references는 블록을 만들지 않는 갈래에서도 외부 관계와 사라진 대상을 확인한다.
func (w *walker) references(n *track.Node, loc string) {
	if n.Name == "c:chart" || n.Name == "dgm:relIds" {
		w.graphic(n, scope{loc: loc})
		return
	}
	for _, key := range n.AttrOrder {
		if strings.HasPrefix(key, "r:") {
			if target := w.follow(n, key, loc); target != "" {
				w.consume(target)
			}
		}
	}
	for _, k := range n.Kids {
		w.references(k, loc)
	}
}

func (w *walker) follow(n *track.Node, key, loc string) string {
	id := n.Attrs[key]
	if id == "" && n.Attrs["action"] != "" {
		return ""
	}
	r := w.p.find(w.name, id)
	claim := track.AttrClaim(n, key)
	switch {
	case r.id == "":
		track.AddGap(w.doc, loc, "attachment_missing", "없는 관계 "+id, claim)
	case r.external:
		w.reached[w.name+"\x00"+id] = true
		track.AddGap(w.doc, loc, "external_ref", r.target, elementClaim(n))
	case w.p.parts[r.target] == nil:
		track.AddGap(w.doc, loc, "attachment_missing", "없는 부품 "+r.target, claim)
	case n.Name == "a:hlinkClick" || n.Name == "a:hlinkHover" || n.Name == "a:hlinkMouseOver":
		w.value(claim.ID, id)
		w.value(r.source, r.raw)
	default:
		switch reasonFor(r.kind) {
		case "chart", "diagram", "image", "embedded_object":
			return r.target
		}
	}
	return ""
}

func (w *walker) graphic(n *track.Node, s scope) {
	kind := "chart"
	if n.Name == "dgm:relIds" {
		kind = "diagram"
	}
	var texts []string
	for _, key := range n.AttrOrder {
		if !strings.HasPrefix(key, "r:") {
			continue
		}
		if target := w.follow(n, key, s.loc); target != "" {
			texts = append(texts, w.consume(target)...)
		}
	}
	track.AddGap(w.doc, s.loc, kind, strings.Join(texts, "\n"), elementClaim(n))
	w.inside(n, s)
}

// 매체 부품의 부속물만 따라간다. 순환 관계나 역참조로 슬라이드를 소비하지 않는다.
func (w *walker) consume(name string) (texts []string) {
	pt := w.p.parts[name]
	if pt == nil {
		return nil
	}
	if pt.root != nil {
		texts = deepText(pt.root)
	}
	if w.consumed[name] {
		return texts
	}
	w.consumed[name] = true
	for _, r := range w.p.rels[name] {
		if r.external || w.consumed[r.target] {
			continue
		}
		switch r.kind {
		case "image", "chartStyle", "chartColorStyle", "diagramDrawing", "package", "audio", "video", "media":
			texts = append(texts, w.consume(r.target)...)
		}
	}
	return texts
}

// 애니메이션과 전환은 표시 설정만 무시한다.
func (w *walker) ignoredContent(n *track.Node, loc string) {
	w.attributes(n, loc)
	for _, k := range n.Kids {
		switch {
		case track.IsText(k) && n.Name != "p:attrName":
			track.AddGap(w.doc, loc, "unsupported", k.Text, track.TextClaim(k))
		case effects[k.Name]:
			w.ignoredContent(k, loc)
		case k.Name != "":
			w.walk(k, scope{loc: loc})
		}
	}
}
