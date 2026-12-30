package check

import "strings"

func first(n *node, tag string) *node {
	if n != nil {
		for _, k := range n.Kids {
			if k.Name == tag {
				return k
			}
		}
	}
	return nil
}

func choice(n *node) *node {
	if c := first(n, "mc:Choice"); c != nil {
		return c
	}
	return first(n, "mc:Fallback")
}

// 원본 Flow는 공백과 대체 표현을 모두 보존한다. 위치 및 표/문단 해석에는
// 선택한 요소만 보이도록 Kids를 투영한다. 표식은 원본 누락 순서에 필요하다.
func project(n *node) {
	if first(n, "mc:AlternateContent") == nil {
		for _, k := range n.Kids {
			project(k)
		}
		return
	}
	var visible []*node
	for _, k := range n.Kids {
		if k.Name == "mc:AlternateContent" {
			visible = append(visible, k)
			if branch := choice(k); branch != nil {
				project(branch)
				visible = append(visible, branch.Kids...)
				k.Kids = nil
			}
		} else {
			project(k)
			visible = append(visible, k)
		}
	}
	n.Kids = visible
}

var objects = words("a14:m m:oMath m:oMathPara a:videoFile a:audioFile p14:media p:oleObj c:chart dgm:relIds p:pic a:blip a:blipFill p:blipFill")

// 대체 표현에서만 나타나는 매체, 참조, 미지 요소와 글자는 무시할 수 없다.
func signature(n *node) (string, map[string]int) {
	bag := map[string]int{}
	var body strings.Builder
	var add func(*node)
	add = func(k *node) {
		switch {
		case k.Name == "":
			body.WriteString(k.Text)
			return
		case k.Name == "mc:AlternateContent" && len(k.Kids) == 0:
			return
		case k.Name == "a:br":
			body.WriteByte('\n')
		case objects[k.Name] || schema[k.Name].class == unknown:
			bag[k.Name]++
		}
		for key, v := range k.Attrs {
			if strings.HasPrefix(key, "r:") || key == "descr" || key == "action" || !declaration("", key) && !permitted(k.Name, key) {
				bag[key+"="+v]++
			}
		}
		for _, child := range k.Kids {
			add(child)
		}
	}
	for _, k := range n.Kids {
		add(k)
	}
	return body.String(), bag
}

func (s *section) alternatives(n *node, loc string) {
	s.fields(n, loc)
	branches := &node{Kids: n.Flow}
	selected := choice(branches)
	var text string
	var have map[string]int
	if selected != nil {
		text, have = signature(selected)
	}
	for _, b := range n.Flow {
		switch {
		case b == selected:
			s.fields(b, loc)
		case b.Name == "":
			if b.ID != "" {
				s.gap(loc, "unknown_element", b.Text, s.prefix+b.ID)
			}
		case b.Name != "mc:Choice" && b.Name != "mc:Fallback":
			s.strange(b, loc)
		default:
			other, need := signature(b)
			same := strings.Contains(text, other)
			for key, n := range need {
				if n > have[key] {
					same = false
					break
				}
			}
			if same {
				s.fields(b, loc)
				s.doc.Ignored[b.Name]++
			} else {
				s.unhandled(b, loc, "unsupported", "다른 대체 표현")
			}
		}
	}
}
