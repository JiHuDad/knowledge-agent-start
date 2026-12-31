package check_test

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"kl/internal/ingest/markdown/check"
	"kl/internal/model"
)

const samples = "../../../../samples/a"

func loadSample(t *testing.T, name string) (model.Document, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(samples, "expected/read/docs", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc model.Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc, filepath.Join(samples, "docs", name)
}

func verifyDoc(t *testing.T, doc model.Document, path string) error {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return check.Verify(context.Background(), doc.Ref, path, b, 0)
}

func TestVerifyHandWritten(t *testing.T) {
	for _, name := range []string{"점검 안내서.md", "복합 문서.md", "손상 문서.md"} {
		t.Run(name, func(t *testing.T) {
			doc, path := loadSample(t, name)
			if err := verifyDoc(t, doc, path); err != nil {
				t.Fatalf("Verify(%s) failed: %v", name, err)
			}
		})
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	for name, change := range map[string]func(*model.Document){
		"블록 삭제":       func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"블록 추가":       func(d *model.Document) { d.Blocks = append(d.Blocks, d.Blocks[0]) },
		"표 식별자 변조":    func(d *model.Document) { d.Blocks[10].Table = "L18" },
		"머리글 변조":      func(d *model.Document) { d.Blocks[10].Header = "row" },
		"표 칸 공백 삭제":   func(d *model.Document) { d.Blocks[10].Text = "10bar" },
		"순서 변경":       func(d *model.Document) { d.Blocks[1], d.Blocks[2] = d.Blocks[2], d.Blocks[1] },
		"글자 변조":       func(d *model.Document) { d.Blocks[1].Text = "변조됨" },
		"코드 앞뒤 공백":    func(d *model.Document) { d.Blocks[len(d.Blocks)-1].Text = `fmt.Println("ok")` },
		"loc 변조":      func(d *model.Document) { d.Blocks[1].Loc = "L99-L99" },
		"kind 변조":     func(d *model.Document) { d.Blocks[1].Kind = "paragraph" },
		"language 변조": func(d *model.Document) { d.Blocks[len(d.Blocks)-1].Language = "rust" },
		"headings 변조": func(d *model.Document) { d.Blocks[2].Headings = nil },
		"목록 깊이 변조":    func(d *model.Document) { d.Blocks[4].ListDepth = 2 },
		"원본 값 변조":     func(d *model.Document) { d.SourceValues[0].Value = "./other.md" },
		"원본 값 삭제":     func(d *model.Document) { d.SourceValues = nil },
		"상태 변조":       func(d *model.Document) { d.Status = "partial" },
		"제외 수 변조":     func(d *model.Document) { d.Ignored["blank_line"] = 1 },
		"참조 변조":       func(d *model.Document) { d.Ref.Path = "other.md" },
	} {
		doc, path := loadSample(t, "점검 안내서.md")
		ref := doc.Ref
		change(&doc)
		b, _ := json.Marshal(doc)
		if check.Verify(context.Background(), ref, path, b, 0) == nil {
			t.Errorf("%s: 변조가 통과함", name)
		}
	}

	doc, path := loadSample(t, "점검 안내서.md")
	b, _ := json.Marshal(doc)
	rawStr := string(b)
	for name, tampered := range map[string]string{
		"최상위 중복 키": strings.Replace(rawStr, `"status":"ok"`, `"status":"partial","status":"ok"`, 1),
		"중첩 중복 키":  strings.Replace(rawStr, `"kind":"heading"`, `"kind":"code","kind":"heading"`, 1),
		"모르는 키":    strings.Replace(rawStr, `"status"`, `"extra":1,"status"`, 1),
		"뒤따르는 내용":  rawStr + "{}",
		"깨진 UTF-8": strings.Replace(rawStr, "점검", "\xff", 1),
	} {
		if check.Verify(context.Background(), doc.Ref, path, []byte(tampered), 0) == nil {
			t.Errorf("%s: 변조가 통과함", name)
		}
	}
}

func TestVerifyRejectsGapTampering(t *testing.T) {
	doc, path := loadSample(t, "복합 문서.md")
	if err := verifyDoc(t, doc, path); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Document){
		"누락 삭제":    func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"누락 이유 변경": func(d *model.Document) { d.Gaps[0].Reason = "image" },
		"원문 값 삭제":  func(d *model.Document) { d.Gaps[0].Detail = "외부 링크" },
	} {
		d := doc
		d.Gaps = append([]model.Gap{}, doc.Gaps...)
		change(&d)
		if verifyDoc(t, d, path) == nil {
			t.Errorf("%s: 변조가 통과함", name)
		}
	}
}

func TestIndependentOfReader(t *testing.T) {
	allowed := map[string]bool{
		"kl/internal/model":     true,
		"kl/internal/xmlverify": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		if src, err := os.ReadFile(file); err != nil || strings.Contains(string(src), "github.com/yuin/goldmark") {
			t.Fatalf("%s: Markdown 라이브러리 참조 금지 (%v)", file, err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			if p, _ := strconv.Unquote(spec.Path.Value); strings.HasPrefix(p, "kl/") && !allowed[p] {
				t.Errorf("%s: 허용하지 않은 import %s", file, p)
			}
		}
	}
}
