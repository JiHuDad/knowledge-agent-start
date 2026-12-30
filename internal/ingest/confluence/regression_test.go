package confluence

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

// summary는 블록을 "loc kind 글자", 누락을 "loc reason"으로 줄인다.
func summary(d model.Document) (blocks, gaps []string) {
	for _, b := range d.Blocks {
		blocks = append(blocks, b.Loc+" "+b.Kind+" "+b.Text)
	}
	for _, g := range d.Gaps {
		gaps = append(gaps, g.Loc+" "+g.Reason)
	}
	return blocks, gaps
}

type expect struct {
	name, body, status string
	blocks, gaps       []string
	ignored            map[string]int
}

func check(t *testing.T, cases []expect) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := readString(t, Reader{}, c.body)
			blocks, gaps := summary(d)
			if c.ignored == nil {
				c.ignored = map[string]int{}
			}
			if d.Status != c.status || !slices.Equal(blocks, c.blocks) || !slices.Equal(gaps, c.gaps) ||
				!reflect.DeepEqual(d.Ignored, c.ignored) {
				t.Errorf("%s %q %q %v\n기대 %s %q %q %v", d.Status, blocks, gaps, d.Ignored,
					c.status, c.blocks, c.gaps, c.ignored)
			}
		})
	}
}

// T102 인수 차단 근거의 독립 사례. 기대값은 QA 보고서와 설계 계약 4절에서 왔다.
func TestT102Independent(t *testing.T) {
	check(t, []expect{
		{name: "1 그림과 하위 목록",
			body:   `<ul><li><ac:image><ri:attachment ri:filename="absent"/></ac:image><ul><li>B</li></ul></li></ul>`,
			status: "partial",
			blocks: []string{"body/p[2] list_item B"},
			gaps:   []string{"body/p[1] image", "body/p[1] attachment_missing"}},
		{name: "2 첨부 링크와 하위 목록",
			body:   `<ul><li><ac:link><ri:attachment ri:filename="absent"/></ac:link><ul><li>B</li></ul></li></ul><p>C</p>`,
			status: "partial",
			blocks: []string{"body/p[1] list_item absent", "body/p[2] list_item B", "body/p[3] paragraph C"},
			gaps:   []string{"body/p[1] attachment_missing"}},
		{name: "3 셀 안 빈 문단",
			body:    `<table><tr><td><p>A</p><p/><p>B</p></td></tr></table>`,
			status:  "ok",
			blocks:  []string{"body/tbl[1]/r[1]/c[1] table_cell A\nB"},
			ignored: map[string]int{"p": 1}},
		{name: "4 매크로 인자 안 미지 요소",
			body:   `<p>A</p><ac:structured-macro ac:name="info"><ac:parameter ac:name="q"><x-new/></ac:parameter><ac:rich-text-body><p>B</p></ac:rich-text-body></ac:structured-macro>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph A", "body/macro[1]/p[1] paragraph B"},
			gaps:   []string{"body/macro[1] unknown_element"}},
		{name: "5 중복 XML 속성",
			body:   `<table><tr><td colspan="2" colspan="3">A</td><td>B</td></tr></table>`,
			status: "failed",
			gaps:   []string{"document corrupt"}},
	})
}

func TestT102CorruptMetadataBytes(t *testing.T) {
	base := filepath.Join(t.TempDir(), "x")
	write(t, base+".xhtml", "<p>M</p>")
	write(t, base+".meta.json", "{\"id\":\"1\",\"title\":\"\xff\",\"version\":1}")
	d, err := Reader{}.Read(context.Background(), model.SourceRef{}, base+".xhtml")
	if err != nil {
		t.Fatal(err)
	}
	blocks, gaps := summary(d)
	if d.Status != "partial" || !slices.Equal(blocks, []string{"body/p[1] paragraph M"}) ||
		!slices.Equal(gaps, []string{"document corrupt"}) {
		t.Errorf("%s %q %q", d.Status, blocks, gaps)
	}
}

func TestT102TextInsideBreak(t *testing.T) {
	d := readString(t, Reader{}, `<pre>A<br>LOST</br>B</pre>`)
	blocks, gaps := summary(d)
	if d.Status != "partial" || !slices.Equal(blocks, []string{"body/p[1] code A\nB"}) ||
		!slices.Equal(gaps, []string{"body/p[1] unknown_element"}) || !strings.Contains(d.Gaps[0].Detail, "LOST") {
		t.Errorf("%s %q %+v", d.Status, blocks, d.Gaps)
	}
	check(t, []expect{{name: "정상 줄바꿈", body: "<pre>A<br/>B<br></br>C</pre>", status: "ok",
		blocks: []string{"body/p[1] code A\nB\nC"}}})
}

// 고친 경로 주변: 번호가 밀리거나 요소가 조용히 사라지지 않아야 한다.
func TestT102Neighbors(t *testing.T) {
	check(t, []expect{
		{name: "그림 뒤 글자와 하위 목록",
			body:   `<ul><li><ac:image/>a<ul><li>b</li></ul></li></ul>`,
			status: "partial",
			blocks: []string{"body/p[1] list_item a", "body/p[2] list_item b"},
			gaps:   []string{"body/p[1] image"}},
		{name: "항목 안 div 문단",
			body:   `<ul><li><div><p>a</p></div></li></ul>`,
			status: "ok",
			blocks: []string{"body/p[1] list_item a"}},
		{name: "문단 밖 첨부 링크",
			body:   `<ac:link><ri:attachment ri:filename="absent"/></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph absent"},
			gaps:   []string{"body/p[1] attachment_missing"}},
		{name: "매크로 인자의 페이지 참조",
			body:   `<ac:structured-macro ac:name="info"><ac:parameter ac:name="page"><ac:link><ri:page ri:content-title="T"/></ac:link></ac:parameter><ac:rich-text-body><p>B</p></ac:rich-text-body></ac:structured-macro>`,
			status: "partial",
			blocks: []string{"body/macro[1]/p[1] paragraph B"},
			gaps:   []string{"body/macro[1] external_ref"}},
		{name: "br와 colgroup 안 미지 요소",
			body:   `<p>a<br><x-new/></br></p><table><colgroup><x-new/></colgroup><tr><td>c</td></tr></table>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph a", "body/tbl[1]/r[1]/c[1] table_cell c"},
			gaps:   []string{"body/p[1] unknown_element", "body/tbl[1] unknown_element"}},
	})
}

func TestNorm(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"가", "\u1100\u1161", true},
		{"x\ry", "x\ny", true},
		{"x\r\ny", "x\ny", true},
		{"a  \t b", "a b", true},
		{" x", "x", false},
		{"x ", "x", false},
		{"x\n\ny", "x\ny", false},
	} {
		if got := norm(c.a) == norm(c.b); got != c.same {
			t.Errorf("%q, %q: %v", c.a, c.b, got)
		}
	}
}

// T104: 참조 요소 안의 예상 밖 요소는 unknown_element로 보고한다.
func TestT104InsidePage(t *testing.T) {
	check(t, []expect{
		{name: "링크",
			body:   `<p>a<ac:link><ri:page ri:content-title="T"><x-new/></ri:page></ac:link></p>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph aT"},
			gaps:   []string{"body/p[1] unknown_element"}},
		{name: "글자가 든 요소는 한 번만",
			body:   `<ac:link><ri:page ri:content-title="T"><x-new>z</x-new></ri:page></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph T"},
			gaps:   []string{"body/p[1] unknown_element"}},
		{name: "매크로 인자의 글자 꾸밈 요소",
			body:   `<ac:structured-macro ac:name="info"><ac:parameter ac:name="q"><ri:page ri:content-title="T"><span/></ri:page></ac:parameter><ac:rich-text-body><p>B</p></ac:rich-text-body></ac:structured-macro>`,
			status: "partial",
			blocks: []string{"body/macro[1]/p[1] paragraph B"},
			gaps:   []string{"body/macro[1] external_ref", "body/macro[1] unknown_element"}},
		{name: "일반 참조",
			body:   `<ac:link><ri:page ri:content-title="T"/></ac:link>`,
			status: "ok",
			blocks: []string{"body/p[1] paragraph T"}},
	})
}

func TestT104InsideImage(t *testing.T) {
	check(t, []expect{
		{name: "직접 자식",
			body:   `<p>a<ac:image><x-new/><ri:url ri:value="u"/></ac:image></p>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph a"},
			gaps:   []string{"body/p[1] image", "body/p[1] unknown_element", "body/p[1] external_ref"}},
		{name: "설명 안",
			body:   `<ac:image><ac:caption><p><em>c</em><x-new/></p></ac:caption></ac:image>`,
			status: "partial",
			gaps:   []string{"body image", "body unknown_element"}},
		{name: "일반 설명",
			body:   `<ac:image><ac:caption><p><em>c</em><br/>d</p></ac:caption></ac:image>`,
			status: "partial",
			gaps:   []string{"body image"}},
	})
}

func TestT104InsideAttachment(t *testing.T) {
	check(t, []expect{
		{name: "링크",
			body:   `<ac:link><ri:attachment ri:filename="absent"><x-new>z</x-new></ri:attachment></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph absent"},
			gaps:   []string{"body/p[1] unknown_element", "body/p[1] attachment_missing"}},
		{name: "그림",
			body:   `<ac:image><ri:attachment ri:filename="absent"><x-new/></ri:attachment></ac:image>`,
			status: "partial",
			gaps:   []string{"body image", "body unknown_element", "body attachment_missing"}},
		{name: "매크로 인자",
			body:   `<ac:structured-macro ac:name="info"><ac:parameter ac:name="f"><ri:attachment ri:filename="absent"><x-new/></ri:attachment></ac:parameter><ac:rich-text-body><p>B</p></ac:rich-text-body></ac:structured-macro>`,
			status: "partial",
			blocks: []string{"body/macro[1]/p[1] paragraph B"},
			gaps:   []string{"body/macro[1] macro", "body/macro[1] unknown_element", "body/macro[1] attachment_missing"}},
		{name: "대상 참조 안",
			body:   `<ac:link><ri:attachment ri:filename="f"><ri:page ri:content-title="T"><x-new/></ri:page></ri:attachment></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph f"},
			gaps:   []string{"body/p[1] unknown_element", "body/p[1] external_ref"}},
		{name: "일반 다른 페이지 첨부",
			body:   `<ac:link><ri:attachment ri:filename="f"><ri:page ri:content-title="T"/></ri:attachment></ac:link>`,
			status: "partial",
			blocks: []string{"body/p[1] paragraph f"},
			gaps:   []string{"body/p[1] external_ref"}},
	})
}
