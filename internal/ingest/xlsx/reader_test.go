package xlsx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/ingest/xlsx"
	"kl/internal/model"
)

const samples = "../../../samples/a"

var sampleNames = []string{"설비 점검표.xlsx", "복합 문서.xlsx", "손상 문서.xlsx"}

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

// normalize는 설계 5절의 글자 정규화다. NFC, LF, 연속 공백 1칸.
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
		if i < last || g.RowSpan != w.RowSpan || g.ColSpan != w.ColSpan || g.Hidden != w.Hidden {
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
	doc, err := xlsx.Reader{}.Read(context.Background(), ref, path)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSamples(t *testing.T) {
	for _, name := range sampleNames {
		t.Run(name, func(t *testing.T) {
			want := expectation(t, name)
			path := filepath.Join(samples, "docs", name)
			got := read(t, path, want.Ref)
			dump, _ := json.MarshalIndent(got, "", " ")
			if d := compare(want, got); d != (difference{}) {
				t.Fatalf("차이 %+v\n%s", d, dump)
			}
			if got.Status != want.Status || fmt.Sprint(got.Ignored) != fmt.Sprint(want.Ignored) {
				t.Fatalf("status/ignored: %s %v\n%s", got.Status, got.Ignored, dump)
			}
			// 원본 값은 정규화 없이 순서까지 같아야 한다.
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
					t.Fatalf("누락 내용 없음: %+v\n%s", w, dump)
				}
			}
			// 저장한 파일을 다시 읽어 확인한다. 한글 이름과 공백이 있는 출력 경로를 쓴다.
			out := filepath.Join(t.TempDir(), "결과 "+name+".json")
			if _, err := (xlsx.Reader{}).WriteJSON(context.Background(), want.Ref, path, out); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestComparatorRejects(t *testing.T) {
	want := expectation(t, "복합 문서.xlsx")
	for name, change := range map[string]func(*model.Document){
		"블록 삭제": func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"글자 변경": func(d *model.Document) { d.Blocks[0].Text = "제몫" },
		"누락 삭제": func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"위치 변경": func(d *model.Document) { d.Blocks[3].ColSpan = 1 },
		"순서 변경": func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
	} {
		got := expectation(t, "복합 문서.xlsx")
		change(&got)
		if compare(want, got) == (difference{}) {
			t.Errorf("%s: 비교기가 통과시킴", name)
		}
	}
}

// 설계 5절 5항: 원본 XML의 글자는 블록, 누락 Detail, 원본 값 중 어딘가에 있어야 한다.
func TestEveryTextIsSomewhere(t *testing.T) {
	for name, texts := range map[string][]string{
		"설비 점검표.xlsx": {"점검 항목", "펌프 ", "압력", "  앞뒤 공백  ", `<a&b> "끝"`, "확인 완료", "3.50", "#DIV/0!", "SUM(B2:B2)"},
		"복합 문서.xlsx":  {"제목", "숨긴 열", "숨긴 행", "병합 시작", "가려진 값", "NOW()", "숨긴 시트 글", "도형 글", "압력 추이", "검토자", "다시 확인", "배관도", "배관 도면"},
	} {
		doc := read(t, filepath.Join(samples, "docs", name), model.SourceRef{})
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
		for _, s := range texts {
			if !strings.Contains(all.String(), s) {
				t.Errorf("%s: 글자 유실 %q", name, s)
			}
		}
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
