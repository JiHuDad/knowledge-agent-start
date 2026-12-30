package xlsx_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kl/internal/ingest/xlsx"
	"kl/internal/model"
)

const (
	mainNS  = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	relNS   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkgNS   = "http://schemas.openxmlformats.org/package/2006/relationships"
	typesNS = "http://schemas.openxmlformats.org/package/2006/content-types"
)

type rel struct {
	id, kind, target string
	outside          bool
}

func rels(list ...rel) string {
	s := `<Relationships xmlns="` + pkgNS + `">`
	for _, r := range list {
		mode := ""
		if r.outside {
			mode = ` TargetMode="External"`
		}
		s += fmt.Sprintf(`<Relationship Id="%s" Type="%s/%s" Target="%s"%s/>`, r.id, relNS, r.kind, r.target, mode)
	}
	return s + `</Relationships>`
}

func worksheet(body string) string {
	return `<worksheet xmlns="` + mainNS + `" xmlns:r="` + relNS + `">` + body + `</worksheet>`
}

func inline(ref, text string) string {
	return `<c r="` + ref + `" t="inlineStr"><is><t>` + text + `</t></is></c>`
}

func data(cells string) string { return `<sheetData><row r="1">` + cells + `</row></sheetData>` }

// parts는 시트 하나짜리 통합 문서의 부품이다.
func parts(sheet string) map[string]string {
	return map[string]string{
		"[Content_Types].xml": `<Types xmlns="` + typesNS + `"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":         rels(rel{id: "rId1", kind: "officeDocument", target: "xl/workbook.xml"}),
		"xl/workbook.xml": `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS +
			`"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": rels(rel{id: "rId1", kind: "worksheet", target: "worksheets/sheet1.xml"}),
		"xl/worksheets/sheet1.xml":   worksheet(sheet),
	}
}

func pack(t *testing.T, files map[string]string, extra ...*zip.FileHeader) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[name]))
	}
	for _, h := range extra {
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte("x"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func save(t *testing.T, name string, content []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "한글 폴더 with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// roundTrip은 읽고 저장한 뒤 독립 검증까지 통과하는지 본다.
func roundTrip(t *testing.T, r xlsx.Reader, path string) model.Document {
	t.Helper()
	ref := model.SourceRef{Source: "docs", Path: filepath.Base(path)}
	doc, err := r.WriteJSON(context.Background(), ref, path, filepath.Join(t.TempDir(), "out.json"))
	if err != nil {
		t.Fatalf("%v\n%+v", err, doc.Gaps)
	}
	for _, g := range doc.Gaps {
		if strings.HasPrefix(g.Detail, "대사:") {
			t.Fatalf("대사 실패: %s", g.Detail)
		}
	}
	return doc
}

func reasons(doc model.Document) (out []string) {
	for _, g := range doc.Gaps {
		out = append(out, g.Reason)
	}
	return out
}

func patch(b []byte, offset int, value []byte) []byte {
	out := bytes.Clone(b)
	copy(out[offset:], value)
	return out
}

func TestRefusals(t *testing.T) {
	good := parts(data(inline("A1", "값")))
	with := func(name, content string) []byte {
		p := maps.Clone(good)
		p[name] = content
		return pack(t, p)
	}
	sheet := func(body string) []byte { return with("xl/worksheets/sheet1.xml", worksheet(body)) }
	whole := pack(t, good)
	central := bytes.Index(whole, []byte("PK\x01\x02"))
	link := &zip.FileHeader{Name: "xl/link"}
	link.SetMode(fs.ModeSymlink | 0o777)
	encryptedPackage := []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1....")
	for _, c := range "EncryptedPackage" {
		encryptedPackage = append(encryptedPackage, byte(c), 0)
	}
	bomb := with("xl/worksheets/sheet1.xml", worksheet(data(inline("A1", strings.Repeat("a", 3<<20)))))

	cases := []struct {
		name, file, status, reason string
		content                    []byte
		limits                     xlsx.Limits
	}{
		{"상위 경로", "a.xlsx", "rejected", "unsupported", with("../evil.xml", "<a/>"), xlsx.Limits{}},
		{"절대 경로", "a.xlsx", "rejected", "unsupported", with("/etc/x.xml", "<a/>"), xlsx.Limits{}},
		{"역슬래시", "a.xlsx", "rejected", "unsupported", with(`xl\..\x.xml`, "<a/>"), xlsx.Limits{}},
		{"드라이브", "a.xlsx", "rejected", "unsupported", with("C:/x.xml", "<a/>"), xlsx.Limits{}},
		{"링크 엔트리", "a.xlsx", "rejected", "unsupported", pack(t, good, link), xlsx.Limits{}},
		{"매크로 부품", "a.xlsx", "rejected", "macro", with("xl/vbaProject.bin", "x"), xlsx.Limits{}},
		{"매크로 확장자", "a.xlsm", "rejected", "macro", whole, xlsx.Limits{}},
		{"매크로 형식", "a.xlsx", "rejected", "macro", with("[Content_Types].xml",
			`<Types xmlns="`+typesNS+`"><Override PartName="/xl/workbook.xml" ContentType="application/vnd.ms-excel.sheet.macroEnabled.main+xml"/></Types>`), xlsx.Limits{}},
		{"암호화 문서", "a.xlsx", "rejected", "encrypted", encryptedPackage, xlsx.Limits{}},
		{"암호화 엔트리", "a.xlsx", "rejected", "encrypted", patch(whole, central+8, []byte{1, 0}), xlsx.Limits{}},
		{"구형 xls", "a.xls", "unsupported", "unsupported", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), xlsx.Limits{}},
		{"확장자만 xlsx인 구형", "a.xlsx", "unsupported", "unsupported", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), xlsx.Limits{}},
		{"DOCTYPE", "a.xlsx", "rejected", "unsupported", with("xl/worksheets/sheet1.xml",
			`<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]>`+worksheet(data(inline("A1", "&e;")))), xlsx.Limits{}},
		{"안 읽는 부품의 DOCTYPE", "a.xlsx", "rejected", "unsupported", with("xl/theme/theme1.xml", `<!DOCTYPE a><a/>`), xlsx.Limits{}},
		{"깊은 중첩", "a.xlsx", "rejected", "limit", sheet(strings.Repeat("<a>", 300) + strings.Repeat("</a>", 300)), xlsx.Limits{}},
		{"잘린 ZIP", "a.xlsx", "failed", "corrupt", whole[:len(whole)-30], xlsx.Limits{}},
		{"ZIP 아님", "a.xlsx", "failed", "corrupt", []byte("not a zip"), xlsx.Limits{}},
		{"깨진 XML", "a.xlsx", "failed", "corrupt", with("xl/worksheets/sheet1.xml", "<worksheet>"), xlsx.Limits{}},
		{"깨진 UTF-8", "a.xlsx", "failed", "corrupt", sheet(data(inline("A1", "\xff\xfe"))), xlsx.Limits{}},
		{"루트 밖 글자", "a.xlsx", "failed", "corrupt", with("xl/worksheets/sheet1.xml", worksheet(data(""))+"꼬리"), xlsx.Limits{}},
		{"CRC 불일치", "a.xlsx", "failed", "corrupt", patch(whole, central+16, []byte{1, 2, 3, 4}), xlsx.Limits{}},
		{"거짓 크기 머리말", "a.xlsx", "failed", "corrupt", patch(whole, central+24, binary.LittleEndian.AppendUint32(nil, 3)), xlsx.Limits{}},
		{"압축 폭탄", "a.xlsx", "rejected", "limit", bomb, xlsx.Limits{}},
		{"해제 상한", "a.xlsx", "rejected", "limit", bomb, xlsx.Limits{UnzipBytes: 1 << 20, ZipRatio: 100000}},
		{"엔트리 상한", "a.xlsx", "rejected", "limit", whole, xlsx.Limits{ZipEntries: 2}},
		{"파일 상한", "a.xlsx", "rejected", "limit", whole, xlsx.Limits{FileBytes: 10}},
		{"겹친 병합", "a.xlsx", "failed", "corrupt", sheet(data("") + `<mergeCells><mergeCell ref="A1:B2"/><mergeCell ref="B2:C3"/></mergeCells>`), xlsx.Limits{}},
		{"거대한 병합", "a.xlsx", "rejected", "limit", sheet(data("") + `<mergeCells><mergeCell ref="A1:XFD1048576"/></mergeCells>`), xlsx.Limits{}},
		{"중복 셀", "a.xlsx", "failed", "corrupt", sheet(data(inline("A1", "a") + inline("A1", "b"))), xlsx.Limits{}},
		{"중복 값", "a.xlsx", "failed", "corrupt", sheet(data(`<c r="A1"><v>1</v><v>2</v></c>`)), xlsx.Limits{}},
		{"공유 문자열 번호", "a.xlsx", "failed", "corrupt", sheet(data(`<c r="A1" t="s"><v>9</v></c>`)), xlsx.Limits{}},
		{"행 불일치", "a.xlsx", "failed", "corrupt", sheet(data(inline("A2", "a"))), xlsx.Limits{}},
		{"중복 속성", "a.xlsx", "failed", "corrupt", sheet(data(`<c r="A1" r="B1"/>`)), xlsx.Limits{}},
		{"없는 시트 부품", "a.xlsx", "failed", "corrupt", with("xl/_rels/workbook.xml.rels", rels(rel{id: "rId1", kind: "worksheet", target: "worksheets/none.xml"})), xlsx.Limits{}},
		{"패키지 밖 관계", "a.xlsx", "rejected", "unsupported", with("xl/_rels/workbook.xml.rels", rels(rel{id: "rId1", kind: "worksheet", target: "../../x.xml"})), xlsx.Limits{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := roundTrip(t, xlsx.Reader{Limits: c.limits}, save(t, c.file, c.content))
			if doc.Status != c.status || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != c.reason || len(doc.Blocks) != 0 {
				t.Fatalf("%s %+v", doc.Status, doc.Gaps)
			}
		})
	}
	// 앞선 거부와 무관하게 다음 정상 문서는 읽는다.
	if doc := roundTrip(t, xlsx.Reader{}, save(t, "a.xlsx", whole)); doc.Status != "ok" || len(doc.Blocks) != 1 {
		t.Fatalf("%+v", doc)
	}
}

func TestSymlinkInputAndOutputGuard(t *testing.T) {
	real := save(t, "a.xlsx", pack(t, parts(data(inline("A1", "값")))))
	link := filepath.Join(filepath.Dir(real), "link.xlsx")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if doc := roundTrip(t, xlsx.Reader{}, link); doc.Status != "rejected" {
		t.Fatal(doc.Status)
	}
	other := filepath.Join(filepath.Dir(real), "same.json")
	if err := os.Link(real, other); err != nil {
		t.Skip(err)
	}
	if _, err := (xlsx.Reader{}).WriteJSON(context.Background(), model.SourceRef{}, real, other); err == nil {
		t.Fatal("원본을 덮어쓸 수 있음")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (xlsx.Reader{}).Read(ctx, model.SourceRef{}, real); err == nil {
		t.Fatal("취소를 무시함")
	}
}

// 읽지 않는 내용은 하나도 ok가 되지 않고, 값이 Detail에 남는다.
func TestNothingSilentlyLost(t *testing.T) {
	a1 := data(inline("A1", "값"))
	type files = map[string]string
	sheetRel := func(kind, part, content string) files {
		return files{"xl/worksheets/_rels/sheet1.xml.rels": rels(rel{id: "rId1", kind: kind, target: "../" + part}), "xl/" + part: content}
	}
	bookRel := func(kind, part, content string) files {
		return files{"xl/_rels/workbook.xml.rels": rels(rel{id: "rId1", kind: "worksheet", target: "worksheets/sheet1.xml"},
			rel{id: "rId2", kind: kind, target: part}), "xl/" + part: content}
	}
	shared := func(sst string) files {
		return bookRel("sharedStrings", "sharedStrings.xml", `<sst xmlns="`+mainNS+`">`+sst+`</sst>`)
	}
	cases := []struct {
		name, sheet, reason, keep string
		extra                     files
	}{
		{"빈 미지 요소", a1 + `<mystery/>`, "unknown_element", "", nil},
		{"셀 안 미지 요소", data(`<c r="A1"><v>1</v><x/></c>`), "unknown_element", "", nil},
		{"행 안 글자", `<sheetData><row r="1">흘린 글</row></sheetData>`, "unknown_element", "흘린 글", nil},
		{"설정 안 미지 요소", `<sheetViews><sheetView><y a=" 1 "/></sheetView></sheetViews>` + a1, "unknown_element", " 1 ", nil},
		{"모르는 속성", data(`<c r="A1" secret="비밀"><v>1</v></c>`), "unknown_element", "비밀", nil},
		{"모르는 셀 형식", data(`<c r="A1" t="z"><v>원문</v></c>`), "unsupported", "원문", nil},
		{"계산값 없는 공유 수식", data(`<c r="A1"><f t="shared" si="0"/></c>`), "unsupported", "shared", nil},
		{"값 객체", data(`<c r="A1" vm="7"><v>1</v></c>`), "embedded_object", "7", nil},
		{"확장 목록", a1 + `<extLst><ext uri="u"><sparkline>A1:B1</sparkline></ext></extLst>`, "unknown_element", "A1:B1", nil},
		{"머리글", a1 + `<headerFooter><oddHeader>&amp;C대외비 </oddHeader></headerFooter>`, "unsupported", "&C대외비 ", nil},
		{"유효성 검사", a1 + `<dataValidations><dataValidation sqref="B2" prompt="골라요"><formula1>"예,아니오"</formula1></dataValidation></dataValidations>`, "unsupported", `"예,아니오"`, nil},
		{"개체", a1 + `<oleObjects><oleObject progId="Doc"/></oleObjects>`, "embedded_object", "Doc", nil},
		{"배경 그림", a1 + `<picture r:id="rId9"/>`, "image", "rId9", nil},
		{"윗주", data(`<c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>0</v></c>`), "unsupported", "후리가나",
			shared(`<si><t>漢</t><rPh sb="0" eb="1"><t>후리가나</t></rPh></si>`)},
		{"참조 없는 공유 문자열", a1, "unsupported", " 남은 글 ", shared(`<si><t> 남은 글 </t></si>`)},
		{"메모", a1, "unsupported", " 메모 ", sheetRel("comments", "comments1.xml",
			`<comments xmlns="`+mainNS+`"><commentList><comment ref="A1"><text><t xml:space="preserve"> 메모 </t></text></comment></commentList></comments>`)},
		{"스레드 메모", a1, "unsupported", "답글", sheetRel("threadedComment", "threadedComments/t1.xml", `<T><t>답글</t></T>`)},
		{"피벗", a1, "unsupported", "합계", sheetRel("pivotTable", "pivotTables/p1.xml", `<pivotTableDefinition name="합계"/>`)},
		{"쿼리", a1, "external_ref", "질의", sheetRel("queryTable", "queryTables/q1.xml", `<queryTable name="질의"/>`)},
		{"VML 도형", a1, "embedded_object", "단추", sheetRel("vmlDrawing", "drawings/v.vml",
			`<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:schemas-microsoft-com:office:excel"><v:shape><v:textbox>단추</v:textbox><x:ClientData ObjectType="Button"/></v:shape></xml>`)},
		{"외부 통합 문서", a1, "external_ref", "캐시 값", bookRel("externalLink", "externalLinks/e1.xml", `<externalLink><v>캐시 값</v></externalLink>`)},
		{"연결", a1, "external_ref", "db", files{"xl/connections.xml": `<connections><connection name="db"/></connections>`}},
		{"모르는 부품", a1, "unknown_element", "숨은 글", files{"custom/data.xml": `<a>숨은 글</a>`}},
		{"남은 그림", a1, "image", "xl/media/x.png", files{"xl/media/x.png": "png"}},
		{"주인 없는 외부 관계", a1, "external_ref", "https://example.invalid/o",
			files{"xl/_rels/none.xml.rels": rels(rel{id: "r", kind: "image", target: "https://example.invalid/o", outside: true})}},
		{"관계 파일의 글자", a1, "unknown_element", "끼운 글", files{"xl/_rels/none.xml.rels": `<Relationships xmlns="` + pkgNS + `">끼운 글</Relationships>`}},
		{"안 읽는 부품의 처리 지시문", a1, "unsupported", "<?keep me?>", files{"xl/theme/theme1.xml": `<a><?keep me?></a>`}},
		{"그림 부품의 글자", a1, "unknown_element", "떠도는 글", sheetRel("drawing", "drawings/d.xml", `<wsDr>떠도는 글</wsDr>`)},
		{"메모 목록의 글자", a1, "unknown_element", "흘린 메모", sheetRel("comments", "comments1.xml",
			`<comments><commentList>흘린 메모</commentList></comments>`)},
		{"차트 시트", a1, "chart", "xl/chartsheets/c.xml", files{
			"xl/workbook.xml": `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS +
				`"><sheets><sheet name="S" sheetId="1" r:id="rId1"/><sheet name="C" sheetId="2" r:id="rId2"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels": rels(rel{id: "rId1", kind: "worksheet", target: "worksheets/sheet1.xml"},
				rel{id: "rId2", kind: "chartsheet", target: "chartsheets/c.xml"}),
			"xl/chartsheets/c.xml": `<chartsheet/>`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := parts(c.sheet)
			maps.Copy(p, c.extra)
			doc := roundTrip(t, xlsx.Reader{}, save(t, "a.xlsx", pack(t, p)))
			if doc.Status != "partial" || !slices.ContainsFunc(doc.Gaps, func(g model.Gap) bool {
				return g.Reason == c.reason && strings.Contains(g.Detail, c.keep)
			}) {
				t.Fatalf("%s %+v", doc.Status, doc.Gaps)
			}
		})
	}
}

// 흔한 편집기 정보와 서식은 partial을 만들지 않는다.
func TestOrdinaryFilesStayOK(t *testing.T) {
	p := parts(`<sheetPr><tabColor rgb="FF0000"/></sheetPr><sheetData><row r="1" spans="1:2" x14ac:dyDescent="0.3" xmlns:x14ac="http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac">` +
		`<c r="A1" t="str"><f>""</f><v></v></c><c t="inlineStr"><is><t>a_x000D_b_x005F_x0041_</t></is></c></row></sheetData>` +
		`<autoFilter ref="A1:B1"><filterColumn colId="0"><filters><filter val="a"/></filters></filterColumn></autoFilter>` +
		`<conditionalFormatting sqref="A1"><cfRule type="expression" priority="1"><formula>$A1&gt;0</formula></cfRule></conditionalFormatting>` +
		`<tableParts count="1"><tablePart r:id="rId1"/></tableParts>`)
	p["xl/workbook.xml"] = `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:x15ac="http://schemas.microsoft.com/office/spreadsheetml/2010/11/ac" xmlns:x15="http://schemas.microsoft.com/office/spreadsheetml/2010/11/main" mc:Ignorable="x15">` +
		`<fileVersion appName="xl"/><workbookPr/><mc:AlternateContent><mc:Choice Requires="x15"><x15ac:absPath url="C:\x\"/></mc:Choice></mc:AlternateContent>` +
		`<bookViews><workbookView/></bookViews><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets><definedNames><definedName name="범위"> S!$A$1 </definedName></definedNames>` +
		`<calcPr/><extLst><ext uri="u"><x15:workbookPr/></ext></extLst></workbook>`
	p["xl/worksheets/_rels/sheet1.xml.rels"] = rels(rel{id: "rId1", kind: "table", target: "../tables/table1.xml"})
	p["xl/tables/table1.xml"] = `<table xmlns="` + mainNS + `" displayName="표1" ref="A1:B1"><tableColumns><tableColumn><calculatedColumnFormula> [@a]*2 </calculatedColumnFormula></tableColumn></tableColumns></table>`
	p["docProps/core.xml"] = `<cp:coreProperties xmlns:cp="urn:cp" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title> 제목 </dc:title></cp:coreProperties>`
	p["_rels/.rels"] = rels(rel{id: "rId1", kind: "officeDocument", target: "xl/workbook.xml"},
		rel{id: "rId2", kind: "metadata/core-properties", target: "docProps/core.xml"})
	p["_rels/.rels"] = strings.Replace(p["_rels/.rels"], relNS+"/metadata/core-properties", pkgNS+"/metadata/core-properties", 1)
	doc := roundTrip(t, xlsx.Reader{}, save(t, "a.xlsx", pack(t, p)))
	if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Loc != "sheet[S]/B1" || doc.Blocks[0].Text != "a\rb_x0041_" || doc.Title != " 제목 " {
		t.Fatalf("%s %q %+v %+v", doc.Status, doc.Title, doc.Blocks, doc.Gaps)
	}
	for _, want := range []model.SourceValue{
		{Source: "definedName[1]", Value: " S!$A$1 "},
		{Source: "sheet[S]/conditionalFormatting/formula[1]", Value: "$A1>0"},
		{Source: "sheet[S]/table[1]", Value: "표1!A1:B1"},
		{Source: "sheet[S]/table[1]/text", Value: " [@a]*2 "},
	} {
		if !slices.Contains(doc.SourceValues, want) {
			t.Errorf("원본 값 없음: %+v in %+v", want, doc.SourceValues)
		}
	}
}

func TestEmptyAndLarge(t *testing.T) {
	doc := roundTrip(t, xlsx.Reader{}, save(t, "빈 문서.xlsx", pack(t, parts(`<sheetData/>`))))
	if doc.Status != "partial" || !slices.Equal(reasons(doc), []string{"empty"}) {
		t.Fatalf("%+v", doc)
	}
	var b strings.Builder
	b.WriteString("<sheetData>")
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&b, `<row r="%d">%s<c r="B%d"><v>%d</v></c></row>`, i, inline(fmt.Sprintf("A%d", i), strings.Repeat("긴 글 ", 20)), i, i*7919)
	}
	b.WriteString("</sheetData>")
	doc = roundTrip(t, xlsx.Reader{}, save(t, "큰 문서.xlsx", pack(t, parts(b.String()))))
	if doc.Status != "ok" || len(doc.Blocks) != 6000 || doc.Blocks[5998].Text != strings.Repeat("긴 글 ", 20) {
		t.Fatal(doc.Status, len(doc.Blocks), doc.Gaps)
	}
}
