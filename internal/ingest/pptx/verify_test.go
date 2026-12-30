package pptx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kl/internal/ingest/pptx"
	"kl/internal/model"
)

func encoded(t *testing.T, d model.Document) []byte {
	t.Helper()
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func verified(t *testing.T, r pptx.Reader, path string, d model.Document) {
	t.Helper()
	if err := r.Verify(t.Context(), d.Ref, path, encoded(t, d)); err != nil {
		t.Fatalf("%s %v: %+v", path, err, d.Gaps)
	}
}

func verificationDeck(t *testing.T) string {
	t.Helper()
	inline := `<a:p><a:pPr lvl="2"><a:buAutoNum/></a:pPr><a:r><a:rPr><a:hlinkClick r:id="l" tooltip=" 이동 "/></a:rPr><a:t> []()&lt;&gt;!&quot;' </a:t></a:r><a:br/><m:oMath><m:t>식</m:t></m:oMath><a:fld id="f"><a:t>둘  셋</a:t></a:fld><a:r><a:t> </a:t></a:r></a:p>`
	body := `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="1" hidden="1"/></p:nvGrpSpPr>` + shape("5", inline) + "</p:grpSp>"
	body += frame("7", `<a:tbl><a:tr><a:tc gridSpan="2" rowSpan="3"><a:txBody>`+para("칸")+inline+"</a:txBody></a:tc></a:tr></a:tbl>")
	f := deck(body + title("점검"))
	f[first] = strings.Replace(f[first], "<p:spTree>", `<p:bg><p:bgPr><a:gradFill><a:path path="rect"><a:fillToRect l="1"/></a:path></a:gradFill></p:bgPr></p:bg><p:spTree>`, 1)
	f[links] = rels(rel("l", "hyperlink", "https://example.invalid/test"), rel("notes", "notesSlide", "../notesSlides/n.xml"))
	f["ppt/notesSlides/n.xml"] = "<p:notes " + ns + "><p:cSld><p:spTree>" + shape("3", para(" 노트 ")) + "</p:spTree></p:cSld></p:notes>"
	f["docProps/core.xml"] = `<core xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title> 문서 제목 </dc:title></core>`
	return save(t, "글자 검증.pptx", pack(t, f))
}

func readVerified(t *testing.T, path string) model.Document {
	t.Helper()
	r := pptx.Reader{}
	d, err := r.Read(t.Context(), model.SourceRef{Source: "docs", Path: path}, path)
	if err != nil {
		t.Fatal(err)
	}
	verified(t, r, path, d)
	return d
}

func TestVerifyChanges(t *testing.T) {
	path := verificationDeck(t)
	d := readVerified(t, path)
	if d.Status != "partial" || len(d.Blocks) != 4 || len(d.Gaps) != 4 || d.Title != " 문서 제목 " ||
		d.Blocks[0].Text != " []()<>!\"' \n둘  셋 " || !d.Blocks[0].Hidden || d.Blocks[1].RowSpan != 3 || d.Blocks[1].ColSpan != 2 ||
		d.Blocks[3].Loc != "slide[1]/notes/p[1]" || d.Ignored["a:fillToRect"] != 1 {
		t.Fatal(d)
	}
	original := encoded(t, d)
	for name, edit := range map[string]func(*model.Document){
		"블록 삭제":  func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"블록 추가":  func(d *model.Document) { d.Blocks = append(d.Blocks, d.Blocks[1]) },
		"블록 순서":  func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
		"위치":     func(d *model.Document) { d.Blocks[3].Loc = "slide[1]/notes/p[2]" },
		"종류":     func(d *model.Document) { d.Blocks[2].Kind = "paragraph" },
		"제목":     func(d *model.Document) { d.Blocks[0].Headings[0] += " " },
		"숨김":     func(d *model.Document) { d.Blocks[0].Hidden = false },
		"목록 깊이":  func(d *model.Document) { d.Blocks[0].ListDepth++ },
		"칸 깊이":   func(d *model.Document) { d.Blocks[1].ParagraphDepths[0]++ },
		"행 병합":   func(d *model.Document) { d.Blocks[1].RowSpan = 0 },
		"열 병합":   func(d *model.Document) { d.Blocks[1].ColSpan++ },
		"누락 삭제":  func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"누락 추가":  func(d *model.Document) { d.Gaps = append(d.Gaps, d.Gaps[0]) },
		"누락 순서":  func(d *model.Document) { d.Gaps[0], d.Gaps[1] = d.Gaps[1], d.Gaps[0] },
		"누락 위치":  func(d *model.Document) { d.Gaps[0].Loc = "document" },
		"누락 출처":  func(d *model.Document) { d.Gaps[0].Sources = nil },
		"상세 덧붙임": func(d *model.Document) { d.Gaps[0].Detail += " " },
		"이유":     func(d *model.Document) { d.Gaps[0].Reason = "image" },
		"원문":     func(d *model.Document) { d.SourceValues[0].Value += " " },
		"원문 출처":  func(d *model.Document) { d.SourceValues[0].Source += "x" },
		"원문 순서":  func(d *model.Document) { d.SourceValues[0], d.SourceValues[1] = d.SourceValues[1], d.SourceValues[0] },
		"상태":     func(d *model.Document) { d.Status = "ok" },
		"문서 제목":  func(d *model.Document) { d.Title = "" },
		"원본":     func(d *model.Document) { d.Ref.Revision += "1" },
		"합계":     func(d *model.Document) { d.Trace.Attributes.Total++ },
		"무시":     func(d *model.Document) { d.Ignored["a:rPr"]++ },
	} {
		t.Run(name, func(t *testing.T) {
			var changed model.Document
			if err := json.Unmarshal(original, &changed); err != nil {
				t.Fatal(err)
			}
			edit(&changed)
			if (pptx.Reader{}).Verify(t.Context(), d.Ref, path, encoded(t, changed)) == nil {
				t.Fatal("변조 통과")
			}
		})
	}
}

// 글자마다 삭제·교체하고 모든 경계에 글자와 공백을 넣는다. 공백·구두점도 예외가 없다.
func TestVerifyEveryRune(t *testing.T) {
	samples, err := filepath.Glob("testdata/*.pptx")
	if err != nil || len(samples) < 3 {
		t.Fatal(samples, err)
	}
	for _, path := range append(samples, verificationDeck(t)) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			d := readVerified(t, path)
			for i, b := range d.Blocks {
				reject := func(value string) {
					t.Helper()
					d.Blocks[i].Text = value
					if (pptx.Reader{}).Verify(t.Context(), d.Ref, path, encoded(t, d)) == nil {
						t.Fatalf("%s: %q → %q 통과", b.Loc, b.Text, value)
					}
				}
				chars := []rune(b.Text)
				for j := 0; j <= len(chars); j++ {
					left, right := string(chars[:j]), string(chars[j:])
					reject(left + " " + right)
					reject(left + "추" + right)
					if j < len(chars) {
						after := string(chars[j+1:])
						reject(left + after)
						replacement := "변"
						if chars[j] == '변' {
							replacement = "경"
						}
						reject(left + replacement + after)
					}
				}
				d.Blocks[i] = b
			}
		})
	}
}

func TestVerifyJSON(t *testing.T) {
	path := verificationDeck(t)
	d := readVerified(t, path)
	original := string(encoded(t, d))
	reject := func(raw string) {
		t.Helper()
		if raw == original || (pptx.Reader{}).Verify(t.Context(), d.Ref, path, []byte(raw)) == nil {
			t.Fatalf("거부되지 않음: %s", raw)
		}
	}
	// 각 객체의 원래 키 앞에 동일한 키를 한 번 더 둔다. 뒤 값만 읽으면 원래 결과가 된다.
	for _, key := range []string{"status", "path", "kind", "reason", "source_values", "value", "a:rPr", "elements", "texts", "attributes", "total", "handled", "reported"} {
		q := `"` + key + `":`
		for _, extra := range []string{key, strings.ToUpper(key), "unexpected"} {
			reject(strings.Replace(original, q, `"`+extra+`":null,`+q, 1))
		}
	}
	reject(strings.Replace(original, `"status":`, `"\u0073tatus":"partial","status":`, 1))
	reject(strings.Replace(original, "점검", "\xff", 1))
	reject(original + "{}")
	reject(original + "#")
	reject(original[:len(original)-1])
}

func TestWriteAndRecheck(t *testing.T) {
	r := pptx.Reader{}
	path := verificationDeck(t)
	ref := model.SourceRef{Source: "docs", Path: `C:\한글 문서\발표.pptx`}
	out := filepath.Join(t.TempDir(), "저장 결과.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{path, out + ".txt"} {
		if _, err := r.WriteJSON(t.Context(), ref, path, dest); err == nil {
			t.Fatal(dest)
		}
	}
	d, err := r.WriteJSON(t.Context(), ref, path, out)
	if err != nil || d.Status != "partial" {
		t.Fatal(d, err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Verify(t.Context(), ref, path, raw); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("원본 변경", err)
	}
	if err := r.Verify(t.Context(), ref, "testdata/정상 발표.pptx", raw); err == nil {
		t.Fatal("다른 원본 통과")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Verify(ctx, ref, path, raw); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
