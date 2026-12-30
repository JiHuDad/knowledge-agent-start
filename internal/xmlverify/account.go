package xmlverify

import "kl/internal/model"

// Reported는 누락 행이 출처로 적은 원본 단위다.
func Reported(gaps []model.Gap) map[string]bool {
	m := map[string]bool{}
	for _, g := range gaps {
		for _, id := range g.Sources {
			m[id] = true
		}
	}
	return m
}

// Tally는 원본 단위 전체와 누락 출처로 처리 합계를 계산한다. debug가 참이면 단위마다의
// 결말도 낸다. Kind가 Element, Text, Attribute가 아닌 단위(PI)는 세지 않는다.
func Tally(units []Unit, gaps []model.Gap, debug bool) *model.Trace {
	reported := Reported(gaps)
	t := &model.Trace{}
	for _, u := range units {
		var c *model.Count
		switch u.Kind {
		case Element:
			c = &t.Elements
		case Text:
			c = &t.Texts
		case Attribute:
			c = &t.Attributes
		default:
			continue
		}
		c.Total++
		if reported[u.ID] {
			c.Reported++
		} else {
			c.Handled++
		}
		if debug {
			t.Units = append(t.Units, model.Unit{ID: u.ID, Reported: reported[u.ID]})
		}
	}
	return t
}
