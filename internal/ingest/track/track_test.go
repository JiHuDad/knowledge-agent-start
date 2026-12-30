package track_test

import (
	"context"
	"encoding/xml"
	"errors"
	"slices"
	"strings"
	"testing"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

func parse(t *testing.T, s string, o track.Options) (*track.Node, []track.Instruction, map[string]int) {
	t.Helper()
	ignored := map[string]int{}
	root, instructions, err := track.Parse(context.Background(), []byte(s), ignored, o)
	if err != nil {
		t.Fatal(err)
	}
	return root, instructions, ignored
}

func ids(claims []track.Claim) (out []string) {
	for _, c := range claims {
		out = append(out, c.ID)
	}
	return out
}

func TestElementTracking(t *testing.T) {
	root, instructions, ignored := parse(t, `<?xml version="1.0"?><p k="v" skip="s">A<b/> <!--c-->A<?pi x?></p><p/>`, track.Options{})
	skip := func(_, key string) bool { return key == "skip" }
	units := track.Claims(root, skip)
	want := []string{"/p[1]", "/p[1]/@k", "/p[1]/text()[1]", "/p[1]/b[1]", "/p[1]/text()[2]", "/p[2]"}
	if !slices.Equal(ids(units), want) {
		t.Errorf("%q", ids(units))
	}
	if ignored["#comment"] != 1 || len(instructions) != 1 || instructions[0].ID != "/p[1]/processing-instruction()[1]" ||
		instructions[0].Value != "<?pi x?>" {
		t.Errorf("%v %+v", ignored, instructions)
	}
	p := root.Kids[0]
	if got := ids(track.Self(p, skip)); !slices.Equal(got, []string{"/p[1]", "/p[1]/@k", "/p[1]/text()[1]", "/p[1]/text()[2]"}) {
		t.Errorf("%q", got)
	}

	// 블록에 쓴 속성과 누락에 연결한 속성은 남은 속성이 아니다.
	doc := model.Document{}
	p.Use("k")
	var left []string
	track.Sweep(root, "body", nil, doc.Gaps, func(_ *track.Node, loc, shown string, c []track.Claim) {
		left = append(left, loc+" "+shown)
	})
	if !slices.Equal(left, []string{"body skip=s"}) || p.Loc != "body" {
		t.Errorf("%q %q", left, p.Loc)
	}

	track.AddGap(&doc, "body", "unsupported", "A", units[2], units[4], units[1], units[1])
	g := doc.Gaps[0]
	// 같은 글자 두 개는 두 번 남는다.
	if g.Detail != "A {A} {k=v}" || !slices.Equal(g.Sources, []string{"/p[1]/text()[1]", "/p[1]/text()[2]", "/p[1]/@k"}) {
		t.Errorf("%+v", g)
	}
	tally := track.Tally(units, doc.Gaps, true)
	if tally.Elements != (model.Count{Total: 3, Handled: 3}) || tally.Texts != (model.Count{Total: 2, Reported: 2}) ||
		tally.Attributes != (model.Count{Total: 1, Reported: 1}) || len(tally.Units) != 6 {
		t.Errorf("%+v", tally)
	}
}

func TestValuesPreserved(t *testing.T) {
	root, _, _ := parse(t, `<r xmlns="urn:example" z="  앞 " a="뒤  "><v> C:\폴더 이름\&lt;&amp;&#9;<i>x</i> </v><e k=""/><v/></r>`, track.Options{
		Name: func(n xml.Name) string { return n.Local }})
	got := track.Values(root, func(name string) bool { return name == "v" })
	want := []model.SourceValue{
		{Source: "/r[1]/@z", Value: "  앞 "},
		{Source: "/r[1]/@a", Value: "뒤  "},
		{Source: "/r[1]/v[1]", Value: " C:\\폴더 이름\\<&\tx "},
		{Source: "/r[1]/e[1]/@k", Value: ""},
		{Source: "/r[1]/v[2]", Value: ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%#v", got)
	}
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{`<p>`, `</p>`, `<p a="1" a="2"/>`, `<p>&nbsp;</p>`, "<p>\xff</p>"} {
		if _, _, err := track.Parse(context.Background(), []byte(s), map[string]int{}, track.Options{}); err == nil {
			t.Errorf("%q: 통과", s)
		}
	}
	for s, want := range map[string]error{`<!DOCTYPE x><p/>`: track.ErrDirective, `<a><b><c/></b></a>`: track.ErrDepth} {
		if _, _, err := track.Parse(context.Background(), []byte(s), map[string]int{}, track.Options{MaxDepth: 2}); !errors.Is(err, want) {
			t.Errorf("%q: %v", s, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := track.Parse(ctx, []byte(`<p/>`), map[string]int{}, track.Options{}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestEmptyAndLarge(t *testing.T) {
	root, _, _ := parse(t, "", track.Options{})
	if len(track.Claims(root, nil)) != 0 {
		t.Error("빈 문서")
	}
	const n = 20000
	root, _, _ = parse(t, strings.Repeat("<p> 긴 글 </p>", n), track.Options{})
	tally := track.Tally(track.Claims(root, nil), nil, false)
	if tally.Elements.Handled != n || tally.Texts.Handled != n || root.Kids[n-1].ID != "/p[20000]" {
		t.Errorf("%+v", tally)
	}
}
