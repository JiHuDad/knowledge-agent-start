package pptx_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kl/internal/ingest/pptx"
	"kl/internal/model"
)

const (
	ns    = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:x="urn:extra"`
	main  = "ppt/presentation.xml"
	first = "ppt/slides/slide1.xml"
	links = "ppt/slides/_rels/slide1.xml.rels"
)

func rel(id, kind, target string) string {
	mode := ""
	if strings.HasPrefix(target, "https:") {
		mode = ` TargetMode="External"`
	}
	return fmt.Sprintf(`<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/%s" Target="%s"%s/>`, id, kind, target, mode)
}
func rels(items ...string) string {
	return `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + strings.Join(items, "") + `</Relationships>`
}

func slide(body string) string {
	return "<p:sld " + ns + "><p:cSld><p:spTree>" + body + "</p:spTree></p:cSld></p:sld>"
}
func deck(bodies ...string) map[string]string {
	files := map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/></Types>`,
		"_rels/.rels":         rels(rel("r", "officeDocument", main)),
	}
	var ids, refs string
	for i, body := range bodies {
		id := fmt.Sprintf("s%d", i+1)
		name := fmt.Sprintf("slides/slide%d.xml", i+1)
		files["ppt/"+name] = slide(body)
		refs += rel(id, "slide", name)
		ids += fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 256+i, id)
	}
	files[main] = "<p:presentation " + ns + "><p:sldIdLst>" + ids + "</p:sldIdLst></p:presentation>"
	files["ppt/_rels/presentation.xml.rels"] = rels(refs)
	return files
}
func para(s string) string { return "<a:p><a:r><a:t>" + s + "</a:t></a:r></a:p>" }
func shape(id, ps string) string {
	return `<p:sp><p:nvSpPr><p:cNvPr id="` + id + `"/><p:nvPr/></p:nvSpPr><p:txBody>` + ps + `</p:txBody></p:sp>`
}
func title(s string) string {
	return strings.Replace(shape("2", para(s)), "<p:nvPr/>", `<p:nvPr><p:ph type="title"/></p:nvPr>`, 1)
}
func frame(id, body string) string {
	return `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="` + id + `"/></p:nvGraphicFramePr><a:graphic><a:graphicData>` + body + `</a:graphicData></a:graphic></p:graphicFrame>`
}

func pack(t *testing.T, files map[string]string, extra ...*zip.FileHeader) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range extra {
		if _, err := z.CreateHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func save(t *testing.T, name string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, files map[string]string) model.Document {
	t.Helper()
	ref := model.SourceRef{Source: "docs", Path: `C:\문서 폴더\슬라이드.pptx`, Revision: "7", SHA256: "abc"}
	d, err := (pptx.Reader{}).Read(context.Background(), ref, save(t, "큰 문서.PPTX", pack(t, files)))
	if err != nil || d.Ref != ref {
		t.Fatal(err, d.Ref)
	}
	return d
}

func check(t *testing.T, d model.Document, blocks []model.Block, gaps ...string) {
	t.Helper()
	var keys []string
	for _, g := range d.Gaps {
		keys = append(keys, g.Loc+" "+g.Reason)
	}
	status := "ok"
	if len(gaps) > 0 {
		status = "partial"
	}
	if d.Status != status || !slices.Equal(keys, gaps) || !slices.EqualFunc(d.Blocks, blocks, func(a, b model.Block) bool { return reflect.DeepEqual(a, b) }) {
		t.Fatalf("status=%s blocks=%+v gaps=%+v", d.Status, d.Blocks, d.Gaps)
	}
}

func ordered() map[string]string {
	f := deck(title("첫째 파일"), title("둘째 파일"))
	f[main] = strings.Replace(f[main], `<p:sldId id="256" r:id="s1"/><p:sldId id="257" r:id="s2"/>`, `<p:sldId id="257" r:id="s2"/><p:sldId id="256" r:id="s1"/>`, 1)
	return f
}

func TestOrderAndTitles(t *testing.T) {
	check(t, read(t, ordered()), []model.Block{
		{Loc: "slide[1]/shape[2]/p[1]", Kind: "heading1", Text: "둘째 파일"},
		{Loc: "slide[2]/shape[2]/p[1]", Kind: "heading1", Text: "첫째 파일"},
	})
	body := shape("3", para("전원 확인")+`<a:p/><a:p><a:pPr lvl="1"/><a:r><a:t>밸브 잠금</a:t></a:r></a:p>`)
	d := read(t, deck(title("점검")+body))
	check(t, d, []model.Block{
		{Loc: "slide[1]/shape[2]/p[1]", Kind: "heading1", Text: "점검"},
		{Loc: "slide[1]/shape[3]/p[1]", Kind: "paragraph", Text: "전원 확인", Headings: []string{"점검"}},
		{Loc: "slide[1]/shape[3]/p[3]", Kind: "list_item", Text: "밸브 잠금", Headings: []string{"점검"}, ListDepth: 2},
	})
	if d.Ignored["p"] != 1 {
		t.Fatal(d.Ignored)
	}
	group := `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="10"/></p:nvGrpSpPr>` + shape("11", para("묶인 글")) + "</p:grpSp>"
	check(t, read(t, deck(group)), []model.Block{{Loc: "slide[1]/shape[11]/p[1]", Kind: "paragraph", Text: "묶인 글"}})
}

func TestTable(t *testing.T) {
	cell := func(attr, s string) string { return "<a:tc " + attr + "><a:txBody>" + s + "</a:txBody></a:tc>" }
	tbl := func(row string) string { return frame("7", "<a:tbl><a:tr>"+row+"</a:tr></a:tbl>") }
	merged := frame("7", `<a:tbl><a:tr>`+cell(`rowSpan="2"`, para("구분"))+cell(`gridSpan="2"`, para("측정"))+
		`</a:tr><a:tr><a:tc vMerge="1"/>`+cell("", para("압력"))+cell("", para("온도"))+"</a:tr></a:tbl>")
	check(t, read(t, deck(merged)), []model.Block{
		{Loc: "slide[1]/shape[7]/r[1]/c[1]", Kind: "table_cell", Text: "구분", RowSpan: 2},
		{Loc: "slide[1]/shape[7]/r[1]/c[2]", Kind: "table_cell", Text: "측정", ColSpan: 2},
		{Loc: "slide[1]/shape[7]/r[2]/c[2]", Kind: "table_cell", Text: "압력"},
		{Loc: "slide[1]/shape[7]/r[2]/c[3]", Kind: "table_cell", Text: "온도"},
	})
	for _, cover := range []string{"", cell(`hMerge="true"`, "")} {
		d := read(t, deck(tbl(cell(`gridSpan="2"`, para("앞")+para("뒤"))+cover+cell("", para("끝")))+tbl(cell(`vMerge="1"`, para("누락")))))
		check(t, d, []model.Block{
			{Loc: "slide[1]/shape[7]/r[1]/c[1]", Kind: "table_cell", Text: "앞\n뒤", ColSpan: 2},
			{Loc: "slide[1]/shape[7]/r[1]/c[3]", Kind: "table_cell", Text: "끝"},
		}, "slide[1]/shape[7] corrupt", "slide[1]/shape[7]/r[2]/c[1] unsupported")
		if d.Gaps[1].Detail != "누락" {
			t.Fatal(d.Gaps)
		}
	}
}

func TestHiddenAndNotes(t *testing.T) {
	f := deck(shape("3", para("글"))+strings.Replace(strings.Replace(title("가"), "title", "ctrTitle", 1), "</p:txBody>", para("나")+"</p:txBody>", 1), shape("3", para("다음")))
	f[first] = strings.Replace(f[first], "<p:sld ", `<p:sld show="0" `, 1)
	f[links] = rels(rel("n", "notesSlide", "../notesSlides/notesSlide1.xml"))
	f["ppt/notesSlides/notesSlide1.xml"] = "<p:notes " + ns + "><p:cSld><p:spTree>" + shape("9", para("발표자 메모")) + shape("8", "<a:p/>"+para("추가")) + "</p:spTree></p:cSld></p:notes>"
	h := []string{"가\n나"}
	check(t, read(t, f), []model.Block{
		{Loc: "slide[1]/shape[3]/p[1]", Kind: "paragraph", Text: "글", Hidden: true, Headings: h},
		{Loc: "slide[1]/shape[2]/p[1]", Kind: "heading1", Text: "가", Hidden: true},
		{Loc: "slide[1]/shape[2]/p[2]", Kind: "heading1", Text: "나", Hidden: true},
		{Loc: "slide[1]/notes/p[1]", Kind: "paragraph", Text: "발표자 메모", Hidden: true, Headings: h},
		{Loc: "slide[1]/notes/p[3]", Kind: "paragraph", Text: "추가", Hidden: true, Headings: h},
		{Loc: "slide[2]/shape[3]/p[1]", Kind: "paragraph", Text: "다음"},
	})
}

func mixed() map[string]string {
	pic := `<p:pic><p:nvPicPr><p:cNvPr id="4" descr="배관 도면"/></p:nvPicPr><p:blipFill><a:blip r:embed="i"/></p:blipFill></p:pic>`
	link := `<a:p><a:r><a:rPr><a:hlinkClick r:id="l"/></a:rPr><a:t> 링크  글 </a:t></a:r></a:p>`
	f := deck(title("점검") + pic + frame("5", `<c:chart r:id="c"/>`) + frame("6", `<dgm:relIds r:dm="d"/>`) + shape("8", link))
	f[links] = rels(rel("i", "image", "../media/image1.png"), rel("c", "chart", "../charts/chart1.xml"), rel("d", "diagramData", "../diagrams/data1.xml"), rel("l", "hyperlink", "https://example.invalid/a"))
	f["ppt/media/image1.png"] = "synthetic"
	f["ppt/charts/chart1.xml"] = "<c:chartSpace " + ns + "><c:chart><c:title><a:t>압력 추이</a:t></c:title></c:chart></c:chartSpace>"
	f["ppt/diagrams/data1.xml"] = "<dgm:dataModel " + ns + "><a:t>준비</a:t><a:t>실행</a:t></dgm:dataModel>"
	return f
}

func TestDuplicateMissingAndEmpty(t *testing.T) {
	check(t, read(t, deck(shape("5", para("가"))+shape("5", para("나")))), []model.Block{
		{Loc: "slide[1]/shape[5]/p[1]", Kind: "paragraph", Text: "가"},
		{Loc: "slide[1]/shape[5]/p[2]", Kind: "paragraph", Text: "나"},
	}, "slide[1]/shape[5] corrupt")
	d := read(t, deck(shape("x", para("앞")+para("뒤"))+strings.Replace(shape("3", para("누락")), `id="3"`, "", 1)))
	check(t, d, nil, "slide[1] corrupt", "slide[1] corrupt")
	if d.Gaps[0].Detail != "앞\n뒤" || d.Gaps[1].Detail != "누락" {
		t.Fatal(d.Gaps)
	}
	for _, f := range []map[string]string{deck(), deck("", "")} {
		check(t, read(t, f), nil, "document empty")
	}
	if d := read(t, deck("", title("글"))); d.Ignored["empty_slide"] != 1 || d.Status != "ok" {
		t.Fatal(d)
	}
	check(t, read(t, deck(shape("1", "<x:new/>"))), nil, "slide[1]/shape[1] unknown_element")
}

func broken() map[string]string {
	f := ordered()
	f[first] = "<p:sld>"
	return f
}

func TestT212FirstRowCol(t *testing.T) {
	row := "<a:tr><a:tc><a:txBody>" + para("A") + "</a:txBody></a:tc><a:tc><a:txBody>" + para("B") + "</a:txBody></a:tc></a:tr>"
	path := save(t, "표.pptx", pack(t, deck(frame("2", `<a:tbl><a:tblPr firstRow="1" firstCol="1"/>`+row+row+"</a:tbl>"))))
	r := pptx.Reader{}
	d, err := r.Read(context.Background(), model.SourceRef{}, path)
	if err != nil || len(d.Blocks) != 4 {
		t.Fatal(err, d)
	}
	for i, h := range []string{"col", "col", "row", ""} {
		if d.Blocks[i].Header != h {
			t.Fatal(d)
		}
	}
	for _, tamper := range []bool{false, true} {
		if tamper {
			d.Blocks[2].Header = ""
		}
		raw, _ := json.Marshal(d)
		if err := r.Verify(context.Background(), d.Ref, path, raw); (err != nil) != tamper {
			t.Fatal(err, tamper)
		}
	}
}
