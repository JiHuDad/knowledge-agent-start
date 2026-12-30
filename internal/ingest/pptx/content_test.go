package pptx_test

import (
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

func TestFormattingAndLists(t *testing.T) {
	ps := `<a:p><a:pPr lvl="3"><a:buNone/></a:pPr><a:r><a:rPr lang="ko-KR" sz="2200" b="1"/><a:t xml:space="preserve"> 앞 </a:t></a:r><a:br/><a:fld id="f" type="slidenum"><a:t> 끝 </a:t></a:fld></a:p>`
	for _, bullet := range []string{`<a:buChar char="•"/>`, `<a:buAutoNum type="arabicPeriod"/>`, `<a:buBlip><a:blip r:embed="bullet"/></a:buBlip>`} {
		ps += "<a:p><a:pPr>" + bullet + "</a:pPr><a:r><a:t>항목</a:t></a:r></a:p>"
	}
	body := strings.Replace(shape("3", ps), `id="3"`, `id="3" hidden="1" name=" 도형  이름 "`, 1)
	body += `<p:sp><p:nvSpPr><p:cNvPr id="9"/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="10" cy="10"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:sp>`
	f := deck(body)
	f[first] = strings.Replace(f[first], "</p:sld>", `<p:transition spd="slow"><p:fade/></p:transition><p:timing><p:tnLst><p:attrNameLst><p:attrName>style.visibility</p:attrName></p:attrNameLst></p:tnLst></p:timing></p:sld>`, 1)
	f[links] = rels(rel("bullet", "image", "../media/b.png"), rel("theme", "theme", "../theme/theme1.xml"))
	f["ppt/media/b.png"] = "bullet"
	f["ppt/theme/theme1.xml"] = "<a:theme " + ns + "/>"
	d := read(t, f)
	blocks := []model.Block{{Loc: "slide[1]/shape[3]/p[1]", Kind: "paragraph", Text: " 앞 \n 끝 ", Hidden: true}}
	for _, pos := range []string{"2", "3", "4"} {
		blocks = append(blocks, model.Block{Loc: "slide[1]/shape[3]/p[" + pos + "]", Kind: "list_item", ListDepth: 1, Text: "항목", Hidden: true})
	}
	check(t, d, blocks)
	for _, name := range []string{"p:transition", "p:timing", "part:theme", "p:sp", "a:xfrm"} {
		if d.Ignored[name] != 1 {
			t.Error(name, d.Ignored)
		}
	}
	if d.SourceValues[0].Value != " 도형  이름 " {
		t.Fatal(d.SourceValues)
	}
}

func TestLayoutAndComments(t *testing.T) {
	f := deck(title("앞"), title("뒤"))
	layout := rel("l", "slideLayout", "../slideLayouts/slideLayout1.xml")
	f[links] = rels(layout, rel("c", "comments", "../comments/comment1.xml"))
	f["ppt/slides/_rels/slide2.xml.rels"] = rels(layout)
	f["ppt/comments/comment1.xml"] = "<p:cmLst " + ns + `><p:cm authorId="1" idx="1"><p:text> 확인 필요 </p:text></p:cm></p:cmLst>`
	f["ppt/slideLayouts/_rels/slideLayout1.xml.rels"] = rels(rel("m", "slideMaster", "../slideMasters/slideMaster1.xml"))
	f["ppt/slideMasters/_rels/slideMaster1.xml.rels"] = rels(rel("unused", "slideLayout", "../slideLayouts/slideLayout2.xml"))
	f["ppt/slideLayouts/slideLayout2.xml"] = "<p:sldLayout " + ns + "><p:cSld><p:spTree>" + title("미사용 안내") + "</p:spTree></p:cSld></p:sldLayout>"
	for _, kind := range []string{"Layout", "Master"} {
		name := "slide" + kind
		f["ppt/"+name+"s/"+name+"1.xml"] = "<p:sld" + kind + " " + ns + "><p:cSld><p:spTree>" + title("안내") + shape("4", para(kind)) + shape("5", para("고정")) + "</p:spTree></p:cSld></p:sld" + kind + ">"
	}
	d := read(t, f)
	check(t, d, []model.Block{{Loc: "slide[1]/shape[2]/p[1]", Kind: "heading1", Text: "앞"}, {Loc: "slide[2]/shape[2]/p[1]", Kind: "heading1", Text: "뒤"}},
		"document unsupported", "document unsupported", "slide[1] unsupported")
	if d.Ignored["part:slideLayout"] != 1 || d.Ignored["p:ph"] != 2 || d.Gaps[0].Detail != "Layout\n고정" || d.Gaps[1].Detail != "Master\n고정" || d.Gaps[2].Detail != " 확인 필요 " {
		t.Fatal(d)
	}
}

func TestLinksAndMedia(t *testing.T) {
	txt := `<a:p><a:r><a:rPr><a:hlinkClick r:id="jump" tooltip="  이동 "/></a:rPr><a:t>다음</a:t></a:r></a:p>`
	f := deck(shape("3", txt), title("끝"))
	f[links] = rels(rel("jump", "slide", "slide2.xml"))
	d := read(t, f)
	if d.Status != "ok" || len(d.Blocks) != 2 || d.Blocks[0].Text != "다음" {
		t.Fatal(d)
	}
	for _, val := range []string{"  이동 ", "jump", "slide2.xml"} {
		if !slices.ContainsFunc(d.SourceValues, func(v model.SourceValue) bool { return v.Value == val && v.Source != "" }) {
			t.Fatal(d.SourceValues)
		}
	}
	body := strings.Replace(shape("4", para("본문")), `id="4"/>`, `id="4" name=" 배경 "><a:hlinkClick action="ppaction://macro?name=m"/></p:cNvPr>`, 1)
	body = strings.Replace(body, "<p:txBody>", `<p:spPr><a:blipFill><a:blip r:link="external"/></a:blipFill></p:spPr><p:txBody>`, 1)
	body += frame("5", `<p:oleObj progId="test.obj"/><a:audioFile/><a:videoFile/>`) + shape("6", `<a:p><m:oMath><m:r><m:t>수식</m:t></m:r></m:oMath></a:p>`)
	f = deck(body)
	f[first] = strings.Replace(f[first], "<p:spTree>", `<p:bg><p:bgPr><a:blipFill/></p:bgPr></p:bg><p:spTree>`, 1)
	f[links] = rels(rel("external", "image", "https://example.invalid/a  "))
	d = read(t, f)
	check(t, d, []model.Block{{Loc: "slide[1]/shape[4]/p[1]", Kind: "paragraph", Text: "본문"}},
		"slide[1] image", "slide[1]/shape[4] macro", "slide[1]/shape[4] image", "slide[1]/shape[4] external_ref",
		"slide[1]/shape[5] embedded_object", "slide[1]/shape[5] embedded_object", "slide[1]/shape[5] embedded_object", "slide[1]/shape[6]/p[1] equation")
	for i, v := range []string{"", "ppaction://macro?name=m", " 배경 ", "https://example.invalid/a  ", "test.obj", "a:audioFile", "a:videoFile", "수식"} {
		if d.Gaps[i].Detail != v {
			t.Error(i, d.Gaps[i])
		}
	}
}

func TestAlternate(t *testing.T) {
	for _, extra := range []string{"", para("추가"), "<x:new/>", "<a:blip/>", `<a:hlinkClick r:id="link"/>`, `<a:p x:new="값"/>`} {
		alt := `<mc:AlternateContent><mc:Choice Requires="p">` + para("글") + "</mc:Choice><mc:Fallback>" + para("글") + extra + "</mc:Fallback></mc:AlternateContent>"
		f := deck(shape("2", alt))
		if strings.Contains(extra, "r:id") {
			f[links] = rels(rel("link", "hyperlink", "https://example.invalid/f"))
		}
		d := read(t, f)
		if len(d.Blocks) != 1 || d.Blocks[0].Text != "글" {
			t.Fatal(d)
		}
		if extra == "" {
			if d.Status != "ok" || d.Ignored["mc:Fallback"] != 1 {
				t.Fatal(d)
			}
		} else if d.Status != "partial" || !slices.ContainsFunc(d.Gaps, func(g model.Gap) bool { return g.Reason == "unsupported" && g.Loc == "slide[1]/shape[2]" }) {
			t.Error(extra, d)
		}
	}
}

func TestUnknownAndOrphan(t *testing.T) {
	f := deck(shape("2", `<!--memo--><a:p><a:r x:bad="  추가  "><a:t>글</a:t><?check value?></a:r></a:p>`))
	f["ppt/other.xml"] = "<a:t " + ns + ">고아</a:t>"
	f[links] = rels(rel("unread", "hyperlink", "https://example.invalid/orphan"))
	d := read(t, f)
	check(t, d, []model.Block{{Loc: "slide[1]/shape[2]/p[1]", Kind: "paragraph", Text: "글"}}, "slide[1]/shape[2]/p[1] unknown_element", "document external_ref", "document unsupported", "document unknown_element")
	if !strings.Contains(d.Gaps[0].Detail, "  추가  ") || !strings.Contains(d.Gaps[2].Detail, "고아") || !strings.Contains(d.Gaps[3].Detail, "<?check value?>") || d.Ignored["#comment"] != 1 || d.Trace.Attributes.Reported != 1 {
		t.Fatal(d)
	}
}

func TestFallbackChart(t *testing.T) {
	f := deck(`<mc:AlternateContent><mc:Choice Requires="p">` + title("선택") + `</mc:Choice><mc:Fallback>` + frame("4", `<c:chart r:id="chart"/>`) + "</mc:Fallback></mc:AlternateContent>")
	f[links] = rels(rel("chart", "chart", "../charts/chart.xml"))
	f["ppt/charts/chart.xml"] = "<c:chartSpace " + ns + "><a:t>대체 제목</a:t></c:chartSpace>"
	d := read(t, f)
	if d.Status != "partial" || len(d.Blocks) != 1 || d.Blocks[0].Text != "선택" || !slices.ContainsFunc(d.Gaps, func(g model.Gap) bool { return g.Detail == "대체 제목" && g.Reason == "chart" }) {
		t.Fatal(d)
	}
}

func TestUnknownInsideTiming(t *testing.T) {
	f := deck(title("제목"))
	f[first] = strings.Replace(f[first], "</p:sld>", `<p:timing x:new=""><p:unknown/></p:timing></p:sld>`, 1)
	check(t, read(t, f), []model.Block{{Loc: "slide[1]/shape[2]/p[1]", Kind: "heading1", Text: "제목"}}, "slide[1] unknown_element", "slide[1] unknown_element")
}
