package confluence

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

// WriteJSON은 저장한 파일을 Verify하므로 아래 시험은 읽기와 확인의 결과가 같은지도 본다.

func TestT112Tokens(t *testing.T) {
	for body, c := range map[string]struct {
		status string
		gaps   []string
	}{
		`<?xml version="1.0"?><p>x</p>`:  {"ok", nil},
		"\ufeff<?xml version=\"1.0\"?>x": {"ok", nil},
		`<!--a--><p><!--b-->x</p>`:       {"ok", nil},
		`<p><![CDATA[x]]></p>`:           {"ok", nil},
		`<?custom keep-me?>`:             {"partial", []string{"body"}},
		` <?xml version="1.0"?><p>x</p>`: {"partial", []string{"body"}},
		`<p>x</p><?xml version="1.0"?>`:  {"partial", []string{"body"}},
		`<p>x</p><?a?><?a?>`:             {"partial", []string{"body", "body"}},
		`<p><?a v?></p>`:                 {"partial", []string{"body/p[1]"}},
		`<table><?a?><tr><td><?b?>x<ac:structured-macro ac:name="info"><ac:rich-text-body><?c?><p>y</p></ac:rich-text-body></ac:structured-macro></td></tr></table>`: {"partial",
			[]string{"body/tbl[1]", "body/tbl[1]/r[1]/c[1]", "body/tbl[1]/r[1]/c[1]/macro[1]"}},
		`<x-a><em><?a?></em></x-a>`: {"partial", []string{"body", "body"}},
	} {
		d, _, _ := saved(t, Reader{}, body)
		var locs []string
		for _, g := range d.Gaps {
			if g.Reason != "empty" {
				locs = append(locs, g.Loc)
			}
		}
		if d.Status != c.status || !slices.Equal(locs, c.gaps) {
			t.Errorf("%q: %s %+v", body, d.Status, d.Gaps)
		}
	}
	d, _, _ := saved(t, Reader{}, `<!--a--><p><!--b-->x</p>`)
	if d.Ignored["#comment"] != 2 {
		t.Errorf("%v", d.Ignored)
	}
}

func TestT112CodeLanguage(t *testing.T) {
	macro := func(params, body string) string {
		return `<ac:structured-macro ac:name="code">` + params + `<ac:plain-text-body><![CDATA[` + body + `]]></ac:plain-text-body></ac:structured-macro>`
	}
	const goParam = `<ac:parameter ac:name="language">go</ac:parameter>`
	for name, c := range map[string]struct {
		body, status, language, detail string
	}{
		"언어만":     {macro(goParam, "x"), "ok", "go", ""},
		"원문 보존":   {macro(`<ac:parameter ac:name="language"> C++<!--c--> </ac:parameter>`, "x"), "ok", " C++ ", ""},
		"다른 설정":   {macro(goParam+`<ac:parameter ac:name="title">T</ac:parameter>`, "x"), "partial", "go", "code; title=T"},
		"빈 코드":    {macro(goParam, " "), "partial", "", "language=go"},
		"빈 언어":    {macro(`<ac:parameter ac:name="language"> </ac:parameter>`, "x"), "partial", "", "language"},
		"중복 언어":   {macro(goParam+goParam, "x"), "partial", "", "language=go; language=go"},
		"꾸밈 든 언어": {macro(`<ac:parameter ac:name="language"><em>go</em></ac:parameter>`, "x"), "partial", "", "language=go"},
		"표 칸 안":   {`<table><tr><td>` + macro(goParam, "x") + `</td></tr></table>`, "ok", "go", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d, _, _ := saved(t, Reader{}, c.body)
			var language string
			for _, b := range d.Blocks {
				language += b.Language
			}
			if d.Status != c.status || language != c.language || !strings.Contains(details(d), c.detail) {
				t.Errorf("%s %q %+v", d.Status, language, d.Gaps)
			}
		})
	}
}

// 여러 구조를 섞어도 따로 구현한 확인 코드가 읽기 결과를 거부하지 않아야 한다.
func TestT112ReaderAndCheckerAgree(t *testing.T) {
	pieces := []string{
		"글  자", " ", "&nbsp;", "<br/>", "<br>x</br>", "<hr/>", "<p/>", "<?pi v?>", "<!--c-->",
		`<a href="https://example.invalid">a</a>`, `<em> e </em>`,
		`<ac:link><ri:page ri:content-title="T"/></ac:link>`,
		`<ac:link ac:anchor=" "><ri:user ri:userkey="U"/>t<ri:url ri:value="u">s<x/></ri:url></ac:link>`,
		`<ac:link><ri:page ri:content-title="T"/><ac:link-body><em/></ac:link-body></ac:link>`,
		`<ac:link><ri:attachment ri:filename="a.png">s<ri:page ri:content-title="P">q</ri:page></ri:attachment></ac:link>`,
		`<ac:image ac:alt="v" src="//h"><ri:attachment ri:filename="no"/><ac:caption><p>c<x/></p></ac:caption></ac:image>`,
		`<ac:structured-macro ac:name="jira" k="v">s<ac:parameter ac:name="e"><x/></ac:parameter><ac:parameter ac:name="f"><ri:url ri:value="u"/></ac:parameter><y/></ac:structured-macro>`,
		`<ac:structured-macro ac:name="info"><ac:parameter ac:name="p"><ri:attachment ri:filename="a.png"/><ri:space ri:space-key="S"/></ac:parameter></ac:structured-macro>`,
		`<ac:link ac:anchor="a"><ri:content-entity ri:content-id="1"/><ri:page ri:content-title="T"/></ac:link>`,
		`<del>d</del>`, `<math/>`, `<ac:emoticon ac:name="s"/>`, `<pre> a <br/><x>b</x></pre>`,
		`<ol start="2"><li></li></ol>`, `<colgroup><col/></colgroup>`,
	}
	wrappers := []string{"%", "<h2>%</h2><p>뒤</p>", "<ul><li>%<ul><li>b</li></ul></li></ul>",
		`<table title="t"><tbody><tr><td rowspan="2">%</td><th>%</th></tr><tr><td><h1>%</h1></td></tr></tbody></table><p>z</p>`,
		`<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body>%</ac:plain-text-body></ac:structured-macro>`}
	for _, wrapper := range wrappers {
		for i, a := range pieces {
			body := strings.ReplaceAll(wrapper, "%", a+pieces[(i+1)%len(pieces)]+pieces[(i+7)%len(pieces)])
			path := put(t, body)
			out := filepath.Join(t.TempDir(), "out.json")
			if d, err := (Reader{Debug: true}).WriteJSON(context.Background(), model.SourceRef{}, path, out); err != nil {
				t.Fatalf("%s: %v\n%+v", body, err, d.Gaps)
			}
		}
	}
}
