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
)

func TestT109AttachmentIdentity(t *testing.T) {
	const body = `<p><ac:link><ri:attachment ri:filename="&#32;a.txt"/></ac:link></p>`
	path := put(t, body)
	dir := strings.TrimSuffix(path, ".xhtml") + ".attachments"
	write(t, filepath.Join(dir, " a.txt"), "1")
	write(t, filepath.Join(dir, "a.txt"), "2")
	out := filepath.Join(t.TempDir(), "saved.json")
	r := Reader{}
	if _, err := r.WriteJSON(context.Background(), model.SourceRef{}, path, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var d model.Document
	if err = json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	want := []model.SourceValue{{Source: "/p[1]/ac:link[1]/ri:attachment[1]/@ri:filename", Value: " a.txt"}}
	if d.Status != "ok" || len(d.Blocks) != 1 || d.Blocks[0].Text != " a.txt" || !slices.Equal(d.SourceValues, want) {
		t.Fatalf("첨부 이름 손실: %s", data)
	}
}

const valueXML = `<p><a href=" A  e&#x301;Z ">링크</a><ac:link><ri:page ri:space-key=" sP " ri:content-title=" T  itle " ri:content-id=" 007 "/></ac:link></p>` +
	`<ac:structured-macro ac:name="info"><ac:parameter ac:name=" K "> A<![CDATA[  B]]><em>c</em>&#9; </ac:parameter>` +
	`<ac:parameter ac:name=" K ">  </ac:parameter><ac:parameter ac:name=" K "/></ac:structured-macro>` +
	`<x-new><ri:attachment ri:filename=" A  e&#x301;Z "/></x-new>`

func TestOriginalValues(t *testing.T) {
	const m = "/ac:structured-macro[1]"
	const p = "/p[1]/ac:link[1]/ri:page[1]"
	want := []model.SourceValue{
		{Source: "/p[1]/a[1]/@href", Value: " A  e\u0301Z "},
		{Source: p + "/@ri:space-key", Value: " sP "},
		{Source: p + "/@ri:content-title", Value: " T  itle "},
		{Source: p + "/@ri:content-id", Value: " 007 "},
		{Source: m + "/@ac:name", Value: "info"},
		{Source: m + "/ac:parameter[1]/@ac:name", Value: " K "},
		{Source: m + "/ac:parameter[1]", Value: " A  Bc\t "},
		{Source: m + "/ac:parameter[2]/@ac:name", Value: " K "},
		{Source: m + "/ac:parameter[2]", Value: "  "},
		{Source: m + "/ac:parameter[3]/@ac:name", Value: " K "},
		{Source: m + "/ac:parameter[3]", Value: ""},
		{Source: "/x-new[1]/ri:attachment[1]/@ri:filename", Value: " A  e\u0301Z "},
	}
	for _, debug := range []bool{false, true} {
		_, data, _ := saved(t, Reader{Debug: debug}, valueXML)
		var d model.Document
		if err := json.Unmarshal(data, &d); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.SourceValues, want) || len(d.Blocks) != 1 || d.Blocks[0].Text != "링크 T  itle " ||
			d.Status != "partial" || (d.Trace.Units != nil) != debug {
			t.Errorf("debug=%v: %s", debug, data)
		}
	}
}

func TestVerifyOriginalMutations(t *testing.T) {
	_, original, path := saved(t, Reader{}, valueXML)
	out := filepath.Join(t.TempDir(), "changed.json")
	type values = []model.SourceValue
	for _, tc := range []struct {
		name   string
		change func(values) values
	}{
		{"공백", func(v values) values { v[0].Value = "A  e\u0301Z "; return v }},
		{"대소문자", func(v values) values { v[1].Value = " SP "; return v }},
		{"글자 삭제", func(v values) values { v[2].Value = " T  ite "; return v }},
		{"항목 삭제", func(v values) values { return slices.Delete(v, 3, 4) }},
		{"순서 변경", func(v values) values { v[0], v[1] = v[1], v[0]; return v }},
		{"같은 값 출처 교환", func(v values) values { v[0], v[11] = v[11], v[0]; return v }},
		{"유니코드 정규화", func(v values) values { v[11].Value = " A  éZ "; return v }},
		{"매크로 탭 삭제", func(v values) values { v[6].Value = " A  Bc "; return v }},
		{"공백뿐인 값", func(v values) values { v[8].Value = ""; return v }},
		{"전체 삭제", func(v values) values { return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d model.Document
			if err := json.Unmarshal(original, &d); err != nil {
				t.Fatal(err)
			}
			d.SourceValues = tc.change(d.SourceValues)
			data, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			write(t, out, string(data))
			changed, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			err = (Reader{}).Verify(context.Background(), model.SourceRef{}, path, changed)
			if err == nil || !strings.Contains(err.Error(), "원본 값") {
				t.Fatalf("독립 XML 검사에서 거부하지 않음: %v", err)
			}
		})
	}
	// 저장 후 원본만 바뀌어도 독립 검사가 현재 XML을 다시 읽어야 한다.
	write(t, path, strings.Replace(valueXML, " 007 ", "007", 1))
	if err := (Reader{}).Verify(context.Background(), model.SourceRef{}, path, original); err == nil || !strings.Contains(err.Error(), "원본 값") {
		t.Fatal(err)
	}
}

func TestTitleIdentifiersAndListDepth(t *testing.T) {
	path := put(t, `<ul><li>A<ol><li><p>B</p><ul><li>C</li></ul>D</li></ol>E</li><li>F</li></ul><p>G</p>`+
		`<table><tr><td><p>H</p><ul><li>I<ul><li>J</li></ul></li></ul></td></tr></table>`)
	write(t, strings.TrimSuffix(path, ".xhtml")+".meta.json", `{"id":" 0aZ ","title":" e\u0301  문서 ","space":{"id":9007199254740993,"key":" Sp "},"version":" 01 "}`)
	d, err := (Reader{}).WriteJSON(context.Background(), model.SourceRef{}, path, filepath.Join(t.TempDir(), "out.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != " e\u0301  문서 " || d.PageID != " 0aZ " || d.SpaceID != "9007199254740993" || d.SpaceKey != " Sp " || d.Ref.Revision != " 01 " {
		t.Fatalf("%+v", d)
	}
	var depths []int
	for _, b := range d.Blocks {
		depths = append(depths, b.ListDepth)
	}
	if !slices.Equal(depths, []int{1, 2, 3, 2, 1, 1, 0, 0}) || !slices.Equal(d.Blocks[7].ParagraphDepths, []int{0, 1, 2}) {
		t.Fatalf("%+v", d.Blocks)
	}
	for _, key := range []string{"Title", "PageID", "SpaceID", "SpaceKey", "ListDepth"} {
		t.Run(key, func(t *testing.T) {
			changed := d
			changed.Blocks = slices.Clone(d.Blocks)
			switch key {
			case "ListDepth":
				changed.Blocks[1].ListDepth = 1
			case "Title":
				changed.Title = " é  문서 "
			case "PageID":
				changed.PageID = "0aZ"
			case "SpaceID":
				changed.SpaceID = "9007199254740992"
			case "SpaceKey":
				changed.SpaceKey = " SP "
			}
			b, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			err = (Reader{}).Verify(context.Background(), model.SourceRef{}, path, b)
			if err == nil || key != "ListDepth" && !strings.Contains(err.Error(), "원본 메타데이터") {
				t.Fatal(err)
			}
		})
	}
}

func TestSamplePageAndDepth(t *testing.T) {
	d := readSample(t, "펌프 운전 절차.xhtml")
	if d.PageID != "1002" || d.Title != "펌프 운전 절차" || len(d.Blocks) < 3 || d.Blocks[1].ListDepth != 1 || d.Blocks[2].ListDepth != 2 {
		t.Fatalf("%+v", d)
	}
}

func TestOriginalValuesInNestedContexts(t *testing.T) {
	body := `<ol><li><ac:macro ac:name="info"><ac:rich-text-body><ul><li><ac:link ac:anchor="  A  "/><ac:link><ri:url ri:value=" B "/></ac:link></li></ul></ac:rich-text-body></ac:macro></li></ol>` +
		`<ac:macro ac:name="test"><ac:default-parameter><![CDATA[ a  B ]]>&amp;&#13;</ac:default-parameter></ac:macro>`
	d, _, _ := saved(t, Reader{}, body)
	if len(d.Blocks) != 1 || d.Blocks[0].Text != "  A   B " || d.Blocks[0].ListDepth != 2 ||
		len(d.SourceValues) != 5 || d.SourceValues[4].Value != " a  B &\r" {
		t.Fatalf("%+v", d)
	}
}

func TestVerifyChangedInvalidInput(t *testing.T) {
	_, data, path := saved(t, Reader{}, "<p>\uFFFD</p>")
	bad := strings.Replace(string(data), "\uFFFD", "\xff", 1)
	if (Reader{}).Verify(context.Background(), model.SourceRef{}, path, []byte(bad)) == nil {
		t.Error("손상된 UTF-8 통과")
	}
	for _, body := range []string{`<!DOCTYPE x><p/>`, `<p id="A" id="B"/>`, strings.Repeat("<p>", maxDepth+1) + strings.Repeat("</p>", maxDepth+1), `<table><tr><td rowspan="20000">X</td></tr></table>`} {
		write(t, path, body)
		if (Reader{}).Verify(context.Background(), model.SourceRef{}, path, data) == nil {
			t.Error("손상되거나 상한을 넘은 원본 통과")
		}
	}
}
