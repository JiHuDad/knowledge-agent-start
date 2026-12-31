package docx_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/ingest/docx"
	"kl/internal/model"
)

const samples = "../../../samples/a"

var sampleNames = []string{"정비 절차서.docx", "복합 문서.docx", "손상 문서.docx"}

func expectation(t *testing.T, name string) model.Document {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(samples, "expected/read/docs", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc model.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// difference는 설계 5절의 여섯 수다.
type difference struct{ missing, extra, text, place, unreported, wrong int }

func normalize(s string) string {
	s = norm.NFC.String(strings.ReplaceAll(s, "\r\n", "\n"))
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' && space {
			continue
		}
		space = r == ' '
		b.WriteRune(r)
	}
	return b.String()
}

func compare(want, got model.Document) (d difference) {
	position := map[string]int{}
	for i, b := range got.Blocks {
		position[b.Loc] = i
	}
	matched := map[string]bool{}
	last := -1
	for _, w := range want.Blocks {
		i, ok := position[w.Loc]
		if !ok || matched[w.Loc] {
			d.missing++
			continue
		}
		matched[w.Loc] = true
		g := got.Blocks[i]
		if normalize(g.Text) != normalize(w.Text) || g.Kind != w.Kind || !slices.Equal(g.Headings, w.Headings) {
			d.text++
		}
		if !slices.Equal(g.AttachedTo, w.AttachedTo) || i < last || g.RowSpan != w.RowSpan || g.ColSpan != w.ColSpan || g.Hidden != w.Hidden ||
			g.ListDepth != w.ListDepth || !slices.Equal(g.ParagraphDepths, w.ParagraphDepths) {
			d.place++
		}
		last = i
	}
	d.extra = len(got.Blocks) - len(matched)
	open := map[string]int{}
	for _, g := range got.Gaps {
		open[g.Loc+"\x00"+g.Reason]++
	}
	for _, w := range want.Gaps {
		if key := w.Loc + "\x00" + w.Reason; open[key] > 0 {
			open[key]--
		} else {
			d.unreported++
		}
	}
	for _, n := range open {
		d.wrong += n
	}
	return d
}

func read(t *testing.T, path string, ref model.SourceRef) model.Document {
	t.Helper()
	doc, err := docx.Reader{}.Read(context.Background(), ref, path)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func dump(d model.Document) string {
	b, _ := json.MarshalIndent(d, "", " ")
	return string(b)
}

func TestSamples(t *testing.T) {
	for _, name := range sampleNames {
		t.Run(name, func(t *testing.T) {
			want := expectation(t, name)
			path := filepath.Join(samples, "docs", name)
			got := read(t, path, want.Ref)
			if d := compare(want, got); d != (difference{}) {
				t.Fatalf("차이 %+v\n%s", d, dump(got))
			}
			if got.Status != want.Status || fmt.Sprint(got.Ignored) != fmt.Sprint(want.Ignored) || got.Title != want.Title {
				t.Fatalf("status/ignored/title\n%s", dump(got))
			}
			if !slices.Equal(got.SourceValues, want.SourceValues) {
				t.Fatalf("source_values: %q", got.SourceValues)
			}
			for i, b := range want.Blocks {
				if got.Blocks[i].Text != b.Text {
					t.Fatalf("원문 변형: %q", got.Blocks[i].Text)
				}
			}
			for _, w := range want.Gaps {
				if !slices.ContainsFunc(got.Gaps, func(g model.Gap) bool {
					return g.Loc == w.Loc && g.Reason == w.Reason && strings.Contains(g.Detail, w.Detail)
				}) {
					t.Fatalf("누락 내용 없음: %+v\n%s", w, dump(got))
				}
			}
			out := filepath.Join(t.TempDir(), "결과 "+name+".json")
			if _, err := (docx.Reader{}).WriteJSON(context.Background(), want.Ref, path, out); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestComparatorRejects(t *testing.T) {
	want := expectation(t, "복합 문서.docx")
	for name, change := range map[string]func(*model.Document){
		"블록 삭제": func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"글자 변경": func(d *model.Document) { d.Blocks[0].Text = "누락 확안" },
		"누락 삭제": func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"위치 변경": func(d *model.Document) { d.Blocks[3].Loc = "body/p[4]" },
		"순서 변경": func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
	} {
		got := expectation(t, "복합 문서.docx")
		change(&got)
		if compare(want, got) == (difference{}) {
			t.Errorf("%s: 비교기가 통과시킴", name)
		}
	}
}

// 설계 5절 5항: 원본 XML의 모든 글자 노드는 블록, 누락 Detail, 원본 값 중 어딘가에 있어야 한다.
func TestEveryTextIsSomewhere(t *testing.T) {
	for _, name := range sampleNames[:2] {
		path := filepath.Join(samples, "docs", name)
		doc := read(t, path, model.SourceRef{})
		var all strings.Builder
		for _, b := range doc.Blocks {
			all.WriteString(b.Text + "\n")
		}
		for _, g := range doc.Gaps {
			all.WriteString(g.Detail + "\n")
		}
		for _, v := range doc.SourceValues {
			all.WriteString(v.Value + "\n")
		}
		z, err := zip.OpenReader(path)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		count := 0
		for _, f := range z.File {
			if !strings.HasSuffix(f.Name, ".xml") {
				continue
			}
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			dec := xml.NewDecoder(r)
			inText := false
			for {
				tok, err := dec.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				switch v := tok.(type) {
				case xml.StartElement:
					inText = v.Name.Local == "t" || v.Name.Local == "delText"
				case xml.EndElement:
					inText = false
				case xml.CharData:
					if inText {
						count++
						if !strings.Contains(all.String(), string(v)) {
							t.Errorf("%s %s: 글자 유실 %q", name, f.Name, v)
						}
					}
				}
			}
			r.Close()
		}
		if count < 5 {
			t.Fatalf("글자 노드를 모으지 못함: %d", count)
		}
	}
}

// ── 직접 만든 작은 문서 ──

const (
	ns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"`
	rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

type entry struct {
	name, data string
	mode       os.FileMode
	flags      uint16
}

func relations(items ...string) string {
	var b strings.Builder
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 0; i+2 < len(items); i += 3 {
		fmt.Fprintf(&b, `<Relationship Id="%s" Type="%s%s" Target="%s"/>`, items[i], rel, items[i+1], items[i+2])
	}
	return b.String() + "</Relationships>"
}

func contentTypes(extra string) entry {
	return entry{name: "[Content_Types].xml",
		data: `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` + extra + `</Types>`}
}

func basic(body string, extra ...entry) []entry {
	return append([]entry{
		contentTypes(""),
		{name: "_rels/.rels", data: relations("rId1", "officeDocument", "word/document.xml")},
		{name: "word/document.xml", data: `<w:document ` + ns + `><w:body>` + body + `</w:body></w:document>`},
	}, extra...)
}

func build(t *testing.T, name string, entries []entry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Flags: e.flags}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, e.data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return path
}

func para(s string) string { return `<w:p><w:r><w:t xml:space="preserve">` + s + `</w:t></w:r></w:p>` }

func gapKeys(d model.Document) (out []string) {
	for _, g := range d.Gaps {
		out = append(out, g.Loc+" "+g.Reason)
	}
	slices.Sort(out)
	return out
}

// 흔한 Word 서식·표식만으로는 partial이 되지 않는다.
func TestCommonFormattingStaysOK(t *testing.T) {
	body := `<w:p w:rsidR="00A1" w:rsidRDefault="00A1" w14:paraId="1A" w14:textId="2B"><w:pPr><w:keepNext/><w:tabs><w:tab w:val="left" w:pos="100"/></w:tabs>` +
		`<w:pBdr><w:bottom w:val="single" w:sz="4" w:space="1" w:color="auto"/></w:pBdr><w:shd w:val="clear" w:fill="FFFF00"/><w:ind w:left="100" w:hanging="50"/>` +
		`<w:rPr><w:lang w:val="en-US" w:eastAsia="ko-KR"/></w:rPr></w:pPr><w:proofErr w:type="spellStart"/><w:bookmarkStart w:id="0" w:name="_Toc1"/>` +
		`<w:r w:rsidRPr="00B2"><w:rPr><w:rStyle w:val="x"/><w:rFonts w:ascii="Arial" w:eastAsiaTheme="minorEastAsia"/><w:i/><w:iCs/><w:u w:val="single"/>` +
		`<w:color w:val="FF0000" w:themeColor="accent1"/><w:highlight w:val="yellow"/><w:noProof/><w14:ligatures w14:val="standardContextual"/>` +
		`<w14:shadow w14:blurRad="1"><w14:schemeClr w14:val="dk1"/></w14:shadow></w:rPr><w:lastRenderedPageBreak/><w:t>가</w:t><w:tab/><w:t>나</w:t><w:br/><w:t>다</w:t></w:r>` +
		`<w:bookmarkEnd w:id="0"/><w:proofErr w:type="spellEnd"/></w:p>` +
		`<w:sdt><w:sdtPr><w:id w:val="1"/><w:docPartObj><w:docPartGallery w:val="Table of Contents"/><w:docPartUnique/></w:docPartObj></w:sdtPr><w:sdtEndPr/><w:sdtContent>` + para("목차") + `</w:sdtContent></w:sdt>` +
		`<w:tbl><w:tblPr><w:tblStyle w:val="a"/><w:tblLook w:val="04A0" w:firstRow="1"/><w:tblBorders><w:insideH w:val="single"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="1"/></w:tblGrid>` +
		`<w:tr w:rsidR="1" w14:paraId="3C"><w:tblPrEx><w:tblCellMar/></w:tblPrEx><w:trPr><w:cantSplit/><w:trHeight w:val="1"/><w:tblHeader/></w:trPr><w:tc><w:tcPr><w:tcW w:w="1" w:type="dxa"/><w:vAlign w:val="center"/></w:tcPr>` + para("칸") + `</w:tc></w:tr></w:tbl>` +
		`<w:sectPr w:rsidR="1"><w:pgMar w:top="1" w:header="2"/><w:cols w:space="3"/><w:docGrid w:linePitch="360"/></w:sectPr>`
	extra := []entry{
		{name: "word/_rels/document.xml.rels", data: relations("rId1", "styles", "styles.xml", "rId2", "settings", "settings.xml",
			"rId3", "fontTable", "fontTable.xml", "rId4", "theme", "theme/theme1.xml", "rId5", "customXml", "../customXml/item1.xml")},
		{name: "word/styles.xml", data: `<w:styles ` + ns + `/>`},
		{name: "word/settings.xml", data: `<w:settings ` + ns + `/>`},
		{name: "word/fontTable.xml", data: `<w:fonts ` + ns + `/>`},
		{name: "word/theme/theme1.xml", data: `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"/>`},
		{name: "customXml/item1.xml", data: `<b:Sources xmlns:b="http://schemas.openxmlformats.org/officeDocument/2006/bibliography"/>`},
	}
	doc := read(t, build(t, "서식.docx", basic(body, extra...)), model.SourceRef{})
	if doc.Status != "ok" || len(doc.Blocks) != 3 || doc.Blocks[0].Text != "가\t나\n다" {
		t.Fatal(dump(doc))
	}
}

func TestContentRules(t *testing.T) {
	cell := func(pr, body string) string { return `<w:tc><w:tcPr>` + pr + `</w:tcPr>` + body + `</w:tc>` }
	list := `<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="3"/></w:numPr></w:pPr><w:r><w:t>목록</w:t></w:r></w:p>`
	body := `<w:tbl><w:tr><w:trPr><w:gridBefore w:val="1"/></w:trPr>` + cell(``, para("앞")+list) +
		cell(`<w:vMerge w:val="restart"/><w:gridSpan w:val="2"/>`, `<w:tbl><w:tr>`+cell(``, para("안쪽"))+`</w:tr></w:tbl>`+para("바깥")) + `</w:tr>` +
		`<w:tr>` + cell(``, para("x")) + cell(``, para("y")) + cell(`<w:vMerge/><w:gridSpan w:val="2"/>`, para("가려진 값")) + `</w:tr></w:tbl>` +
		`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>제목</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t xml:space="preserve">   </w:t></w:r></w:p>` +
		`<w:moveFrom w:id="1">` + para("옮긴 글") + `</w:moveFrom>` +
		`<w:p><w:r><w:t>값</w:t><w:sym w:font="Wingdings" w:char="F0FC"/></w:r></w:p>` +
		`<w:p><w:fldSimple w:instr=" INCLUDEPICTURE http://example.invalid/x "><w:r><w:t>결과</w:t></w:r></w:fldSimple></w:p>`
	doc := read(t, build(t, "규칙.docx", basic(body)), model.SourceRef{})
	var got []string
	for _, b := range doc.Blocks {
		got = append(got, fmt.Sprintf("%s|%s|%q|%d,%d|%v", b.Loc, b.Kind, b.Text, b.RowSpan, b.ColSpan, b.ParagraphDepths))
	}
	want := []string{
		`body/tbl[1]/r[1]/c[2]|table_cell|"앞\n목록"|0,0|[0 2]`,
		`body/tbl[1]/r[1]/c[3]|table_cell|"바깥"|2,2|[]`,
		`body/tbl[1]/r[1]/c[3]/tbl[1]/r[1]/c[1]|table_cell|"안쪽"|0,0|[]`,
		`body/tbl[1]/r[2]/c[1]|table_cell|"x"|0,0|[]`,
		`body/tbl[1]/r[2]/c[2]|table_cell|"y"|0,0|[]`,
		`body/p[1]|heading1|"제목"|0,0|[]`,
		`body/p[3]|paragraph|"값"|0,0|[]`,
		`body/p[4]|paragraph|"결과"|0,0|[]`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s\n%s", strings.Join(got, "\n"), dump(doc))
	}
	gaps := []string{"body deleted_text", "body/p[3] unsupported", "body/p[4] external_ref", "body/tbl[1]/r[2]/c[3] unsupported"}
	if !slices.Equal(gapKeys(doc), gaps) {
		t.Fatal(dump(doc))
	}
}

// 모르는 것은 내용이 비어 있어도 조용히 사라지지 않는다.
func TestNothingSilent(t *testing.T) {
	for name, c := range map[string]struct{ body, gap string }{
		"빈 미지 요소":   {`<w:p><w:r><w:t>a</w:t></w:r><w:zzz/></w:p>`, "body/p[1] unknown_element"},
		"실행 안 미지":   {`<w:p><w:r><w:zzz/><w:t>a</w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"글자 안 요소":   {`<w:p><w:r><w:t>a<w:zzz/></w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"문단 미지 속성":  {`<w:p w:zzz="1"><w:r><w:t>a</w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"표 미지 속성":   {`<w:tbl zzz="1"><w:tr><w:tc>` + para("a") + `</w:tc></w:tr></w:tbl>`, "body/tbl[1] unknown_element"},
		"행 미지 속성":   {`<w:tbl><w:tr zzz="1"><w:tc>` + para("a") + `</w:tc></w:tr></w:tbl>`, "body/tbl[1]/r[1] unknown_element"},
		"서식 안 미지":   {`<w:p><w:pPr><w:zzz/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"서식 안 글자":   {`<w:p><w:pPr>숨김</w:pPr><w:r><w:t>a</w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"문단 안 글자":   {`<w:p>맨 글자<w:r><w:t>a</w:t></w:r></w:p>`, "body/p[1] unknown_element"},
		"처리 지시문":    {`<?x y?>` + para("a"), "document unknown_element"},
		"그룹 도형":     {`<w:p><w:r><w:t>a</w:t><w:drawing><wp:inline/></w:drawing></w:r></w:p>`, "body/p[1] diagram"},
		"구분선 각주":    {para("a"), "footnote unknown_element"},
		"없는 각주":     {`<w:p><w:r><w:t>a</w:t><w:footnoteReference w:id="9"/></w:r></w:p>`, "body/p[1] attachment_missing"},
		"빈 문서":      {`<w:p/>`, "document empty"},
		"본문의 다른 요소": {para("a") + `<w:zzz>글</w:zzz>`, "body unknown_element"},
	} {
		t.Run(name, func(t *testing.T) {
			entries := basic(c.body)
			if name == "구분선 각주" {
				entries = basic(c.body,
					entry{name: "word/_rels/document.xml.rels", data: relations("rId1", "footnotes", "footnotes.xml")},
					entry{name: "word/footnotes.xml", data: `<w:footnotes ` + ns + `><w:footnote w:id="0" w:type="separator"><w:p><w:zzz/></w:p></w:footnote></w:footnotes>`})
			}
			doc := read(t, build(t, "a.docx", entries), model.SourceRef{})
			if doc.Status != "partial" || !slices.Equal(gapKeys(doc), []string{c.gap}) {
				t.Fatal(dump(doc))
			}
		})
	}
}

func TestUnreferencedPartsAndComments(t *testing.T) {
	doc := read(t, build(t, "a.docx", basic(`<!--메모-->`+para("a"),
		entry{name: "word/glossary/document.xml", data: `<w:glossaryDocument ` + ns + `><w:t>상용구</w:t></w:glossaryDocument>`})), model.SourceRef{})
	if !slices.Equal(gapKeys(doc), []string{"document unsupported"}) || !strings.Contains(doc.Gaps[0].Detail, "상용구") || doc.Ignored["#comment"] != 1 {
		t.Fatal(dump(doc))
	}
}

func TestRefusals(t *testing.T) {
	ok := para("a")
	with := func(e entry) []entry { return basic(ok, e) }
	bomb := entry{name: "word/media/big.bin", data: strings.Repeat("0", 4<<20)}
	cases := map[string]struct {
		file           string
		entries        []entry
		limits         docx.Limits
		status, reason string
	}{
		"경로 이탈":      {"a.docx", with(entry{name: "../x.xml"}), docx.Limits{}, "rejected", "unsupported"},
		"절대 경로":      {"a.docx", with(entry{name: "/x.xml"}), docx.Limits{}, "rejected", "unsupported"},
		"Windows 경로": {"a.docx", with(entry{name: `word\x.xml`}), docx.Limits{}, "rejected", "unsupported"},
		"심볼릭 링크":     {"a.docx", with(entry{name: "word/l", data: "/etc/passwd", mode: os.ModeSymlink | 0o777}), docx.Limits{}, "rejected", "unsupported"},
		"암호 엔트리":     {"a.docx", with(entry{name: "word/e", flags: 1}), docx.Limits{}, "rejected", "encrypted"},
		"매크로 파일":     {"a.docx", with(entry{name: "word/vbaProject.bin"}), docx.Limits{}, "rejected", "macro"},
		"매크로 형식": {"a.docx", append(basic(ok)[1:], contentTypes(`<Override PartName="/word/document.xml" ContentType="application/vnd.ms-word.document.macroEnabled.main+xml"/>`)),
			docx.Limits{}, "rejected", "macro"},
		"docm 확장자": {"a.docm", basic(ok), docx.Limits{}, "rejected", "macro"},
		"DOCTYPE":  {"a.docx", with(entry{name: "word/x.xml", data: `<!DOCTYPE a [<!ENTITY e SYSTEM "file:///etc/passwd">]><a>&e;</a>`}), docx.Limits{}, "rejected", "unsupported"},
		"XML 손상":   {"a.docx", with(entry{name: "word/x.xml", data: `<a><b></a>`}), docx.Limits{}, "failed", "corrupt"},
		"중복 속성":    {"a.docx", basic(`<w:p w:a="1" w:a="2"/>`), docx.Limits{}, "failed", "corrupt"},
		"깨진 UTF-8": {"a.docx", basic(para("\xff")), docx.Limits{}, "failed", "corrupt"},
		"깊은 중첩":    {"a.docx", basic(strings.Repeat("<w:sdt>", 400) + strings.Repeat("</w:sdt>", 400)), docx.Limits{}, "rejected", "limit"},
		"본문 없음":    {"a.docx", []entry{contentTypes("")}, docx.Limits{}, "failed", "corrupt"},
		"중복 엔트리":   {"a.docx", with(entry{name: "WORD/document.xml"}), docx.Limits{}, "failed", "corrupt"},
		"패키지 밖 관계": {"a.docx", with(entry{name: "word/_rels/document.xml.rels", data: relations("rId1", "image", "../../x")}), docx.Limits{}, "rejected", "unsupported"},
		"파일 크기":    {"a.docx", basic(ok), docx.Limits{FileBytes: 10}, "rejected", "limit"},
		"해제 크기":    {"a.docx", with(bomb), docx.Limits{UnzipBytes: 1 << 20}, "rejected", "limit"},
		"압축비":      {"a.docx", with(bomb), docx.Limits{}, "rejected", "limit"},
		"엔트리 수":    {"a.docx", basic(ok), docx.Limits{ZipEntries: 2}, "rejected", "limit"},
		"구형 .doc":  {"a.doc", basic(ok), docx.Limits{}, "unsupported", "unsupported"},
		"다른 확장자":   {"a.txt", basic(ok), docx.Limits{}, "unsupported", "unsupported"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := build(t, c.file, c.entries)
			doc, err := docx.Reader{Limits: c.limits}.Read(context.Background(), model.SourceRef{}, path)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Status != c.status || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != c.reason || len(doc.Blocks) != 0 {
				t.Fatal(dump(doc))
			}
			// 거부 결과도 독립 검증을 통과해야 한다.
			saved, _ := json.Marshal(doc)
			if err := (docx.Reader{Limits: c.limits}).Verify(context.Background(), model.SourceRef{}, path, saved); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, c := range map[string]struct{ data, status, reason string }{
		"구형 바이너리": {"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1....", "unsupported", "unsupported"},
		"암호화":     {"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00", "rejected", "encrypted"},
		"ZIP 아님":  {"hello", "failed", "corrupt"},
		"빈 파일":    {"", "failed", "corrupt"},
	} {
		path := filepath.Join(t.TempDir(), "원본.docx")
		os.WriteFile(path, []byte(c.data), 0o600)
		doc := read(t, path, model.SourceRef{})
		if doc.Status != c.status || doc.Gaps[0].Reason != c.reason {
			t.Errorf("%s: %s", name, dump(doc))
		}
	}
}

// 거짓 크기 머리말은 실제로 푼 바이트 기준으로 거른다.
func TestLyingSizeHeader(t *testing.T) {
	path := build(t, "a.docx", basic(para(strings.Repeat("가", 1000))))
	data, _ := os.ReadFile(path)
	at := strings.LastIndex(string(data), "PK\x01\x02")
	copy(data[at+24:at+28], []byte{1, 0, 0, 0})
	os.WriteFile(path, data, 0o600)
	if doc := read(t, path, model.SourceRef{}); doc.Status != "failed" {
		t.Fatal(dump(doc))
	}
}

func TestLargeAndSpacedPath(t *testing.T) {
	var body strings.Builder
	for i := range 20000 {
		body.WriteString(para("문단 " + strconv.Itoa(i)))
	}
	built := build(t, "a.docx", basic(body.String()))
	dir := filepath.Join(t.TempDir(), "점.있는 폴더 이름")
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "큰 문서.DOCX")
	data, _ := os.ReadFile(built)
	os.WriteFile(path, data, 0o600)
	doc := read(t, path, model.SourceRef{})
	if doc.Status != "ok" || len(doc.Blocks) != 20000 || doc.Blocks[19999].Loc != "body/p[20000]" {
		t.Fatal(doc.Status, len(doc.Blocks))
	}
}

func TestCanceledAndMissing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (docx.Reader{}).Read(ctx, model.SourceRef{}, "x.docx"); err == nil {
		t.Fatal("취소를 무시함")
	}
	if _, err := (docx.Reader{}).Read(context.Background(), model.SourceRef{}, filepath.Join(t.TempDir(), "없음.docx")); err == nil {
		t.Fatal("없는 파일")
	}
}

func TestPackageImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			if p, _ := strconv.Unquote(spec.Path.Value); p == "kl/internal/xmlverify" {
				t.Errorf("%s: 읽기가 xmlverify를 import함", file)
			}
		}
	}
}

func TestVerifyRejectsGapTampering(t *testing.T) {
	path := filepath.Join(samples, "docs", "복합 문서.docx")
	ref := expectation(t, "복합 문서.docx").Ref
	good := read(t, path, ref)
	for name, change := range map[string]func(*model.Document){
		"누락 삭제":   func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"누락 중복":   func(d *model.Document) { d.Gaps = append(d.Gaps, d.Gaps[0]) },
		"위치":      func(d *model.Document) { d.Gaps[1].Loc = "body/p[1]" },
		"이유":      func(d *model.Document) { d.Gaps[1].Reason = "image" },
		"삭제 글 공백": func(d *model.Document) { d.Gaps[1].Detail = "지운 글" },
		"출처 삭제":   func(d *model.Document) { d.Gaps[0].Sources = d.Gaps[0].Sources[1:] },
		"ok로":     func(d *model.Document) { d.Status, d.Gaps = "ok", []model.Gap{} },
		"삭제 글 부활": func(d *model.Document) { d.Blocks[2].Text += " 지운 글 " },
	} {
		var d model.Document
		b, _ := json.Marshal(good)
		json.Unmarshal(b, &d)
		change(&d)
		saved, _ := json.Marshal(d)
		if (docx.Reader{}).Verify(context.Background(), ref, path, saved) == nil {
			t.Errorf("%s: 통과함", name)
		}
	}
}

func TestAttachedToByKindAndID(t *testing.T) {
	body := `<w:p><w:commentRangeStart w:id="9"/><w:r><w:t>본문</w:t><w:endnoteReference w:id="9"/></w:r><w:commentRangeEnd w:id="9"/></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>칸</w:t><w:commentReference w:id="9"/><w:footnoteReference w:id="9"/><w:footnoteReference w:id="9"/></w:r></w:p></w:tc></w:tr></w:tbl>`
	entries := basic(body, entry{name: "word/_rels/document.xml.rels", data: relations("a", "endnotes", "endnotes.xml", "b", "footnotes", "footnotes.xml", "c", "comments", "comments.xml")})
	for _, kind := range []string{"footnote", "endnote", "comment"} {
		entries = append(entries, entry{name: "word/" + kind + "s.xml", data: fmt.Sprintf(`<w:%[1]ss %[2]s><w:%[1]s w:id="9">%[3]s</w:%[1]s></w:%[1]ss>`, kind, ns, para(kind))})
	}
	path := build(t, "메모 위치.docx", entries)
	doc := read(t, path, model.SourceRef{Path: "메모 위치.docx"})
	const p, cell = "body/p[1]", "body/tbl[1]/r[1]/c[1]"
	if doc.Status != "ok" || len(doc.Blocks) != 5 {
		t.Fatal(dump(doc))
	}
	for i, want := range [][]string{{cell}, {p}, {p, cell}} {
		if !slices.Equal(doc.Blocks[i+2].AttachedTo, want) {
			t.Fatal(dump(doc))
		}
	}
	doc.Blocks[2].AttachedTo = []string{p}
	if err := (docx.Reader{}).Verify(context.Background(), doc.Ref, path, []byte(dump(doc))); err == nil {
		t.Fatal("accepted wrong parent")
	}
}

func TestT212RowHeader(t *testing.T) {
	row := func(attr string) string {
		return "<w:tr><w:trPr><w:tblHeader " + attr + "/></w:trPr><w:tc><w:tcPr><w:gridSpan w:val=\"2\"/></w:tcPr>" + para("항목") + "</w:tc></w:tr>"
	}
	path := build(t, "머리글.docx", basic("<w:tbl>"+row("")+row(`w:val="0"`)+"</w:tbl>"))
	d := read(t, path, model.SourceRef{})
	if len(d.Blocks) != 2 || d.Blocks[0].Header != "col" || d.Blocks[0].ColSpan != 2 || d.Blocks[1].Header != "" {
		t.Fatal(d)
	}
	for _, tamper := range []bool{false, true} {
		if tamper {
			d.Blocks[0].Header = ""
		}
		raw, _ := json.Marshal(d)
		if err := (docx.Reader{}).Verify(context.Background(), d.Ref, path, raw); (err != nil) != tamper {
			t.Fatal(err, tamper)
		}
	}
}
