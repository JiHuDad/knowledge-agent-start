package check_test

// 이 패키지의 시험은 읽기 코드를 쓰지 않는다. 기대값은 손으로 적은 samples의 JSON이다.
// 누락 행의 원본 단위 목록과 처리 합계는 아래에서 손으로 채운다.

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

	"kl/internal/ingest/xlsx/check"
	"kl/internal/model"
)

const samples = "../../../../samples/a"

func expectation(t *testing.T) (model.Document, string) {
	t.Helper()
	const name = "설비 점검표.xlsx"
	data, err := os.ReadFile(filepath.Join(samples, "expected/read/docs", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc model.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	// 견본 XML에서 손으로 센 원본 단위 수다. 누락이 없으므로 모두 처리다.
	all := func(n int) model.Count { return model.Count{Total: n, Handled: n} }
	doc.Trace = &model.Trace{Elements: all(65), Texts: all(17), Attributes: all(55)}
	return doc, filepath.Join(samples, "docs", name)
}

func verify(t *testing.T, doc model.Document, path string) error {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return check.Verify(context.Background(), doc.Ref, path, b, check.Limits{})
}

func TestVerifyHandWritten(t *testing.T) {
	doc, path := expectation(t)
	if err := verify(t, doc, path); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	for name, change := range map[string]func(*model.Document){
		"블록 삭제": func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"블록 추가": func(d *model.Document) { d.Blocks = append(d.Blocks, d.Blocks[0]) },
		"순서":    func(d *model.Document) { d.Blocks[1], d.Blocks[2] = d.Blocks[2], d.Blocks[1] },
		"글자":    func(d *model.Document) { d.Blocks[1].Text = "펌프압력" },
		"앞뒤 공백": func(d *model.Document) { d.Blocks[5].Text = "앞뒤 공백" },
		"숫자 표기": func(d *model.Document) { d.Blocks[2].Text = "3.5" },
		"위치":    func(d *model.Document) { d.Blocks[1].Loc = "sheet[점검]/A9" },
		"병합":    func(d *model.Document) { d.Blocks[0].ColSpan = 3 },
		"숨김":    func(d *model.Document) { d.Blocks[0].Hidden = true },
		"종류":    func(d *model.Document) { d.Blocks[0].Kind = "paragraph" },
		"수식 삭제": func(d *model.Document) { d.SourceValues = append(d.SourceValues[:1], d.SourceValues[2:]...) },
		"시트 이름": func(d *model.Document) { d.SourceValues[0].Value = "점검 " },
		"없던 누락": func(d *model.Document) { d.Status, d.Gaps = "partial", []model.Gap{{Loc: "document", Reason: "empty"}} },
		"상태":    func(d *model.Document) { d.Status = "partial" },
		"제외 수":  func(d *model.Document) { d.Ignored["c"] = 2 },
		"합계":    func(d *model.Document) { d.Trace.Texts.Total++ },
		"합계 삭제": func(d *model.Document) { d.Trace = nil },
		"참조":    func(d *model.Document) { d.Ref.Path = "다른.xlsx"; d.Ref.SHA256 = "0" },
		"제목":    func(d *model.Document) { d.Title = "지어낸 제목" },
		"거부로 바꿔치기": func(d *model.Document) {
			d.Status, d.Blocks, d.Trace, d.SourceValues, d.Ignored = "failed", []model.Block{}, nil, nil, map[string]int{}
			d.Gaps = []model.Gap{{Loc: "document", Reason: "corrupt", Detail: "x"}}
		},
	} {
		doc, path := expectation(t)
		ref := doc.Ref
		change(&doc)
		b, _ := json.Marshal(doc)
		if check.Verify(context.Background(), ref, path, b, check.Limits{}) == nil {
			t.Errorf("%s: 통과함", name)
		}
	}
	doc, path := expectation(t)
	b, _ := json.Marshal(doc)
	for name, raw := range map[string]string{
		// 중복 키 감지가 아니라 후행 쓰레기 거부를 본다. 중복 키는 공용 xmlverify.Decode의 알려진 한계다.
		"뒤따른 쓰레기": string(b) + "x",
		"모르는 키":   strings.Replace(string(b), `"status"`, `"extra":1,"status"`, 1),
		"뒤따른 내용":  string(b) + "{}",
		"깨진 바이트":  strings.Replace(string(b), "점검 항목", "\xff", 1),
	} {
		if check.Verify(context.Background(), doc.Ref, path, []byte(raw), check.Limits{}) == nil {
			t.Errorf("%s: 통과함", name)
		}
	}
}

// 누락이 있는 결과에서 누락 행을 건드리면 거부한다.
func TestVerifyRejectsGapTampering(t *testing.T) {
	path := filepath.Join(samples, "docs", "손상 문서.xlsx")
	doc := model.Document{Status: "failed", Blocks: []model.Block{}, Ignored: map[string]int{},
		Gaps: []model.Gap{{Loc: "document", Reason: "corrupt", Detail: "ZIP을 열 수 없음"}}}
	if err := verify(t, doc, path); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Document){
		"누락 삭제": func(d *model.Document) { d.Gaps = []model.Gap{} },
		"이유 변경": func(d *model.Document) { d.Gaps[0].Reason = "limit" },
		"ok로":   func(d *model.Document) { d.Status, d.Gaps = "ok", []model.Gap{} },
	} {
		d := doc
		d.Gaps = append([]model.Gap{}, doc.Gaps...)
		change(&d)
		if verify(t, d, path) == nil {
			t.Errorf("%s: 통과함", name)
		}
	}
}

func TestIndependentOfReader(t *testing.T) {
	allowed := map[string]bool{"kl/internal/model": true, "kl/internal/xmlverify": true}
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
			if p, _ := strconv.Unquote(spec.Path.Value); strings.HasPrefix(p, "kl/") && !allowed[p] {
				t.Errorf("%s: 허용하지 않은 import %s", file, p)
			}
		}
	}
}
