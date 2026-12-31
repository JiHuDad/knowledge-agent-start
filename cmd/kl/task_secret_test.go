package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/model"
	"kl/internal/validate"
)

func tableArchive(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	main, kind := "word/document.xml", "wordprocessingml.document"
	if entries["ppt/presentation.xml"] != "" {
		main, kind = "ppt/presentation.xml", "presentationml.presentation"
	} else if entries[main] == "" {
		main, kind = "xl/workbook.xml", "spreadsheetml.sheet"
	}
	entries["[Content_Types].xml"] = fmt.Sprintf(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/%s" ContentType="application/vnd.openxmlformats-officedocument.%s.main+xml"/></Types>`, main, kind)
	entries["_rels/.rels"] = fmt.Sprintf(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="%s"/></Relationships>`, main)
	for name, data := range entries {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTaskSecretTables(t *testing.T) {
	x := taskSample(t, 0)
	x.configure(t, "internal", "A")
	src := filepath.Join(x.root, "원본")
	value := "가상" + "보호값"
	rows := [][]string{{"계정 목록", "상단값"}, {"계정", "비밀번호"}, {"admin", value}}
	var word, sheet, html, md, slide strings.Builder
	for i, row := range rows {
		slide.WriteString("<a:tr>")
		word.WriteString("<w:tr>")
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		html.WriteString("<tr>")
		for j, v := range row {
			fmt.Fprintf(&slide, "<a:tc><a:txBody><a:p><a:r><a:t>%s</a:t></a:r></a:p></a:txBody></a:tc>", v)
			fmt.Fprintf(&word, "<w:tc><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:tc>", v)
			fmt.Fprintf(&sheet, `<c r="%c%d" t="inlineStr"><is><t>%s</t></is></c>`, 'A'+j, i+1, v)
			fmt.Fprintf(&html, "<td>%s</td>", v)
		}
		slide.WriteString("</a:tr>")
		word.WriteString("</w:tr>")
		sheet.WriteString("</row>")
		html.WriteString("</tr>")
		fmt.Fprintf(&md, "| %s | %s |\n", row[0], row[1])
		if i == 0 {
			md.WriteString("| --- | --- |\n")
		}
	}
	write(t, filepath.Join(src, "표.md"), []byte(md.String()))
	write(t, filepath.Join(src, "표.xhtml"), []byte("<table><tbody>"+html.String()+"</tbody></table>"))
	write(t, filepath.Join(src, "표.docx"), tableArchive(t, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl>` + word.String() + "</w:tbl></w:body></w:document>",
	}))
	write(t, filepath.Join(src, "표.xlsx"), tableArchive(t, map[string]string{
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="목록" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + sheet.String() + "</sheetData></worksheet>",
	}))
	write(t, filepath.Join(src, "표.pptx"), tableArchive(t, map[string]string{
		"ppt/presentation.xml":            `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="2" name="table"/></p:nvGraphicFramePr><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl>` + slide.String() + `</a:tbl></a:graphicData></a:graphic></p:graphicFrame></p:spTree></p:cSld></p:sld>`,
	}))
	write(t, filepath.Join(src, "표.csv"), []byte("계정,비밀번호\nadmin,"+value+"\nguest,"+value+"2\n"))
	write(t, filepath.Join(src, "중간.csv"), []byte("비공개열,공개열\nAPI Token,"+value+"\n"+value+",유지값\n"))
	x.readTables(t)
	for _, action := range []string{"make", "check", "run"} {
		x.invoke(t, 1, action)
		s := x.summary(t)
		if len(s.Orders) != 0 || len(s.Skipped) != 42 || s.UnusedCount != 0 || len(s.States) != 9 {
			t.Fatalf("orders %d skipped %d unused %d states %d", len(s.Orders), len(s.Skipped), s.UnusedCount, len(s.States))
		}
		for _, st := range s.States {
			if st.Phase != "partial" || len(st.UnusedBlocks) != 0 {
				t.Fatal("missing partial status or stray unused cells")
			}
		}
		for _, sk := range s.Skipped {
			if sk.Reason != "secret" || sk.Loc == "" || sk.Ref.Source == "" || sk.Ref.Path == "" {
				t.Fatal("incomplete exclusion")
			}
		}
		x.noSecret(t, value, "비밀번호", "상단값", "비공개열", "API Token", "admin", "guest", "유지값", "계정 목록")
		x.calls(t, "")
	}
}

func (x *taskFixture) readTables(t *testing.T) {
	t.Helper()
	out := filepath.Join(x.root, "읽기")
	readConfig := filepath.Join(x.root, "read.yaml")
	write(t, readConfig, []byte(config("  - {name: docs, type: folder, path: 원본}\n  - {name: csv, type: csv, path: 원본}\n")))
	if code, _, diag := kl("read", "--config", readConfig, "--out", out); code > 1 {
		t.Fatal(diag)
	}
	x.docs = filepath.Join(out, "read")
}

func (x taskFixture) noSecret(t *testing.T, values ...string) {
	t.Helper()
	for _, pattern := range []string{"report.*", "*/order*.md", "*/order.json", "*/state.json"} {
		paths, err := filepath.Glob(filepath.Join(x.work, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			data := taskBytes(t, path)
			for i, value := range values {
				if bytes.Contains(data, []byte(value)) {
					t.Errorf("%s leaked value %d", filepath.Base(path), i)
				}
			}
		}
	}
}

func TestTaskSecretOmissionsAndRetry(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "external", "bad")
	marker := "합성" + "제외문구"
	forms := []string{
		"**비밀번호**: %s", "`password`: %s", "**Password:** %s", "비밀번호\u00a0: %s", "비밀번호\u3000: %s",
		"password := %q", "'password' => '%s'", "password == %q", "password=abc,%s", "비밀번호: abc;%s", "ＰＡＳＳＷＯＲＤ：%s",
	}
	for i, form := range forms {
		x.appendBlocks(t, model.Block{Kind: "paragraph", Loc: fmt.Sprintf("body/p[%d]", i+90), Text: fmt.Sprintf(form, marker)})
	}
	x.appendBlocks(t, model.Block{Kind: "heading", Loc: "h", Text: "**비밀**번호 " + marker},
		model.Block{Kind: "list", Loc: "next", Text: "공개 목록", Headings: []string{"**비밀**번호 " + marker, "To\u200bKen " + marker, "공개 제목", "010-" + "1234-5678"}})
	x.invoke(t, 1, "make")
	x.noSecret(t, marker, "비밀번호", "password", "010-1234")
	x.invoke(t, 1, "run", "--confirm-orders")
	x.calls(t, "badbadbad")
	s := x.summary(t)
	if len(s.Orders) != 1 || len(s.Skipped) != len(forms)+1 {
		t.Fatal("incorrect omissions")
	}
	for _, sk := range s.Skipped {
		if sk.Reason != "secret" || sk.Ref.Source == "" || sk.Ref.Path == "" || sk.Loc == "" || sk.Ref.SHA256 != "" || sk.Ref.Revision != "" {
			t.Fatal("unsafe or incomplete exclusion report")
		}
	}
	o := s.Orders[0]
	st := s.States[o.ID]
	if st.Phase != "partial" || st.Attempts != 3 || len(st.ItemIDs) != 1 {
		t.Fatal("retry result")
	}
	want := []string{"공개 제목", "[가림:phone]"}
	if !slices.Equal(o.Blocks[len(o.Blocks)-1].Headings, want) || !slices.Equal(st.UnusedBlocks[len(st.UnusedBlocks)-1].Headings, want) {
		t.Fatal("incorrect headings")
	}
	for _, name := range []string{"order-1.md", "order-2.md", "order-3.md", "order.json", "state.json"} {
		if !bytes.Contains(taskBytes(t, filepath.Join(x.work, o.ID, name)), []byte("공개 목록")) {
			t.Fatal(name)
		}
	}
	x.noSecret(t, marker, "비밀번호", "password", "010-1234")
}

func TestTaskSecretModeAndEmptyOrder(t *testing.T) {
	for _, scope := range []string{"internal", "external", ""} {
		t.Run(scope, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, scope, "A")
			marker := "합성" + "대입값"
			doc := readJSON[model.Document](t, filepath.Join(x.docs, "0.json"))
			doc.Blocks = []model.Block{{Loc: "p", Kind: "paragraph", Text: "password=" + marker}}
			data, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(x.docs, "0.json"), data)
			x.invoke(t, 1, "make")
			x.invoke(t, 1, "run", "--confirm-orders")
			x.invoke(t, 1, "check")
			s := x.summary(t)
			if len(s.States) != 1 || len(s.Orders) != 0 || len(s.Skipped) != 1 || s.UnusedCount != 0 || !strings.Contains(string(taskBytes(t, filepath.Join(x.work, "report.md"))), "partial") {
				t.Fatal("no-order summary")
			}
			for _, st := range s.States {
				if st.Phase != "partial" {
					t.Fatal(st.Phase)
				}
			}
			x.noSecret(t, marker)
			x.calls(t, "")
			config := strings.Replace(string(taskBytes(t, x.config)), "task:\n", "task:\n  secret_mode: mask\n", 1)
			write(t, x.config, []byte(config))
			if scope != "internal" {
				for _, action := range []string{"make", "run", "check"} {
					x.invoke(t, 2, action)
				}
				x.calls(t, "")
				return
			}
			x.invoke(t, 0, "make")
			s = x.summary(t)
			if len(s.Skipped) != 0 || len(s.Orders) != 1 || s.Orders[0].Blocks[0].Text != "[가림:secret]" {
				t.Fatal("internal mask mode")
			}
			x.noSecret(t, marker)
			if _, err := os.Stat(filepath.Join(x.work, s.Orders[0].ID, "order-1.md")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTaskMergedNestedAndWrapped(t *testing.T) {
	x := taskSample(t, 0)
	x.configure(t, "external", "audit")
	src := filepath.Join(x.root, "원본")
	const keep = "과압이 감지되면"
	marker := "합성" + "제외원문"
	value := func(n string) string { return marker + n }
	write(t, filepath.Join(src, "병합.xhtml"), []byte(
		`<table><tbody><tr><td rowspan="2">password</td><td>`+value("X1")+`</td></tr><tr><td>`+value("X2")+`</td></tr></tbody></table>`+
			`<table><tbody><tr><td>`+value("outer")+`<table><tbody><tr><td>암호</td><td>`+value("inner")+`</td></tr></tbody></table></td><td>`+value("tail")+`</td></tr></tbody></table>`+
			`<table><tbody><tr><td>`+keep+`</td></tr></tbody></table><p>무관 문단</p>`))
	cell := func(v string) string { return "<w:tc><w:p><w:r><w:t>" + v + "</w:t></w:r></w:p></w:tc>" }
	write(t, filepath.Join(src, "병합.docx"), tableArchive(t, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
        <w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Private</w:t></w:r></w:p><w:p><w:r><w:t>Key</w:t></w:r></w:p></w:tc></w:tr>
        <w:tr>` + cell(value("D1")) + cell(value("D2")) + `</w:tr></w:tbl>
        <w:tbl><w:tr>` + cell(value("outer")) + `<w:tc><w:tbl><w:tr>` + cell("비밀 번호") + cell(value("inner")) + `</w:tr></w:tbl></w:tc></w:tr></w:tbl>
        <w:tbl><w:tr>` + cell(keep) + `</w:tr></w:tbl><w:p><w:r><w:t>무관 문단</w:t></w:r></w:p></w:body></w:document>`,
	}))
	write(t, filepath.Join(src, "병합.xlsx"), tableArchive(t, map[string]string{
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="목록" sheetId="1" r:id="rId1"/><sheet name="별도" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
        <row r="1"><c r="A1" t="inlineStr"><is><t>API&#10;Key</t></is></c></row>
        <row r="2"><c r="A2" t="inlineStr"><is><t>` + value("S1") + `</t></is></c><c r="B2" t="inlineStr"><is><t>` + value("S2") + `</t></is></c></row>
        </sheetData><mergeCells count="1"><mergeCell ref="A1:B1"/></mergeCells></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + keep + `</t></is></c></row></sheetData></worksheet>`,
	}))
	frame := func(id int, contents string) string {
		return fmt.Sprintf(`<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="%d" name="table"/></p:nvGraphicFramePr><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl>%s</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`, id, contents)
	}
	tc := func(attrs, v string) string {
		return "<a:tc" + attrs + "><a:txBody><a:p><a:r><a:t>" + v + "</a:t></a:r></a:p></a:txBody></a:tc>"
	}
	write(t, filepath.Join(src, "병합.pptx"), tableArchive(t, map[string]string{
		"ppt/presentation.xml":            `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/></Relationships>`,
		"ppt/slides/slide1.xml": `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree>` +
			frame(2, "<a:tr>"+tc(` gridSpan="2"`, "비밀번호")+tc(` hMerge="1"`, "")+"</a:tr><a:tr>"+tc("", value("P1"))+tc("", value("P2"))+"</a:tr>") +
			frame(3, "<a:tr>"+tc("", keep)+"</a:tr>") + `</p:spTree></p:cSld></p:sld>`,
	}))
	write(t, filepath.Join(src, "줄바꿈.csv"), []byte("항목,\"private\nkey\"\n"+value("C1")+","+value("C2")+"\n"))
	var md strings.Builder
	fmt.Fprintf(&md, "| 계정 | 비밀번호 |\n| --- | --- |\n| | |\n| 항목 | %s |\n\n", value("MD"))
	fmt.Fprintf(&md, "| %s |\n| --- |\n| 유지 |\n", keep)
	for i, h := range []string{"API<br>Key", "API<br/>Key", "API<BR />Key"} {
		fmt.Fprintf(&md, "\n| %s |\n| --- |\n| %s%d |\n", h, marker, i)
	}
	for i, label := range []string{"private\nkey", norm.NFD.String("비밀번호"), "pass\u00adword", "pass\u2060word", "비밀 번호"} {
		fmt.Fprintf(&md, "\n%s %s%d\n", label, marker, i)
	}
	write(t, filepath.Join(src, "줄바꿈.md"), []byte(md.String()))
	x.readTables(t)
	docs, issues := validate.LoadDocumentsDir(x.docs)
	if len(issues) != 0 || len(docs) != 7 {
		t.Fatal(issues, len(docs))
	}
	want := map[string][]string{
		"병합.docx": {keep, "무관 문단"}, "병합.xhtml": {keep, "무관 문단"},
		"병합.pptx": {keep}, "병합.xlsx": {keep}, "줄바꿈.md": {keep, "유지"},
	}
	type position struct{ source, path, loc string }
	omitted := make(map[position]bool)
	for _, doc := range docs {
		for _, b := range doc.Blocks {
			if !slices.Contains(want[doc.Ref.Path], b.Text) {
				omitted[position{doc.Ref.Source, doc.Ref.Path, b.Loc}] = true
			}
		}
	}
	if len(omitted) != 40 {
		t.Fatalf("unexpected read fixture: %d sensitive blocks", len(omitted))
	}
	x.invoke(t, 1, "make")
	x.noSecret(t, marker)
	x.invoke(t, 1, "run", "--confirm-orders")
	x.calls(t, strings.Repeat("audit", 10))
	x.noSecret(t, marker)
	input := taskBytes(t, x.log+".stdin")
	// 5 files x 2 attempts (10), plus 1 Markdown col_headers reference attached to "유지" x 2 attempts (2) = 12.
	if bytes.Contains(input, []byte(marker)) || bytes.Count(input, []byte(keep)) != 12 {
		t.Fatal("unexpected CLI input")
	}
	x.invoke(t, 1, "check")
	x.calls(t, strings.Repeat("audit", 10))
	s := x.summary(t)
	if len(s.States) != 7 || len(s.Orders) != 5 || len(s.Skipped) != len(omitted) || s.UnusedCount != 8 {
		t.Fatal(len(s.States), len(s.Orders), len(s.Skipped), len(omitted), s.UnusedCount)
	}
	for _, sk := range s.Skipped {
		pos := position{sk.Ref.Source, sk.Ref.Path, sk.Loc}
		if !omitted[pos] || sk.Reason != "secret" || sk.Ref.Revision != "" || sk.Ref.SHA256 != "" {
			t.Fatal("wrong or duplicate exclusion", pos)
		}
		delete(omitted, pos)
	}
	for _, st := range s.States {
		if st.Phase != "partial" {
			t.Fatal(st.Phase)
		}
	}
	for _, o := range s.Orders {
		st := s.States[o.ID]
		expected := want[o.Ref.Path]
		if len(o.Blocks) != len(expected) || len(st.UnusedBlocks) != len(expected) || st.Attempts != 2 {
			t.Fatal(o.Ref.Path, "bad coverage or retry")
		}
		for i, b := range o.Blocks {
			if b.Text != expected[i] || st.UnusedBlocks[i].Text != expected[i] {
				t.Fatal(o.Ref.Path, "unrelated text changed")
			}
		}
		delete(want, o.Ref.Path)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
	x.noSecret(t, marker, "비밀번호", "비밀 번호", "pass\u00adword", "pass\u2060word")
}
