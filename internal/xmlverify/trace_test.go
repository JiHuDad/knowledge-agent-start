package xmlverify

import (
	"slices"
	"testing"
)

func TestUnitsDistinguishRepeats(t *testing.T) {
	root, err := Parse([]byte(`<p k="v">A<b/>A</p><p k="v">A</p>`))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, u := range Units(root, func(string, string) bool { return false }) {
		ids = append(ids, u.ID)
	}
	want := []string{"/p[1]", "/p[1]/@k", "/p[1]/text()[1]", "/p[1]/b[1]", "/p[1]/text()[2]",
		"/p[2]", "/p[2]/@k", "/p[2]/text()[1]"}
	if !slices.Equal(ids, want) {
		t.Errorf("%q", ids)
	}
	if _, err := Parse([]byte(`<p>`)); err == nil {
		t.Error("닫히지 않은 요소 허용")
	}
}

// 같은 글자 두 개는 두 번 나와야 한다.
func TestMissing(t *testing.T) {
	noText, noAttr := Missing("x: MARK k=v", []string{"MARK", "MARK"}, []string{"v", "w"})
	if !slices.Equal(noText, []int{1}) || !slices.Equal(noAttr, []int{1}) {
		t.Error(noText, noAttr)
	}
}
