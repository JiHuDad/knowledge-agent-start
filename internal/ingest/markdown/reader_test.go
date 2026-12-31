package markdown_test

import (
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/ingest"
	"kl/internal/ingest/markdown"
	"kl/internal/ingest/markdown/check"
	"kl/internal/model"
)

const samplesDir = "../../../samples/a"

func writeTempMD(t *testing.T, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readAndVerify(t *testing.T, r markdown.Reader, ref model.SourceRef, path string) model.Document {
	t.Helper()
	doc, err := r.Read(context.Background(), ref, path)
	if err != nil {
		t.Fatalf("Read(%s) error: %v", path, err)
	}
	saved, err := ingest.Encode(doc)
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}
	if err := check.Verify(context.Background(), ref, path, saved, r.MaxBytes); err != nil {
		t.Fatalf("check.Verify(%s) failed: %v\nJSON:\n%s", path, err, string(saved))
	}
	return doc
}

// 예시 1: 정상 문서
func TestExample1_NormalDocument(t *testing.T) {
	src := "# 개요\n\n본문 첫 줄\n\n- 항목1\n  - 하위1\n\n```go\n  fmt.Println(\"hi\")  \n```\n"
	path := writeTempMD(t, "정상 문서.md", []byte(src))
	ref := model.SourceRef{Source: "docs", Path: "정상 문서.md"}
	doc := readAndVerify(t, markdown.Reader{}, ref, path)

	if doc.Status != "ok" {
		t.Fatalf("status = %q, want ok (gaps=%+v)", doc.Status, doc.Gaps)
	}
	if len(doc.Gaps) != 0 {
		t.Fatalf("gaps = %+v, want empty", doc.Gaps)
	}
	if doc.Ignored["blank_line"] != 3 {
		t.Fatalf("ignored.blank_line = %d, want 3", doc.Ignored["blank_line"])
	}
	wantBlocks := []model.Block{
		{Loc: "L1-L1", Kind: "heading", Text: "개요"},
		{Loc: "L3-L3", Kind: "paragraph", Text: "본문 첫 줄", Headings: []string{"개요"}},
		{Loc: "L5-L5", Kind: "list_item", Text: "항목1", Headings: []string{"개요"}, ListDepth: 1},
		{Loc: "L6-L6", Kind: "list_item", Text: "하위1", Headings: []string{"개요"}, ListDepth: 2},
		{Loc: "L8-L10", Kind: "code", Text: `  fmt.Println("hi")  `, Headings: []string{"개요"}, Language: "go"},
	}
	if !reflect.DeepEqual(doc.Blocks, wantBlocks) {
		t.Fatalf("blocks mismatch:\ngot:  %+v\nwant: %+v", doc.Blocks, wantBlocks)
	}
}

// 예시 2: GFM 표
func TestExample2_GFMTable(t *testing.T) {
	src := "| 항목 | 값 |\n|---|---|\n| 압력 | 10 bar |\n"
	path := writeTempMD(t, "table.md", []byte(src))
	ref := model.SourceRef{Source: "docs", Path: "table.md"}
	doc := readAndVerify(t, markdown.Reader{}, ref, path)

	if doc.Status != "ok" {
		t.Fatalf("status = %q, want ok", doc.Status)
	}
	if doc.Ignored["table_separator"] != 1 {
		t.Fatalf("ignored.table_separator = %d, want 1", doc.Ignored["table_separator"])
	}
	wantBlocks := []model.Block{
		{Loc: "L1-L1/c[1]", Table: "L1", Header: "col", Kind: "table_cell", Text: "항목"},
		{Loc: "L1-L1/c[2]", Table: "L1", Header: "col", Kind: "table_cell", Text: "값"},
		{Loc: "L3-L3/c[1]", Table: "L1", Kind: "table_cell", Text: "압력"},
		{Loc: "L3-L3/c[2]", Table: "L1", Kind: "table_cell", Text: "10 bar"},
	}
	if !reflect.DeepEqual(doc.Blocks, wantBlocks) {
		t.Fatalf("blocks mismatch:\ngot:  %+v\nwant: %+v", doc.Blocks, wantBlocks)
	}
}

// 예시 3: 그림·외부 링크·Raw HTML
func TestExample3_ImageExternalLinkRawHTML(t *testing.T) {
	src := "참고 [스펙](https://example.invalid/spec) 및 ![다이어그램](arch.png)\n\n<custom-tag>비밀</custom-tag>\n"
	path := writeTempMD(t, "complex.md", []byte(src))
	ref := model.SourceRef{Source: "docs", Path: "complex.md"}
	doc := readAndVerify(t, markdown.Reader{}, ref, path)

	if doc.Status != "partial" {
		t.Fatalf("status = %q, want partial", doc.Status)
	}
	if len(doc.Blocks) != 2 || doc.Blocks[0].Text != "참고 스펙 및 다이어그램" || doc.Blocks[1].Text != "<custom-tag>비밀</custom-tag>" {
		t.Fatalf("blocks = %+v, want preserved text", doc.Blocks)
	}
	wantGaps := []model.Gap{
		{Loc: "L1-L1", Reason: "external_ref", Detail: "외부 링크: https://example.invalid/spec"},
		{Loc: "L1-L1", Reason: "image", Detail: "이미지: ![다이어그램](arch.png)"},
		{Loc: "L3-L3", Reason: "unsupported", Detail: "Raw HTML: </custom-tag>"},
		{Loc: "L3-L3", Reason: "unsupported", Detail: "Raw HTML: <custom-tag>"},
	}
	if !reflect.DeepEqual(doc.Gaps, wantGaps) {
		t.Fatalf("gaps = %+v, want %+v", doc.Gaps, wantGaps)
	}
	wantValues := []model.SourceValue{
		{Source: "L1-L1/image", Value: "![다이어그램](arch.png)"},
		{Source: "L1-L1/link", Value: "https://example.invalid/spec"},
		{Source: "L1-L1/link_markup", Value: "[스펙](https://example.invalid/spec)"},
		{Source: "L3-L3/html", Value: "</custom-tag>"},
		{Source: "L3-L3/html", Value: "<custom-tag>"},
	}
	if !reflect.DeepEqual(doc.SourceValues, wantValues) {
		t.Fatalf("source_values mismatch:\ngot:  %+v\nwant: %+v", doc.SourceValues, wantValues)
	}
}

// 예시 4: 빈/공백 문서
func TestExample4_EmptyAndWhitespace(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"empty", ""},
		{"whitespace", "\n   \n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempMD(t, tc.name+".md", []byte(tc.src))
			ref := model.SourceRef{Source: "docs", Path: tc.name + ".md"}
			doc := readAndVerify(t, markdown.Reader{}, ref, path)
			if doc.Status != "partial" {
				t.Fatalf("status = %q, want partial", doc.Status)
			}
			if len(doc.Blocks) != 0 {
				t.Fatalf("blocks = %+v, want empty", doc.Blocks)
			}
			if len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "document" || doc.Gaps[0].Reason != "empty" {
				t.Fatalf("gaps = %+v, want document/empty", doc.Gaps)
			}
		})
	}
}

// 예시 5: 깨진 UTF-8 / NUL / 닫히지 않은 코드 펜스
func TestExample5_CorruptAndUnclosedFence(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"invalid_utf8", []byte{0xff, 0xfe}},
		{"nul_byte", []byte("abc\x00def")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempMD(t, tc.name+".md", tc.raw)
			ref := model.SourceRef{Source: "docs", Path: tc.name + ".md"}
			doc := readAndVerify(t, markdown.Reader{}, ref, path)
			if doc.Status != "failed" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" {
				t.Fatalf("unexpected doc: %+v", doc)
			}
		})
	}

	t.Run("unclosed_fence", func(t *testing.T) {
		src := "```python\nprint('hi')\n"
		path := writeTempMD(t, "unclosed.md", []byte(src))
		ref := model.SourceRef{Source: "docs", Path: "unclosed.md"}
		doc := readAndVerify(t, markdown.Reader{}, ref, path)
		if doc.Status != "partial" {
			t.Fatalf("status = %q, want partial", doc.Status)
		}
		if len(doc.Blocks) != 1 || doc.Blocks[0].Kind != "code" || doc.Blocks[0].Text != "print('hi')" || doc.Blocks[0].Language != "python" {
			t.Fatalf("blocks = %+v, want preserved code block", doc.Blocks)
		}
		if len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" || doc.Gaps[0].Loc != "L1-L2" {
			t.Fatalf("gaps = %+v, want L1-L2 corrupt", doc.Gaps)
		}
	})
}

// 예시 6: 크기 상한 초과, 심볼릭 링크, 디렉터리, 원본 불변
func TestExample6_LimitsAndSecurityRefusals(t *testing.T) {
	t.Run("size_limit", func(t *testing.T) {
		raw := bytes.Repeat([]byte("a"), 128)
		path := writeTempMD(t, "big.md", raw)
		ref := model.SourceRef{Source: "docs", Path: "big.md"}
		doc := readAndVerify(t, markdown.Reader{MaxBytes: 64}, ref, path)
		if doc.Status != "rejected" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "limit" {
			t.Fatalf("unexpected doc: %+v", doc)
		}
	})

	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		realPath := filepath.Join(dir, "real.md")
		if err := os.WriteFile(realPath, []byte("# hi\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		linkPath := filepath.Join(dir, "link.md")
		if err := os.Symlink(realPath, linkPath); err != nil {
			t.Skipf("symlink not supported: %v", err)
		}
		ref := model.SourceRef{Source: "docs", Path: "link.md"}
		doc := readAndVerify(t, markdown.Reader{}, ref, linkPath)
		if doc.Status != "rejected" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "unsupported" {
			t.Fatalf("unexpected doc: %+v", doc)
		}
	})

	t.Run("directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "folder.md")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		ref := model.SourceRef{Source: "docs", Path: "folder.md"}
		doc := readAndVerify(t, markdown.Reader{}, ref, dir)
		if doc.Status != "rejected" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "unsupported" {
			t.Fatalf("unexpected doc: %+v", doc)
		}
	})

	t.Run("source_immutable", func(t *testing.T) {
		orig := []byte("# 원본\n\n내용\n")
		path := writeTempMD(t, "immutable.md", orig)
		ref := model.SourceRef{Source: "docs", Path: "immutable.md"}
		_ = readAndVerify(t, markdown.Reader{}, ref, path)
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(orig, after) {
			t.Fatal("원본 파일이 변경됨")
		}
	})
}

// 합성 견본 3종 비교기 (설계 5절 기준). 블록·누락·원본 값은 순서대로 하나씩 짝짓는다.
type diffCounts struct {
	missing       int
	extra         int
	textDiff      int
	locDiff       int
	unreportedGap int
	wrongGap      int
	valueDiff     bool
	statusDiff    bool
	ignoredDiff   bool
}

func (d diffCounts) ok() bool { return d == diffCounts{} }

func normText(s string) string {
	s = norm.NFC.String(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

func compareDocs(want, got model.Document) diffCounts {
	var d diffCounts
	d.statusDiff = want.Status != got.Status
	d.ignoredDiff = !maps.Equal(want.Ignored, got.Ignored)
	d.valueDiff = !slices.Equal(want.SourceValues, got.SourceValues)
	d.missing = max(len(want.Blocks)-len(got.Blocks), 0)
	d.extra = max(len(got.Blocks)-len(want.Blocks), 0)
	for i := range min(len(want.Blocks), len(got.Blocks)) {
		w, g := want.Blocks[i], got.Blocks[i]
		if w.Loc != g.Loc {
			d.locDiff++
		}
		// 코드는 공백까지 그대로여야 한다.
		same := normText(w.Text) == normText(g.Text)
		if w.Kind == "code" {
			same = w.Text == g.Text
		}
		w.Loc, w.Text, g.Loc, g.Text = "", "", "", ""
		if !same || !reflect.DeepEqual(w, g) {
			d.textDiff++
		}
	}
	d.unreportedGap = max(len(want.Gaps)-len(got.Gaps), 0)
	d.wrongGap = max(len(got.Gaps)-len(want.Gaps), 0)
	for i := range min(len(want.Gaps), len(got.Gaps)) {
		if !reflect.DeepEqual(want.Gaps[i], got.Gaps[i]) {
			d.wrongGap++
		}
	}
	return d
}

func TestSyntheticSamples(t *testing.T) {
	names := []string{"점검 안내서.md", "복합 문서.md", "손상 문서.md"}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			inPath := filepath.Join(samplesDir, "docs", name)
			expPath := filepath.Join(samplesDir, "expected/read/docs", name+".json")
			rawExp, err := os.ReadFile(expPath)
			if err != nil {
				t.Fatal(err)
			}
			var want model.Document
			if err := json.Unmarshal(rawExp, &want); err != nil {
				t.Fatal(err)
			}
			got := readAndVerify(t, markdown.Reader{}, want.Ref, inPath)
			diff := compareDocs(want, got)
			if !diff.ok() {
				t.Fatalf("sample %s diff = %+v", name, diff)
			}
		})
	}
}

// 비교기 자체 시험 (설계 5절 6항: 블록 삭제·글자 변경·누락 삭제 모두 실패해야 함)
func TestComparatorSelfCheck(t *testing.T) {
	expPath := filepath.Join(samplesDir, "expected/read/docs", "복합 문서.md.json")
	raw, err := os.ReadFile(expPath)
	if err != nil {
		t.Fatal(err)
	}
	var base model.Document
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(*model.Document){
		"블록 1개 삭제":  func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"글자 1개 변경":  func(d *model.Document) { d.Blocks[0].Text = "복합 문세" },
		"위치 변경":     func(d *model.Document) { d.Blocks[1].Loc = "L4-L4" },
		"블록 순서":     func(d *model.Document) { d.Blocks[1], d.Blocks[2] = d.Blocks[2], d.Blocks[1] },
		"코드 공백":     func(d *model.Document) { d.Blocks[len(d.Blocks)-1].Text = "key:  value" },
		"중복 loc 블록": func(d *model.Document) { d.Blocks = append(d.Blocks, d.Blocks[0]) },
		"누락 1개 삭제":  func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"누락 설명 변경":  func(d *model.Document) { d.Gaps[0].Detail += "." },
		"원본 값 변경":   func(d *model.Document) { d.SourceValues[0].Value += "x" },
		"원본 값 삭제":   func(d *model.Document) { d.SourceValues = d.SourceValues[1:] },
		"제외 수 변경":   func(d *model.Document) { d.Ignored["blank_line"]++ },
		"상태 변경":     func(d *model.Document) { d.Status = "ok" },
	} {
		var mut model.Document
		if err := json.Unmarshal(raw, &mut); err != nil {
			t.Fatal(err)
		}
		change(&mut)
		if compareDocs(base, mut).ok() {
			t.Errorf("%s: 비교기가 잡지 못함", name)
		}
	}
}

// internal/ingest/markdown은 internal/xmlverify를 직접 참조하지 않아야 한다.
func TestReaderDoesNotImportXMLVerify(t *testing.T) {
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
				t.Errorf("%s: internal/xmlverify 직접 참조 금지", file)
			}
		}
	}
}

func TestFootnoteParents(t *testing.T) {
	path := writeTempMD(t, "참조.md", []byte("첫째[^x][^x]\n\n둘째[^x]\n\n`[^x]`\n\n[^x]: 내용\n"))
	doc := readAndVerify(t, markdown.Reader{}, model.SourceRef{Path: "참조.md"}, path)
	if len(doc.Blocks) != 4 || !slices.Equal(doc.Blocks[3].AttachedTo, []string{"L1-L1", "L3-L3"}) {
		t.Fatalf("%+v", doc)
	}
	doc.Blocks[3].AttachedTo = []string{"L4-L4"}
	data, err := ingest.Encode(doc)
	if err != nil || check.Verify(context.Background(), doc.Ref, path, data, 0) == nil {
		t.Fatal("wrong parent accepted", err)
	}
}
