package xlsx_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"kl/internal/ingest/xlsx"
	"kl/internal/ingest/xlsx/check"
	"kl/internal/model"
)

const secret = ` customSecret="비밀"`

// containerBook은 검사 대상인 감싸는 요소를 모두 가진 통합 문서다.
func containerBook() map[string]string {
	files := parts(`<sheetPr/><sheetViews><sheetView workbookViewId="0"/></sheetViews><cols><col min="3" max="3"/></cols>` +
		`<sheetData><row r="1"><c r="A1" t="s"><v>0</v></c>` + inline("B1", "둘") +
		`<c r="C1" t="inlineStr"><is><r><t>셋</t></r></is></c></row></sheetData>` +
		`<mergeCells count="1"><mergeCell ref="A2:B2"/></mergeCells>` +
		`<hyperlinks><hyperlink ref="A1" location="S!B1"/></hyperlinks><headerFooter/>`)
	files["xl/workbook.xml"] = `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `"><bookViews><workbookView/></bookViews>` +
		`<sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets><definedNames><definedName name="N">S!$A$1</definedName></definedNames></workbook>`
	files["xl/_rels/workbook.xml.rels"] = rels(rel{id: "rId1", kind: "worksheet", target: "worksheets/sheet1.xml"},
		rel{id: "rId2", kind: "sharedStrings", target: "sharedStrings.xml"})
	files["xl/sharedStrings.xml"] = `<sst xmlns="` + mainNS + `" count="1" uniqueCount="1"><si><r><t>하나</t></r></si></sst>`
	files["xl/worksheets/_rels/sheet1.xml.rels"] = rels(rel{id: "rId1", kind: "comments", target: "../comments1.xml"},
		rel{id: "rId2", kind: "drawing", target: "../drawings/drawing1.xml"})
	files["xl/comments1.xml"] = `<comments xmlns="` + mainNS + `"><authors><author>a</author></authors><commentList/></comments>`
	files["xl/drawings/drawing1.xml"] = `<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"/>`
	return files
}

// B-1: 감싸는 요소의 모르는 속성은 값과 함께 누락으로 남고, 누락을 지운 결과는 거부한다.
func TestContainerAttributes(t *testing.T) {
	base := roundTrip(t, xlsx.Reader{}, save(t, "기준.xlsx", pack(t, containerBook())))
	if base.Status != "ok" {
		t.Fatalf("기준 문서가 ok가 아님: %+v", base.Gaps)
	}
	const sheet, book = "xl/worksheets/sheet1.xml", "xl/workbook.xml"
	for _, c := range []struct{ part, open, loc string }{
		{book, "<workbook", "document"},
		{book, "<bookViews", "document"},
		{book, "<sheets", "document"},
		{book, "<definedNames", "document"},
		{sheet, "<worksheet", "sheet[S]"},
		{sheet, "<sheetPr", "sheet[S]"},
		{sheet, "<sheetViews", "sheet[S]"},
		{sheet, "<cols", "sheet[S]"},
		{sheet, "<sheetData", "sheet[S]"},
		{sheet, "<mergeCells", "sheet[S]"},
		{sheet, "<hyperlinks", "sheet[S]"},
		{sheet, "<headerFooter", "sheet[S]"},
		{sheet, "<is", "sheet[S]/B1"},
		{sheet, "<r", "sheet[S]/C1"},
		{"xl/sharedStrings.xml", "<sst", "document"},
		{"xl/sharedStrings.xml", "<si", "sheet[S]/A1"},
		{"xl/sharedStrings.xml", "<r", "sheet[S]/A1"},
		{"xl/comments1.xml", "<comments", "sheet[S]"},
		{"xl/comments1.xml", "<authors", "sheet[S]"},
		{"xl/comments1.xml", "<commentList", "sheet[S]"},
		{"xl/drawings/drawing1.xml", "<xdr:wsDr", "sheet[S]"},
		{"_rels/.rels", "<Relationships", "document"},
		{"[Content_Types].xml", "<Types", "document"},
	} {
		t.Run(c.part+" "+c.open, func(t *testing.T) {
			files := containerBook()
			text := files[c.part]
			// 요소 이름 전체가 일치하는 첫 여는 태그에 넣는다.
			at := -1
			for _, end := range []string{" ", ">", "/"} {
				if i := strings.Index(text, c.open+end); i >= 0 && (at < 0 || i < at) {
					at = i
				}
			}
			if at < 0 {
				t.Fatalf("여는 태그 없음: %s", c.open)
			}
			at += len(c.open)
			files[c.part] = text[:at] + secret + text[at:]
			path := save(t, "속성.xlsx", pack(t, files))
			doc := roundTrip(t, xlsx.Reader{}, path)
			if doc.Status != "partial" || len(doc.Gaps) != 1 {
				t.Fatalf("status=%s gaps=%+v", doc.Status, doc.Gaps)
			}
			if g := doc.Gaps[0]; g.Loc != c.loc || g.Reason != "unknown_element" ||
				!strings.Contains(g.Detail, "customSecret") || !strings.Contains(g.Detail, "비밀") {
				t.Errorf("누락: %+v", g)
			}
			// 검증기는 읽기와 따로 이 누락을 요구한다.
			forged := doc
			forged.Status, forged.Gaps = "ok", []model.Gap{}
			saved, err := json.Marshal(forged)
			if err != nil {
				t.Fatal(err)
			}
			if err := check.Verify(context.Background(), doc.Ref, path, saved, check.Limits{}); err == nil ||
				!strings.Contains(err.Error(), "비밀") {
				t.Errorf("누락을 지운 결과의 검증 오류: %v", err)
			}
		})
	}
}

// 흔한 Excel 저장본의 표준·확장 속성은 partial이 되지 않는다.
func TestContainerStandardAttributesStayOK(t *testing.T) {
	const ext = ` xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"` +
		` xmlns:x14ac="http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac"` +
		` xmlns:xr="http://schemas.microsoft.com/office/spreadsheetml/2014/revision" mc:Ignorable="x14ac xr"`
	files := containerBook()
	for part, pairs := range map[string][]string{
		"xl/workbook.xml":      {"<workbook", ext + ` conformance="transitional"`},
		"xl/sharedStrings.xml": {"<sst", ext + ` xml:space="preserve"`},
		"xl/worksheets/sheet1.xml": {
			"<worksheet", ext + ` xr:uid="{1}"`,
			"<sheetPr", ` codeName="Sheet1" filterMode="1"`,
			"<row", ` x14ac:dyDescent="0.3" spans="1:3"`,
			"<headerFooter", ` differentFirst="1" alignWithMargins="0"`,
		},
	} {
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(files[part], pairs[i]) {
				t.Fatalf("여는 태그 없음: %s", pairs[i])
			}
			files[part] = strings.Replace(files[part], pairs[i], pairs[i]+pairs[i+1], 1)
		}
	}
	doc := roundTrip(t, xlsx.Reader{}, save(t, "표준.xlsx", pack(t, files)))
	if doc.Status != "ok" {
		t.Fatalf("status=%s gaps=%+v", doc.Status, doc.Gaps)
	}
}
