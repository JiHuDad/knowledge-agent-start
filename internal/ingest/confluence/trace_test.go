package confluence

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// put은 임시 원본 하나를 만들고 본문 경로를 낸다. 경로에 한글과 공백이 있다.
func put(t *testing.T, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "원본 폴더")
	if err := os.MkdirAll(filepath.Join(dir, "문서 1.attachments"), 0o700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, "문서 1")
	write(t, base+".xhtml", body)
	write(t, base+".meta.json", `{"id":"1","title":"T","version":1}`)
	write(t, filepath.Join(base+".attachments", "a.png"), "synthetic")
	return base + ".xhtml"
}

// saved는 본문을 저장하고 저장 파일의 결과와 바이트를 낸다.
func saved(t *testing.T, r Reader, body string) (model.Document, []byte, string) {
	t.Helper()
	path := put(t, body)
	out := filepath.Join(t.TempDir(), "결과 파일.json")
	doc, err := r.WriteJSON(context.Background(), model.SourceRef{}, path, out)
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return doc, data, path
}

// tamperBody는 같은 값이 여러 곳에 반복된다.
const tamperBody = `<p>같음</p><p>같음</p>` +
	`<p><x-a k="V">M</x-a><x-a k="V">M</x-a></p>` +
	`<table><tr><td>칸</td><td>칸<del>지움</del></td></tr></table>` +
	`<ac:structured-macro ac:name="jira"><ac:parameter ac:name="key">K-1</ac:parameter></ac:structured-macro>`

// 저장한 JSON을 손상시키면 Verify가 거부해야 한다. independent가 참인 손상은 변환기를
// 다시 돌리지 않는 원본 대조(reconcile)만으로도 드러나야 한다.
func TestTamperedJSON(t *testing.T) {
	doc, data, path := saved(t, Reader{}, tamperBody)
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := reconcile(source, data); doc.Status != "partial" || len(p) != 0 {
		t.Fatalf("원본 결과: %s %q", doc.Status, p)
	}
	gapWith := func(d *model.Document, id string) *model.Gap {
		for i := range d.Gaps {
			if slices.Contains(d.Gaps[i].Sources, id) {
				return &d.Gaps[i]
			}
		}
		t.Fatalf("누락에 %s 없음: %+v", id, d.Gaps)
		return nil
	}
	const first, second = "/p[3]/x-a[1]", "/p[3]/x-a[2]"
	for _, c := range []struct {
		name        string
		independent bool
		change      func(d *model.Document)
	}{
		{"누락 행 삭제", true, func(d *model.Document) { d.Gaps = d.Gaps[1:] }},
		{"누락 전체 삭제와 ok", true, func(d *model.Document) { d.Gaps, d.Status = []model.Gap{}, "ok" }},
		{"ok로 바꿈", true, func(d *model.Document) { d.Status = "ok" }},
		{"누락 내용 훼손", true, func(d *model.Document) { gapWith(d, first).Detail = "x-a" }},
		{"속성 값 훼손", true, func(d *model.Document) {
			g := gapWith(d, first)
			g.Detail = strings.ReplaceAll(g.Detail, "V", "W")
		}},
		{"출처 삭제", true, func(d *model.Document) { gapWith(d, first).Sources = nil }},
		{"같은 내용의 다른 원본", true, func(d *model.Document) {
			g := gapWith(d, first)
			for i, id := range g.Sources {
				g.Sources[i] = strings.Replace(id, first, second, 1)
			}
		}},
		{"없는 출처", true, func(d *model.Document) { g := gapWith(d, first); g.Sources = append(g.Sources, "/p[9]") }},
		{"누락 위치를 다른 칸으로", true, func(d *model.Document) {
			gapWith(d, "/table[1]/tr[1]/td[2]/del[1]").Loc = "body/tbl[1]/r[1]/c[1]"
		}},
		{"누락 위치의 문단 번호", false, func(d *model.Document) { gapWith(d, first).Loc = "body/p[2]" }},
		{"블록 삭제", true, func(d *model.Document) { d.Blocks = d.Blocks[1:] }},
		{"블록 글자", true, func(d *model.Document) { d.Blocks[0].Text = "같" }},
		{"블록을 다른 칸으로", true, func(d *model.Document) { d.Blocks[2].Loc = "body/tbl[1]/r[1]/c[9]" }},
		{"블록 문단 번호", false, func(d *model.Document) { d.Blocks[0].Loc = "body/p[7]" }},
		{"병합 값", true, func(d *model.Document) { d.Blocks[2].RowSpan, d.Blocks[2].ColSpan = 2, 1 }},
		{"요소 합계", true, func(d *model.Document) { d.Trace.Elements.Handled++; d.Trace.Elements.Total++ }},
		{"글자 합계", true, func(d *model.Document) { d.Trace.Texts.Reported--; d.Trace.Texts.Handled++ }},
		{"속성 합계", true, func(d *model.Document) { d.Trace.Attributes = model.Count{} }},
		{"합계 삭제", true, func(d *model.Document) { d.Trace = nil }},
		{"metadata 값", false, func(d *model.Document) { d.Ref.Revision = "9" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := xmlverify.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			c.change(&d)
			changed, err := encode(d)
			if err != nil {
				t.Fatal(err)
			}
			if p := reconcile(source, changed); c.independent && len(p) == 0 {
				t.Error("원본 대조가 통과시킴")
			}
			if (Reader{}).Verify(context.Background(), model.SourceRef{}, path, changed) == nil {
				t.Error("Verify가 통과시킴")
			}
		})
	}
	for name, bad := range map[string]string{
		"잘림": string(data[:len(data)/2]), "뒤 내용": string(data) + "{}", "모르는 키": `{"x":1}`, "빈 파일": "",
	} {
		if (Reader{}).Verify(context.Background(), model.SourceRef{}, path, []byte(bad)) == nil {
			t.Errorf("%s: 통과", name)
		}
	}
}

// 블록·누락이 함께 빠지고 합계까지 맞춰도 원본 대조에서 드러나야 한다.
func TestConsistentOmissionCaught(t *testing.T) {
	_, data, path := saved(t, Reader{}, `<p>A</p><p><x-qa/></p>`)
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := xmlverify.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	d.Status, d.Gaps = "ok", []model.Gap{}
	d.Trace.Elements.Handled, d.Trace.Elements.Reported = d.Trace.Elements.Total, 0
	changed, _ := encode(d)
	p := reconcile(source, changed)
	if !slices.Equal(p, []string{"블록에도 누락에도 없음: /p[2]/x-qa[1]"}) {
		t.Errorf("%q", p)
	}
}

func TestDefaultAndDebugJSON(t *testing.T) {
	_, plain, _ := saved(t, Reader{}, tamperBody)
	debug, full, path := saved(t, Reader{Debug: true}, tamperBody)
	if strings.Contains(string(plain), `"units"`) || !strings.Contains(string(plain), `"trace"`) {
		t.Errorf("기본 출력:\n%s", plain)
	}
	tr := debug.Trace
	total := tr.Elements.Total + tr.Texts.Total + tr.Attributes.Total
	if len(tr.Units) != total || !strings.Contains(string(full), `"/p[1]/text()[1]"`) {
		t.Errorf("디버그 단위 %d/%d", len(tr.Units), total)
	}
	d, _ := xmlverify.Decode(full)
	d.Trace.Units = d.Trace.Units[1:]
	changed, _ := encode(d)
	if (Reader{}).Verify(context.Background(), model.SourceRef{}, path, changed) == nil {
		t.Error("디버그 목록 손상 통과")
	}
}

func TestDroppedValuesReported(t *testing.T) {
	for body, values := range map[string][]string{
		`<p><a href="상대/경로">글</a></p>`:                                                                      {"상대/경로"},
		`<p><ac:link><ri:page ri:content-title="대상"/><ac:link-body>글</ac:link-body></ac:link></p>`:          {"대상"},
		`<p><ac:link ac:anchor="닻"><ri:page ri:content-title="T"/></ac:link></p>`:                           {"닻"},
		`<p><ac:link><ri:page ri:content-title="T" ri:space-key="SP"/></ac:link></p>`:                       {"SP"},
		`<p><ac:link><ri:attachment ri:filename="a.png"/><ac:link-body>글</ac:link-body></ac:link></p>`:      {"a.png"},
		`<ol start="3"><li>x</li></ol>`:                                                                     {"start=3"},
		`<p title="설명">x</p>`:                                                                               {"설명"},
		`<ac:structured-macro ac:name="info"><ac:parameter ac:name="빈설정"/></ac:structured-macro>`:           {"빈설정"},
		`<p><ac:image ac:width="300"><ri:attachment ri:filename="a.png"/></ac:image></p>`:                   {"300", "a.png"},
		`<p><ac:link><ri:user ri:userkey="U1"/></ac:link><ac:link><ri:user ri:userkey="U1"/></ac:link></p>`: {"U1"},
		`<table><colgroup span="2"></colgroup><tr><td>c</td></tr></table>`:                                  {"span=2"},
	} {
		d, _, _ := saved(t, Reader{}, body)
		for _, v := range values {
			if d.Status != "partial" || !strings.Contains(details(d), v) {
				t.Errorf("%s: %s %+v", body, d.Status, d.Gaps)
			}
		}
	}
	d, _, _ := saved(t, Reader{}, `<p class="c" style="s">x</p>`)
	if d.Status != "ok" {
		t.Errorf("표시용 속성: %+v", d.Gaps)
	}
}

// T107 반례. 참조 하나의 두 사유(두 행)는 비차단 중복이며 단위는 한 번만 센다.
func TestT107(t *testing.T) {
	for n := 1; n <= 2; n++ {
		d, _, _ := saved(t, Reader{}, "<p>A"+strings.Repeat("<ac:link><ri:blog-post>MARK</ri:blog-post></ac:link>", n)+"</p>")
		if d.Trace.Elements.Reported != n || d.Trace.Texts != (model.Count{Total: n + 1, Handled: 1, Reported: n}) {
			t.Errorf("%d: %+v %+v", n, d.Trace, d.Gaps)
		}
	}
	const a, b = `<p>A<ac:image><ri:attachment ri:filename="a.png"/>`, `</ac:image></p>`
	base, _, _ := saved(t, Reader{}, a+b)
	d, _, _ := saved(t, Reader{}, a+"<ac:caption><p><em/><em/></p></ac:caption>"+b)
	// 누락으로 센 캡션 자손은 출력의 출처에 하나씩 남는다.
	if d.Trace.Elements.Reported != base.Trace.Elements.Reported+4 || len(d.Gaps) != 1 ||
		!slices.Contains(d.Gaps[0].Sources, "/p[1]/ac:image[1]/ac:caption[1]/p[1]/em[2]") {
		t.Errorf("%+v %+v", d.Trace, d.Gaps)
	}
}

// 모든 시작 태그 뒤에 글자나 속성 있는 요소를 넣어도 대사를 통과하고 값이 남아야 한다.
func TestInjectedValuesAtEveryPosition(t *testing.T) {
	for label, body := range positions {
		offsets, names := startTags(t, body)
		for i, at := range offsets {
			for _, inject := range []string{"ZZ9", `<x-new k="ZZ9"></x-new>`, `<table><tr><td>ZZ9</td></tr></table>`,
				`<ac:structured-macro ac:name="info"><ac:rich-text-body><p>ZZ9</p></ac:rich-text-body></ac:structured-macro>`} {
				d := readString(t, Reader{}, body[:at]+inject+body[at:])
				found := strings.Contains(details(d), "ZZ9")
				for _, b := range d.Blocks {
					found = found || strings.Contains(b.Text, "ZZ9")
				}
				if d.Status == "failed" || !found {
					t.Errorf("%s %s#%d %s: %s %+v", label, names[i], i, inject, d.Status, d.Gaps)
				}
			}
		}
	}
}

func TestSourceUnchanged(t *testing.T) {
	path := put(t, tamperBody)
	stem := strings.TrimSuffix(path, ".xhtml")
	inputs := []string{path, stem + ".meta.json", filepath.Join(stem+".attachments", "a.png")}
	read := func() (out []string) {
		for _, p := range inputs {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
		}
		return out
	}
	before := read()
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Log("링크를 만들 수 없음:", err)
		link = path
	}
	for _, out := range []string{path, stem + ".meta.json", filepath.Join(stem+".attachments", "x.json"), link} {
		if _, err := (Reader{}).WriteJSON(context.Background(), model.SourceRef{}, path, out); err == nil {
			t.Errorf("%s: 원본에 쓰는 출력 허용", out)
		}
	}
	if _, err := (Reader{}).WriteJSON(context.Background(), model.SourceRef{}, path, stem+".json"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, read()) {
		t.Error("원본이 바뀜")
	}
}

func TestAbnormalInputsSaved(t *testing.T) {
	for _, c := range []struct{ body, status string }{
		{"", "partial"}, {"<p>", "failed"}, {"<!DOCTYPE x><p/>", "rejected"}, {"\xff\xfe", "failed"},
		{`<p a="1" a="2"/>`, "failed"}, {strings.Repeat("<div>", 400) + strings.Repeat("</div>", 400), "rejected"},
		{`<table><tr><td colspan="0">x</td></tr></table>`, "failed"},
		{strings.Repeat("<p>긴 글<x-a>표식</x-a></p>", 20000), "partial"},
		{"<x-a>" + strings.Repeat(`<i k="v">글</i>`, 20000) + "</x-a>", "partial"},
		{`C:\폴더 이름\파일`, "ok"},
	} {
		d, _, _ := saved(t, Reader{}, c.body)
		if d.Status != c.status {
			t.Errorf("%.60q: %s, 기대 %s %.300v", c.body, d.Status, c.status, d.Gaps)
		}
	}
}

func TestT212GeometryAndImages(t *testing.T) {
	const body = `<ac:image/><p>첫째</p><p/><p><img/></p><img src="x"/>
 <ac:structured-macro ac:name="info"><ac:rich-text-body><p>글</p><ac:image/></ac:rich-text-body></ac:structured-macro>
 <table><tr><th colspan="2">A</th><th scope="rowgroup">B</th></tr>
 <tr><th rowspan="2">C</th><td/><th scope="colgroup">D</th></tr>
 <tr><th>E</th><td><img/></td></tr></table>`
	d, _, path := saved(t, Reader{}, body)
	var images []model.Gap
	for _, g := range d.Gaps {
		if g.Reason == "image" {
			images = append(images, g)
		}
	}
	if len(images) != 5 {
		t.Fatal(d.Gaps)
	}
	for i, want := range []string{"body/p[0]", "", "body/p[3]", "body/macro[1]/p[1]", ""} {
		if images[i].After != want || want != "" && !strings.HasPrefix(want, images[i].Loc+"/p[") {
			t.Fatal(images)
		}
	}
	if len(d.Cells) != 2 || d.Cells[0].Loc != "body/tbl[1]/r[2]/c[2]" {
		t.Fatal(d.Cells)
	}
	for _, b := range d.Blocks {
		if b.Kind == "table_cell" && b.Header != map[string]string{"A": "col", "B": "row", "C": "row", "D": "col", "E": "unknown"}[b.Text] {
			t.Fatal(b)
		}
	}
	for _, change := range []func(*model.Document){
		func(x *model.Document) { x.Gaps[0].After = "body/p[3]" },
		func(x *model.Document) { x.Cells[0].ColSpan++ },
		func(x *model.Document) { x.Blocks[len(x.Blocks)-1].Header = "row" },
	} {
		raw, _ := json.Marshal(d)
		var x model.Document
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		change(&x)
		bad, _ := json.Marshal(x)
		if (Reader{}).Verify(context.Background(), d.Ref, path, bad) == nil {
			t.Fatal("accepted altered table or image")
		}
	}
}
