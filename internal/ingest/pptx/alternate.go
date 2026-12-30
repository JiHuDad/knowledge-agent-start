package pptx

import (
	"strings"

	"kl/internal/ingest/track"
)

// 선택한 갈래를 부모의 자식 순서에 끼워 넣는다. 원래 갈래는 비교용으로 보관한다.
// 이 방식으로 도형, 표, 글머리표, 문단 안 어디에서나 같은 선택이 적용된다.
func (w *walker) selectBranches(n *track.Node) {
	kids := n.Kids
	n.Kids = nil
	for _, k := range kids {
		n.Kids = append(n.Kids, k)
		if k.Name != "mc:AlternateContent" {
			if len(k.Kids) > 0 {
				w.selectBranches(k)
			}
			continue
		}
		chosen := child(k, "mc:Choice")
		if chosen == nil {
			chosen = child(k, "mc:Fallback")
		}
		if chosen != nil {
			original := *k
			w.alternates[k] = &original
			k.Kids = nil
			w.selectBranches(chosen)
			n.Kids = append(n.Kids, chosen.Kids...)
		}
	}
}

func (w *walker) alternate(n *track.Node, loc string) {
	w.attributes(n, loc)
	if original := w.alternates[n]; original != nil {
		n = original
	}
	selected := child(n, "mc:Choice")
	if selected == nil {
		selected = child(n, "mc:Fallback")
	}
	for _, k := range n.Kids {
		switch {
		case k == selected:
			w.attributes(k, loc)
		case k.Name == "mc:Fallback" || k.Name == "mc:Choice":
			if selected != nil && covers(selected, k) {
				w.attributes(k, loc)
				w.doc.Ignored[k.Name]++
			} else {
				track.AddGap(w.doc, loc, "unsupported", "다른 대체 표현", track.Deep(k, skip)...)
				w.references(k, loc)
			}
		case track.IsText(k):
			track.AddGap(w.doc, loc, "unknown_element", k.Text, track.TextClaim(k))
		case k.Name != "":
			w.unknown(k, loc)
		}
	}
}

// 같은 글자를 여러 run으로 나눠도 낱말 사이의 공백과 그림·관계의 개수는 보존한다.
func features(branch *track.Node) (string, map[string]int) {
	var b strings.Builder
	counts := map[string]int{}
	var visit func(*track.Node)
	visit = func(n *track.Node) {
		if n.Name == "" {
			if track.IsText(n) {
				b.WriteString(n.Text)
			}
			return
		}
		if n.Name == "mc:AlternateContent" && len(n.Kids) == 0 {
			return
		}
		switch n.Name {
		case "p:pic", "a:blip", "a:blipFill", "p:blipFill", "c:chart", "dgm:relIds", "p:oleObj", "a:audioFile", "a:videoFile", "p14:media", "m:oMath", "m:oMathPara", "a14:m":
			counts[n.Name]++
		case "a:br":
			b.WriteByte('\n')
		default:
			if !known(n.Name) {
				counts["unknown "+n.Name]++
			}
		}
		for _, key := range n.AttrOrder {
			if strings.HasPrefix(key, "r:") || key == "action" || key == "descr" || !skip("", key) && !allowed(n.Name, key) {
				counts[key+"="+n.Attrs[key]]++
			}
		}
		for _, k := range n.Kids {
			visit(k)
		}
	}
	for _, k := range branch.Kids {
		visit(k)
	}
	return b.String(), counts
}

func covers(selected, other *track.Node) bool {
	text, have := features(selected)
	extra, need := features(other)
	if extra != "" && !strings.Contains(text, extra) {
		return false
	}
	for key, n := range need {
		if have[key] < n {
			return false
		}
	}
	return true
}
