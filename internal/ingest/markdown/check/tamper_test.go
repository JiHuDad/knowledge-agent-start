package check_test

// 저장 JSON을 바꾸면 모두 거부해야 한다. 입력과 기대 JSON은 손으로 쓴 견본이다.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"kl/internal/ingest/markdown/check"
	"kl/internal/model"
)

func clone(t *testing.T, d model.Document) model.Document {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var out model.Document
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// 견본마다 모든 블록·누락·원본 값을 하나씩 삭제·변조·교환해 본다.
func TestVerifyRejectsEveryMutation(t *testing.T) {
	for _, name := range []string{"점검 안내서.md", "복합 문서.md", "손상 문서.md"} {
		base, path := loadSample(t, name)
		reject := func(label string, change func(*model.Document)) {
			d := clone(t, base)
			change(&d)
			if verifyDoc(t, d, path) == nil {
				t.Errorf("%s: %s 변조가 통과함", name, label)
			}
		}
		for i, b := range base.Blocks {
			reject("블록 삭제 "+b.Loc, func(d *model.Document) { d.Blocks = slices.Delete(d.Blocks, i, i+1) })
			reject("블록 복제 "+b.Loc, func(d *model.Document) { d.Blocks = slices.Insert(d.Blocks, i, d.Blocks[i]) })
			reject("종류 "+b.Loc, func(d *model.Document) { d.Blocks[i].Kind = "unknown" })
			reject("loc "+b.Loc, func(d *model.Document) { d.Blocks[i].Loc = "L99-L99" })
			if i > 0 {
				reject("블록 순서 "+b.Loc, func(d *model.Document) { d.Blocks[i-1], d.Blocks[i] = d.Blocks[i], d.Blocks[i-1] })
			}
			for at, r := range b.Text {
				if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
					continue
				}
				n := len(string(r))
				reject("글자 삭제 "+b.Loc+" "+b.Text[:at+n], func(d *model.Document) { d.Blocks[i].Text = b.Text[:at] + b.Text[at+n:] })
				reject("글자 변경 "+b.Loc+" "+b.Text[:at+n], func(d *model.Document) { d.Blocks[i].Text = b.Text[:at] + "X" + b.Text[at+n:] })
				reject("글자 추가 "+b.Loc+" "+b.Text[:at+n], func(d *model.Document) { d.Blocks[i].Text = b.Text[:at] + "X" + b.Text[at:] })
			}
		}
		for i, g := range base.Gaps {
			reject("누락 삭제 "+g.Detail, func(d *model.Document) { d.Gaps = slices.Delete(d.Gaps, i, i+1) })
			reject("누락 덧붙임 "+g.Detail, func(d *model.Document) { d.Gaps[i].Detail += " 덧붙임" })
			reject("누락 잘림 "+g.Detail, func(d *model.Document) {
				r := []rune(g.Detail)
				d.Gaps[i].Detail = string(r[:len(r)-1])
			})
			reject("누락 설명 교체 "+g.Detail, func(d *model.Document) { d.Gaps[i].Detail = "다른 설명" })
			reject("누락 이유 "+g.Detail, func(d *model.Document) { d.Gaps[i].Reason = "macro" })
			reject("sources 주입 "+g.Detail, func(d *model.Document) { d.Gaps[i].Sources = []string{"x"} })
			reject("누락 loc "+g.Detail, func(d *model.Document) { d.Gaps[i].Loc = "L2-L2" })
			if i > 0 {
				reject("누락 순서 "+g.Detail, func(d *model.Document) { d.Gaps[i-1], d.Gaps[i] = d.Gaps[i], d.Gaps[i-1] })
			}
		}
		for i, v := range base.SourceValues {
			reject("원본 값 삭제 "+v.Source, func(d *model.Document) { d.SourceValues = slices.Delete(d.SourceValues, i, i+1) })
			reject("원본 값 변조 "+v.Source, func(d *model.Document) { d.SourceValues[i].Value += "x" })
		}
		for key := range base.Ignored {
			reject("제외 수 "+key, func(d *model.Document) { d.Ignored[key]++ })
		}
		reject("상태", func(d *model.Document) { d.Status = "rejected" })
		reject("제목 정보", func(d *model.Document) { d.Title = "x" })
	}
}

// 여러 줄·특수 구문의 위치 범위를 넓히거나 좁히면 거부한다.
func TestVerifyRejectsRangeAndValueTampering(t *testing.T) {
	base, path := loadSample(t, "점검 안내서.md")
	for label, loc := range map[string]struct {
		i   int
		loc string
	}{
		"frontmatter 좁힘": {0, "L1-L3"},
		"제목 넓힘":          {1, "L6-L7"},
		"문단 옮김":          {2, "L7-L8"},
		"코드 좁힘":          {len(base.Blocks) - 1, "L25-L26"},
		"코드 넓힘":          {len(base.Blocks) - 1, "L24-L27"},
	} {
		d := clone(t, base)
		d.Blocks[loc.i].Loc = loc.loc
		if verifyDoc(t, d, path) == nil {
			t.Errorf("%s: 통과함", label)
		}
	}
}

// 그림만 있는 블록처럼 누락·원본 값이 글자를 모두 담아도 블록 삭제는 거부한다.
func TestVerifyRejectsDeletingValueOnlyBlocks(t *testing.T) {
	for label, src := range map[string]string{
		"배지":    "[![build](badge.png)](https://example.invalid/ci)\n",
		"자동 링크": "<https://example.invalid/a>\n",
	} {
		path := filepath.Join(t.TempDir(), "a.md")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		ref := model.SourceRef{Source: "docs", Path: "a.md"}
		values := []model.SourceValue{{Source: "L1-L1/link", Value: "https://example.invalid/a"}}
		gaps := []model.Gap{{Loc: "L1-L1", Reason: "external_ref", Detail: "외부 링크: https://example.invalid/a"}}
		if label == "배지" {
			values = []model.SourceValue{
				{Source: "L1-L1/image", Value: "![build](badge.png)"},
				{Source: "L1-L1/link", Value: "https://example.invalid/ci"},
				{Source: "L1-L1/link_markup", Value: "[![build](badge.png)](https://example.invalid/ci)"},
			}
			gaps = []model.Gap{
				{Loc: "L1-L1", Reason: "external_ref", Detail: "외부 링크: https://example.invalid/ci"},
				{Loc: "L1-L1", Reason: "image", Detail: "이미지: ![build](badge.png)"},
			}
		}
		doc := model.Document{Ref: ref, Status: "partial", SourceValues: values, Gaps: gaps,
			Blocks: []model.Block{}, Ignored: map[string]int{}}
		b, _ := json.Marshal(doc)
		if check.Verify(context.Background(), ref, path, b, 0) == nil {
			t.Errorf("%s: 블록 없는 결과가 통과함", label)
		}
	}
}

func TestVerifyLinkPairs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "링크.md")
	if err := os.WriteFile(path, []byte("[가](z.md) [나](a.md) [가](z.md)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := model.Document{
		Ref: model.SourceRef{Source: "docs", Path: "링크.md"}, Status: "ok",
		Blocks: []model.Block{{Loc: "L1-L1", Kind: "paragraph", Text: "가 나 가"}},
		Gaps:   []model.Gap{}, Ignored: map[string]int{},
		SourceValues: []model.SourceValue{
			{Source: "L1-L1/link", Value: "a.md"},
			{Source: "L1-L1/link", Value: "z.md"},
			{Source: "L1-L1/link", Value: "z.md"},
			{Source: "L1-L1/link_markup", Value: "[가](z.md)"},
			{Source: "L1-L1/link_markup", Value: "[가](z.md)"},
			{Source: "L1-L1/link_markup", Value: "[나](a.md)"},
		},
	}
	if err := verifyDoc(t, base, path); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func([]model.SourceValue) []model.SourceValue{
		"주소 삭제": func(v []model.SourceValue) []model.SourceValue { return slices.Delete(v, 1, 2) },
		"주소 복제": func(v []model.SourceValue) []model.SourceValue { return slices.Insert(v, 1, v[1]) },
		"표기 삭제": func(v []model.SourceValue) []model.SourceValue { return slices.Delete(v, 3, 4) },
		"표기 복제": func(v []model.SourceValue) []model.SourceValue { return slices.Insert(v, 3, v[3]) },
		"같은 줄의 다른 표기": func(v []model.SourceValue) []model.SourceValue {
			v[4] = v[5]
			return v
		},
		"주소 교환": func(v []model.SourceValue) []model.SourceValue {
			v[3].Value, v[5].Value = "[가](a.md)", "[나](z.md)"
			return v
		},
	} {
		d := clone(t, base)
		d.SourceValues = change(d.SourceValues)
		if verifyDoc(t, d, path) == nil {
			t.Errorf("%s 변조가 통과함", name)
		}
	}
}

func TestVerifyRejectsKeyTampering(t *testing.T) {
	doc, path := loadSample(t, "복합 문서.md")
	b, _ := json.Marshal(doc)
	raw := string(b)
	for name, tampered := range map[string]string{
		"대소문자 중복 키":  strings.Replace(raw, `"status":"partial"`, `"status":"ok","Status":"partial"`, 1),
		"대소문자 바꾼 키":  strings.Replace(raw, `"status":`, `"Status":`, 1),
		"누락 안 중복 키":  strings.Replace(raw, `"reason":"image"`, `"reason":"x","reason":"image"`, 1),
		"ignored 중복": strings.Replace(raw, `"blank_line":9`, `"blank_line":1,"blank_line":9`, 1),
		"뒤따르는 쓰레기":   raw + "]",
		"빈 값 키 추가":   strings.Replace(raw, `"kind":"heading"`, `"kind":"heading","list_depth":0`, 1),
	} {
		if tampered == raw {
			t.Fatalf("%s: 바뀌지 않음", name)
		}
		if check.Verify(context.Background(), doc.Ref, path, []byte(tampered), 0) == nil {
			t.Errorf("%s: 통과함", name)
		}
	}
}
