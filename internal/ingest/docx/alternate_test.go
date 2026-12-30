package docx_test

// T129 차단 결함의 회귀 시험.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"kl/internal/ingest/docx"
	"kl/internal/model"
)

func alternate(choice, fallback string) string {
	return `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
		`xmlns:v="urn:schemas-microsoft-com:vml" xmlns:w10="urn:schemas-microsoft-com:office:word" ` +
		`xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` + choice + fallback + `</mc:AlternateContent>`
}

func TestContainerUnknownAttributes(t *testing.T) {
	ruby := func(attr string) string {
		return `<w:p><w:r><w:ruby><w:rubyBase` + attr + `><w:r><w:t>base</w:t></w:r></w:rubyBase></w:ruby></w:r></w:p>`
	}
	hello := para("hello")
	for name, c := range map[string]struct{ body, loc, value string }{
		"선택한 Choice":         {alternate(`<mc:Choice Requires="wps" foo="원문 1">`+hello+`</mc:Choice>`, ""), "body", "원문 1"},
		"선택한 Fallback":       {alternate("", `<mc:Fallback foo="원문 2">`+hello+`</mc:Fallback>`), "body", "원문 2"},
		"무시한 Fallback":       {alternate(`<mc:Choice Requires="wps">`+hello+`</mc:Choice>`, `<mc:Fallback foo="원문 3">`+hello+`</mc:Fallback>`), "body", "원문 3"},
		"Fallback의 Requires": {alternate(`<mc:Choice Requires="wps">`+hello+`</mc:Choice>`, `<mc:Fallback Requires="x9">`+hello+`</mc:Fallback>`), "body", "x9"},
		"무시한 둘째 Choice":      {alternate(`<mc:Choice Requires="wps">`+hello+`</mc:Choice><mc:Choice Requires="w14" foo="원문 4">`+hello+`</mc:Choice>`, ""), "body", "원문 4"},
		"rubyBase":           {ruby(` foo=" 원문  5 "`), "body/p[1]", " 원문  5 "},
	} {
		t.Run(name, func(t *testing.T) {
			// Read는 안에서 독립 검증기도 거치므로 status가 failed면 두 쪽이 어긋난 것이다.
			doc := read(t, build(t, "a.docx", basic(c.body)), model.SourceRef{})
			if doc.Status != "partial" || !slices.Equal(gapKeys(doc), []string{c.loc + " unknown_element"}) ||
				!strings.Contains(doc.Gaps[0].Detail, c.value) {
				t.Fatal(dump(doc))
			}
		})
	}
}

func TestFallbackIsNotSilentlyIgnored(t *testing.T) {
	run := func(inner string) string { return `<w:p><w:r>` + inner + `</w:r></w:p>` }
	picture := run(`<w:pict><v:shape><v:imagedata r:id="rId9"/></v:shape></w:pict>`)
	for name, c := range map[string]struct {
		choice, fallback string
		reasons          []string
	}{
		"빈 Choice와 그림": {"", picture, []string{"attachment_missing", "unsupported"}},
		"글자 없는 Choice": {`<w:p/>`, picture, []string{"attachment_missing", "unsupported"}},
		"같은 글자와 그림":    {para("x"), para("x") + picture, []string{"attachment_missing", "unsupported"}},
		"관계만":          {"", `<w:p><w:hyperlink r:id="rId9"/></w:p>`, []string{"attachment_missing", "unsupported"}},
		"미지 요소":        {"", run(`<w:zzz/>`), []string{"unsupported"}},
		"그림 안 다른 이름공간": {"", run(`<w:pict><x:zzz xmlns:x="urn:x"/></w:pict>`), []string{"unsupported"}},
		"서식 안 미지":      {"", run(`<w:rPr><w:zzz/></w:rPr>`), []string{"unsupported"}},
		"글상자 없는 도형":    {"", run(`<w:pict><v:rect/></w:pict>`), []string{"unsupported"}},
		"맨 글자":         {"", run(`<w:pict><v:shape>숨은 글</v:shape></w:pict>`), []string{"unsupported"}},
		"수식":           {"", `<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"/>`, []string{"unsupported"}},
	} {
		t.Run(name, func(t *testing.T) {
			body := para("본문") + alternate(`<mc:Choice Requires="wps">`+c.choice+`</mc:Choice>`, `<mc:Fallback>`+c.fallback+`</mc:Fallback>`)
			doc := read(t, build(t, "a.docx", basic(body)), model.SourceRef{})
			var got []string
			for _, g := range doc.Gaps {
				got = append(got, g.Reason)
			}
			slices.Sort(got)
			if doc.Status != "partial" || !slices.Equal(got, c.reasons) || doc.Ignored["mc:Fallback"] != 0 {
				t.Fatal(dump(doc))
			}
		})
	}
}

// Word가 글상자에 흔히 만드는 Choice(DrawingML)와 Fallback(VML) 짝은 그대로 ok다.
func TestCommonTextboxAlternateStaysOK(t *testing.T) {
	box := `<w:txbxContent>` + para("상자") + `</w:txbxContent>`
	choice := `<mc:Choice Requires="wps"><w:drawing><wp:anchor><wp:positionH><wp:posOffset>1</wp:posOffset></wp:positionH>` +
		`<a:graphic><a:graphicData><wps:wsp><wps:txbx>` + box + `</wps:txbx><wps:bodyPr><a:noAutofit/></wps:bodyPr></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></mc:Choice>`
	fallback := `<mc:Fallback><w:pict><v:shapetype><v:stroke joinstyle="miter"/><v:path/></v:shapetype><v:shape><v:textbox>` + box +
		`</v:textbox><w10:wrap type="square"/></v:shape></w:pict></mc:Fallback>`
	body := `<w:p><w:r><w:rPr><w:noProof/></w:rPr>` + alternate(choice, fallback) + `</w:r></w:p>`
	doc := read(t, build(t, "a.docx", basic(body)), model.SourceRef{})
	if doc.Status != "ok" || doc.Ignored["mc:Fallback"] != 1 || len(doc.Blocks) != 1 || doc.Blocks[0].Text != "상자" {
		t.Fatal(dump(doc))
	}
}

func TestVerifyRejectsDuplicateKeys(t *testing.T) {
	path := build(t, "a.docx", basic(para("a")+`<w:p w:zzz="1"/>`))
	doc := read(t, path, model.SourceRef{})
	saved, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(b string) error {
		return (docx.Reader{}).Verify(context.Background(), doc.Ref, path, []byte(b))
	}
	if err := verify(string(saved)); err != nil {
		t.Fatal(err)
	}
	// old 앞에 extra를 끼운다. 마지막 값은 원래 값이라 일반 해석 결과는 같다.
	for name, c := range map[string]struct{ old, extra string }{
		"최상위 같은 값":  {`"status":`, `"status":"partial",`},
		"최상위 다른 값":  {`"status":`, `"status":"failed",`},
		"이스케이프한 키":  {`"status":`, `"st\u0061tus":"ok",`},
		"ref 안":     {`"sha256":`, `"sha256":"x",`},
		"blocks 안":  {`"text":`, `"text":"x",`},
		"gaps 안":    {`"reason":`, `"reason":"x",`},
		"ignored 안": {`"p":`, `"p":9,`},
		"trace 안":   {`"total":`, `"total":0,`},
	} {
		changed := strings.Replace(string(saved), c.old, c.extra+c.old, 1)
		if changed == string(saved) {
			t.Fatalf("%s: 바꿀 곳 없음 %s", name, saved)
		}
		if err := verify(changed); err == nil || !strings.Contains(err.Error(), "중복 키") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
