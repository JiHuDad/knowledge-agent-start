package confluence

import (
	"bytes"
	"encoding/xml"
	"io"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

// positions는 요소 처리 경로를 모두 거치는 입력이다. 자기 닫힘 태그는 쓰지 않아야
// 모든 시작 태그 바로 뒤에 요소를 끼워 넣을 수 있다.
var positions = map[string]string{
	"본문": `<h1>H</h1><div><p>a<strong>b</strong><br></br>c</p></div><hr></hr><pre>x<em>y</em><br></br></pre>` +
		`<ul><li>i<ol><li><p>j</p></li></ol></li></ul><blockquote><p>q</p></blockquote>` +
		`<p><a href="page">r</a><a href="https://example.invalid/">s</a></p>`,
	"표": `<table><colgroup><col></col></colgroup><col></col><thead><tr><th>h</th></tr></thead>` +
		`<tbody><tr><td><p>c</p></td><td><table><tr><td>n</td></tr></table></td></tr></tbody></table>`,
	"링크": `<p><ac:link><ri:page ri:content-title="P"></ri:page></ac:link>` +
		`<ac:link><ri:blog-post ri:content-title="B"></ri:blog-post><ac:link-body><em>l</em></ac:link-body></ac:link>` +
		`<ac:link><ri:page></ri:page></ac:link>` +
		`<ac:link><ri:url ri:value="u"></ri:url></ac:link><ac:link><ri:user ri:userkey="k"></ri:user></ac:link>` +
		`<ac:link><ri:space ri:space-key="s"></ri:space></ac:link>` +
		`<ac:link><ri:content-entity ri:content-id="1"></ri:content-entity></ac:link>` +
		`<ac:link><ri:shortcut ri:key="k"></ri:shortcut><ac:plain-text-link-body>t</ac:plain-text-link-body></ac:link>` +
		`<ac:link><ri:attachment ri:filename="f"></ri:attachment></ac:link>` +
		`<ac:link><ri:attachment ri:filename="f"><ri:page ri:content-title="P"></ri:page></ri:attachment></ac:link>` +
		`<ac:link><ri:attachment ri:filename="f"><ri:blog-post ri:content-title="B"></ri:blog-post></ri:attachment></ac:link>` +
		`<ac:link><ri:attachment ri:filename="f"><ri:content-entity ri:content-id="1"></ri:content-entity></ri:attachment></ac:link></p>`,
	"그림": `<p>a<ac:image><ri:attachment ri:filename="f"></ri:attachment><ac:caption><p>c<em>d</em><br></br></p></ac:caption></ac:image>` +
		`<ac:image><ri:url ri:value="u"></ri:url></ac:image>` +
		`<ac:image><ri:attachment ri:filename="f"><ri:page ri:content-title="P"></ri:page></ri:attachment></ac:image>` +
		`<img src="x"></img></p>`,
	"그림 설명의 링크": `<ac:image><ac:caption><p><ac:link><ri:page ri:content-title="P"></ri:page></ac:link></p></ac:caption></ac:image>`,
	"매크로": `<ac:structured-macro ac:name="info"><ac:parameter ac:name="a">v<em>w</em><br></br></ac:parameter>` +
		`<ac:parameter ac:name="b"><ac:link><ri:page ri:content-title="P"></ri:page></ac:link></ac:parameter>` +
		`<ac:parameter ac:name="c"><ri:url ri:value="u"></ri:url><ri:user ri:userkey="k"></ri:user>` +
		`<ri:space ri:space-key="s"></ri:space><ri:blog-post ri:content-title="B"></ri:blog-post>` +
		`<ri:content-entity ri:content-id="1"></ri:content-entity><ri:shortcut ri:key="k"></ri:shortcut></ac:parameter>` +
		`<ac:parameter ac:name="d"><ri:attachment ri:filename="f"><ri:page ri:content-title="P"></ri:page></ri:attachment></ac:parameter>` +
		`<ac:rich-text-body><p>B</p></ac:rich-text-body></ac:structured-macro>` +
		`<ac:macro ac:name="code"><ac:plain-text-body>k<em>l</em></ac:plain-text-body></ac:macro>`,
	"통째 보고": `<p>a<del>d<em>e</em></del><math><mi>x</mi></math><ac:emoticon></ac:emoticon><x-old><x-in>o</x-in></x-old></p>`,
}

// startTags는 모든 시작 태그 바로 뒤의 바이트 위치와 요소 이름을 낸다.
func startTags(t *testing.T, body string) (offsets []int, names []string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(body))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return offsets, names
		}
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := tok.(xml.StartElement); ok {
			offsets = append(offsets, int(dec.InputOffset()))
			names = append(names, qualified(s.Name))
		}
	}
}

// gapKeys는 withLoc이 거짓이면 이유만 낸다.
func gapKeys(d model.Document, withLoc bool) (keys []string) {
	for _, g := range d.Gaps {
		if !withLoc {
			g.Loc = ""
		}
		keys = append(keys, g.Loc+" "+g.Reason)
	}
	slices.Sort(keys)
	return keys
}

func details(d model.Document) string {
	var b bytes.Buffer
	for _, g := range d.Gaps {
		b.WriteString(g.Detail + "\n")
	}
	return b.String()
}

// 모든 요소 안에 모르는 요소를 하나씩 넣는다. 넣은 요소는 누락에 정확히 한 번 이름이
// 남아야 하고, 기존 누락은 그대로여야 하며, 대사 실패가 없어야 한다.
func TestUnknownElementAtEveryPosition(t *testing.T) {
	for label, body := range positions {
		base := readString(t, Reader{}, body)
		if strings.Contains(details(base), "대사:") {
			t.Fatalf("%s 원본 대사 실패:\n%s", label, details(base))
		}
		offsets, names := startTags(t, body)
		for i, at := range offsets {
			for _, inner := range []string{"", "MARK"} {
				d := readString(t, Reader{}, body[:at]+"<x-new>"+inner+"</x-new>"+body[at:])
				where := label + " " + names[i] + "#" + inner
				all := details(d)
				if d.Status != "partial" || strings.Contains(all, "대사:") {
					t.Errorf("%s: %s\n%s", where, d.Status, all)
				}
				if n := strings.Count(all, "x-new"); n != 1 {
					t.Errorf("%s: x-new 보고 %d회\n%s", where, n, all)
				}
				if inner != "" && !strings.Contains(all, inner) {
					t.Errorf("%s: 글자 사라짐\n%s", where, all)
				}
				// 기존 누락은 남고, 늘어난 것은 많아야 unknown_element 하나다.
				// 문단 앞에 내용이 생긴 li는 문단 번호를 하나 더 쓰므로 뒤 위치가 밀린다.
				withLoc := names[i] != "li"
				added := gapKeys(d, withLoc)
				for _, k := range gapKeys(base, withLoc) {
					j := slices.Index(added, k)
					if j < 0 {
						t.Errorf("%s: 누락 사라짐 %s", where, k)
						continue
					}
					added = slices.Delete(added, j, j+1)
				}
				if len(added) > 1 || len(added) == 1 && !strings.HasSuffix(added[0], " unknown_element") {
					t.Errorf("%s: 더해진 누락 %q", where, added)
				}
				// 비어 있어야 하는 br는 내용이 생기면 통째로 누락이 되어 글자가 달라진다.
				sameBlock := func(a, b model.Block) bool { return same(a, b) && (!withLoc || a.Loc == b.Loc) }
				if names[i] != "br" && !slices.EqualFunc(base.Blocks, d.Blocks, sameBlock) {
					t.Errorf("%s: 블록 변화 %+v → %+v", where, base.Blocks, d.Blocks)
				}
			}
		}
	}
}

// 대상이 둘인 링크는 첫 대상을 쓰고 나머지를 보고한다.
func TestSecondLinkTargetReported(t *testing.T) {
	check(t, []expect{
		{name: "페이지 뒤 URL",
			body:   `<ac:link><ri:page ri:content-title="A"/><ri:url ri:value="u"/></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph A"},
			gaps:   []string{"body/p[1] unknown_element"}},
	})
}
