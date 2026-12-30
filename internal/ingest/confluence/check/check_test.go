package check_test

// 이 패키지의 시험은 읽기 코드를 쓰지 않는다. 기대값은 손으로 적은 samples의 JSON이다.

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kl/internal/ingest/confluence/check"
	"kl/internal/model"
)

const samples = "../../../../samples/a"

func expectation(t *testing.T, name string) (model.Document, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(samples, "expected/read/wiki", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var d model.Document
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d, filepath.Join(samples, "wiki", name)
}

func verify(t *testing.T, d model.Document, path string) error {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	ref := d.Ref
	ref.Revision = "" // 버전은 meta.json에서 확인해야 한다.
	return check.Verify(context.Background(), ref, path, b, 0)
}

func TestVerifyHandWrittenExpectations(t *testing.T) {
	type change = func(*model.Document)
	for name, changes := range map[string]map[string]change{
		"t112-instruction.xhtml": {
			"지시문 누락 삭제": func(d *model.Document) { d.Gaps = d.Gaps[1:] },
			"누락 없이 ok":  func(d *model.Document) { d.Gaps, d.Status = []model.Gap{}, "ok" },
			"지시문 값 변경":  func(d *model.Document) { d.Gaps[0].Detail = "처리 지시문: <?custom?>" },
			"출처 삭제":     func(d *model.Document) { d.Gaps[0].Sources = nil },
			"주석 수":      func(d *model.Document) { d.Ignored = map[string]int{} },
		},
		"t112-code-language.xhtml": {
			"언어 삭제": func(d *model.Document) { d.Blocks[0].Language = "" },
			"언어 변경": func(d *model.Document) { d.Blocks[0].Language = "c" },
		},
		"t112-verify.xhtml": {
			"문단 번호":  func(d *model.Document) { d.Blocks[1].Loc = "body/p[99]" },
			"공백":     func(d *model.Document) { d.Blocks[1].Text = "첫째문단" },
			"버전":     func(d *model.Document) { d.Ref.Revision = "999" },
			"종류":     func(d *model.Document) { d.Blocks[2].Kind = "paragraph" },
			"제목 경로":  func(d *model.Document) { d.Blocks[1].Headings = nil },
			"목록 깊이":  func(d *model.Document) { d.Blocks[2].ListDepth = 2 },
			"블록 순서":  func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
			"없는 언어":  func(d *model.Document) { d.Blocks[1].Language = "go" },
			"실패로 위장": func(d *model.Document) { d.Status, d.Trace = "failed", nil },
		},
	} {
		d, path := expectation(t, name)
		if err := verify(t, d, path); err != nil {
			t.Errorf("%s: 원본 기대값 거부: %v", name, err)
		}
		for label, mutate := range changes {
			d, _ := expectation(t, name)
			mutate(&d)
			if verify(t, d, path) == nil {
				t.Errorf("%s %s: 통과", name, label)
			}
		}
	}
}

// 읽기와 함께 쓰는 것은 model의 타입뿐이다. 읽기 패키지는 이 패키지를 호출하는 쪽이라
// 반대 방향의 import는 순환이 된다. 대사 패키지 xmlverify도 읽기 코드에서 쓰지 않는다.
func TestIndependentOfReader(t *testing.T) {
	imports := func(pattern string) (out map[string][]string) {
		out = map[string][]string{}
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatal(pattern, err)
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
				path, _ := strconv.Unquote(spec.Path.Value)
				if strings.HasPrefix(path, "kl/") {
					out[file] = append(out[file], path)
				}
			}
		}
		return out
	}
	allowed := []string{"kl/internal/model", "kl/internal/xmlverify"}
	for _, pattern := range []string{"*.go", "../../../xmlverify/*.go"} {
		for file, paths := range imports(pattern) {
			for _, p := range paths {
				if !slices.Contains(allowed, p) {
					t.Errorf("%s: %s", file, p)
				}
			}
		}
	}
	for file, paths := range imports("../*.go") {
		if slices.Contains(paths, "kl/internal/xmlverify") {
			t.Errorf("%s: 읽기가 대사 코드를 씀", file)
		}
		// 확인 패키지를 부르는 곳은 저장·확인 연결부 하나뿐이다.
		if slices.Contains(paths, "kl/internal/ingest/confluence/check") && filepath.Base(file) != "verify.go" {
			t.Errorf("%s: 변환 코드가 확인 코드를 씀", file)
		}
	}
}
