package code

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

func read(t *testing.T, r Reader, data string) model.Document {
	t.Helper()
	return readWithExtension(t, r, data, ".CPP")
}

func readWithExtension(t *testing.T, r Reader, data, ext string) model.Document {
	t.Helper()
	path := filepath.Join(t.TempDir(), "합성 코드"+ext)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	ref := model.SourceRef{Source: "src", Path: `하위 폴더\합성 코드` + ext, Revision: "rev", SHA256: strings.Repeat("a", 64)}
	doc, err := r.Read(t.Context(), ref, path)
	if err != nil || doc.Ref != ref || doc.Blocks == nil || doc.Gaps == nil || doc.Ignored == nil {
		t.Fatalf("doc=%+v err=%v", doc, err)
	}
	return doc
}

// Check physical line ownership and verbatim text independently of the parser.
func checkCoverage(t *testing.T, doc model.Document, src string, ignored ...int) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	seen := make([]bool, len(lines))
	claim := func(loc string) string {
		t.Helper()
		var first, last int
		if _, err := fmt.Sscanf(loc, "L%d-L%d", &first, &last); err != nil || first < 1 || last < first || last > len(lines) {
			t.Fatalf("bad range %q", loc)
		}
		for i := first - 1; i < last; i++ {
			if seen[i] {
				t.Fatalf("overlap at L%d", i+1)
			}
			seen[i] = true
		}
		return strings.Join(lines[first-1:last], "\n")
	}
	for _, b := range doc.Blocks {
		if claim(b.Loc) != b.Text {
			t.Fatalf("text changed at %s", b.Loc)
		}
	}
	for _, g := range doc.Gaps {
		claim(g.Loc)
		if g.Reason == "" || g.Detail == "" {
			t.Fatalf("gap without explanation: %+v", g)
		}
	}
	count := 0
	for reason, n := range doc.Ignored {
		if reason != "include" && reason != "blank_line" {
			t.Errorf("unexpected ignored reason %q", reason)
		}
		if n <= 0 {
			t.Errorf("nonpositive ignored: %v", doc.Ignored)
		}
		count += n
	}
	if count != len(ignored) {
		t.Errorf("ignored %v, want lines %v", doc.Ignored, ignored)
	}
	for _, n := range ignored {
		claim(fmt.Sprintf("L%d-L%d", n, n))
	}
	for i := range lines {
		if !seen[i] {
			t.Errorf("missing L%d", i+1)
		}
	}
}

func TestSymbols(t *testing.T) {
	const src = `#include "sample.h"
// 단위
#define UNIT 5

namespace outer::inner {
/* 센서
 * 설명 */
class Sensor {
public:
  static constexpr int Limit = 10;
  // 읽기
  int read(int n) const {
    if (n > Limit) { return 0; } // }
    return n;
  }
};
}
`
	doc := read(t, Reader{}, "\uFEFF"+strings.ReplaceAll(src, "\n", "\r\n"))
	if doc.Status != "ok" || len(doc.Gaps) != 0 {
		t.Fatalf("%+v", doc)
	}
	checkCoverage(t, doc, src, 1, 4)
	if !reflect.DeepEqual(doc.Ignored, map[string]int{"include": 1, "blank_line": 1}) {
		t.Fatal(doc.Ignored)
	}
	want := []struct{ loc, kind, names string }{
		{"L2-L3", "code_macro", "UNIT"},
		{"L5-L5", "code_other", ""},
		{"L6-L16", "code_type", "outer/inner/Sensor"},
		{"L17-L17", "code_other", ""},
	}
	if len(doc.Blocks) != len(want) {
		t.Fatal(doc.Blocks)
	}
	for i, w := range want {
		b := doc.Blocks[i]
		if b.Loc != w.loc || b.Kind != w.kind || strings.Join(b.Headings, "/") != w.names {
			t.Errorf("%d: %+v want %+v", i, b, w)
		}
	}
}

func TestLiteralsOverloadsAndComments(t *testing.T) {
	const src = `namespace Outer {
namespace Inner {
// 떨어진 설명

// 첫째
void Unit::run(
  int n)
{
  auto raw = u8R"tag(}"
#endif // {[
)tag";
  auto s = "\" } {"; /* ] */
  char c = '}';
}
void Unit::run(double n) { /* { */ }
}
}
`
	doc := read(t, Reader{}, src)
	if doc.Status != "ok" || len(doc.Blocks) != 5 || doc.Blocks[1].Kind != "code_comment" ||
		doc.Blocks[1].Loc != "L3-L3" || doc.Ignored["blank_line"] != 1 {
		t.Fatalf("%+v", doc)
	}
	checkCoverage(t, doc, src, 4)
	if doc.Blocks[0].Loc != "L1-L2" || doc.Blocks[4].Loc != "L16-L17" {
		t.Fatal(doc.Blocks)
	}
	names := []string{"run(int n)", "run(double n)"}
	for i, loc := range []string{"L5-L14", "L15-L15"} {
		b := doc.Blocks[i+2]
		if b.Kind != "code_function" || b.Loc != loc || !slices.Equal(b.Headings, []string{"Outer", "Inner", "Unit", names[i]}) {
			t.Errorf("%+v", b)
		}
	}
}

func TestCP949(t *testing.T) {
	// 81 41 is a UHC extension outside the KS X 1001 repertoire.
	doc := read(t, Reader{}, "// \xc7\xd1\xb1\xdb \x81\x41\r\nint f() { return 1; }\r\n")
	if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Kind != "code_function" || doc.Blocks[0].Text != "// 한글 갂\nint f() { return 1; }" {
		t.Fatal(doc)
	}
}

func TestDocumentProblems(t *testing.T) {
	for _, test := range []struct{ src, status, reason string }{
		{"", "partial", "empty"}, {"\uFEFF \r\n", "partial", "empty"}, {"\x00", "failed", "corrupt"},
		{"// 한글\x00", "failed", "corrupt"}, {"\xc7\xd1\x00", "failed", "corrupt"},
		{"// \xff", "failed", "corrupt"}, {"// \x81", "failed", "corrupt"}, {"// \x81\x40", "failed", "corrupt"},
	} {
		d := read(t, Reader{}, test.src)
		if d.Status != test.status || len(d.Blocks) != 0 || len(d.Gaps) != 1 || d.Gaps[0].Loc != "document" || d.Gaps[0].Reason != test.reason {
			t.Errorf("%q: %+v", test.src, d)
		}
	}
}

func TestIncludeGuard(t *testing.T) {
	const src = "#ifndef FOO_H\n#define FOO_H\nclass Foo {};\n#endif  // FOO_H\n"
	doc := readWithExtension(t, Reader{}, src, ".HPP")
	checkCoverage(t, doc, src)
	want := []model.Block{
		{Loc: "L1-L1", Kind: "code_other", Text: "#ifndef FOO_H"},
		{Loc: "L2-L2", Kind: "code_macro", Text: "#define FOO_H", Headings: []string{"FOO_H"}},
		{Loc: "L3-L3", Kind: "code_type", Text: "class Foo {};", Headings: []string{"Foo"}},
		{Loc: "L4-L4", Kind: "code_other", Text: "#endif  // FOO_H"},
	}
	if doc.Status != "ok" || len(doc.Gaps) != 0 || !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatal(doc)
	}
}

func TestGuardedHeaderPrototype(t *testing.T) {
	const src = "#ifndef H\n#define H\nint f();\n#endif"
	doc := readWithExtension(t, Reader{}, src, ".h")
	checkCoverage(t, doc, src)
	if doc.Status != "ok" || len(doc.Gaps) != 0 || len(doc.Blocks) != 4 ||
		doc.Blocks[2].Kind != "code_other" || doc.Blocks[2].Text != "int f();" ||
		!slices.Equal(doc.Blocks[2].Headings, []string{"f()"}) {
		t.Fatal(doc)
	}
	for _, tc := range []struct{ src, gap string }{
		{"#ifndef H\n#define OTHER\nint f();\n#endif", "L3-L3"},
		{"#ifndef H\n#define H\n#if FLAG\nint f();\n#else\n#endif\n#endif", "L4-L4"},
		{"#ifndef H\n#define H\nBEGIN_PUMP_BLOCK(reset);\n#endif", "L3-L3"},
	} {
		doc := readWithExtension(t, Reader{}, tc.src, ".h")
		checkCoverage(t, doc, tc.src)
		if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != tc.gap {
			t.Fatal(doc)
		}
	}
}

func TestConditionalGaps(t *testing.T) {
	for _, tc := range []struct {
		src        string
		directives []int
		gaps       []string
	}{
		{"#if FLAG\nvoid f();\n#else\n#endif", []int{1, 3, 4}, []string{"L2-L2 unknown_element"}},
		{"#if CHECK\nint fake();", nil, []string{"L1-L1 macro", "L2-L2 unknown_element"}},
		{"  # ifdef A\nBEGIN_PUMP_BLOCK(a)\n\t# elif B  \nBEGIN_PUMP_BLOCK(b)\n#else\n#endif // A",
			[]int{1, 3, 5, 6}, []string{"L2-L2 macro", "L4-L4 macro"}},
		{"#if_extra\n#elsewhere\n#endifx", nil, []string{"L1-L3 macro"}},
	} {
		doc := read(t, Reader{}, tc.src)
		checkCoverage(t, doc, tc.src)
		if doc.Status != "partial" || len(doc.Blocks) != len(tc.directives) || len(doc.Gaps) != len(tc.gaps) {
			t.Fatalf("%q: %+v", tc.src, doc)
		}
		for i, n := range tc.directives {
			if b := doc.Blocks[i]; b.Loc != loc(n, n) || b.Kind != "code_other" || len(b.Headings) != 0 {
				t.Error(b)
			}
		}
		for i, want := range tc.gaps {
			if g := doc.Gaps[i]; g.Loc+" "+g.Reason != want {
				t.Error(g)
			}
		}
	}
}

func TestDamagedConditionals(t *testing.T) {
	for _, tc := range []struct {
		src   string
		lines []int
	}{
		{"#ifndef H\n#define H\nclass A {};", []int{1}},
		{"#if FLAG\nint y;", []int{1}},
		{"int y;\n#endif\n#else", []int{2, 3}},
		{"#if X\n#endif BEGIN_BLOCK(x)\nint y;", []int{1, 2}},
		{"#if\n#ifdef\n#endif", []int{1, 2, 3}},
		{"#ifndef /* empty */\n#endif", []int{1, 2}},
		{"#if X\n#elif // empty\n#endif", []int{1, 2, 3}},
		{"#if X\n#else /* ignored */ token\n#endif", []int{1, 2, 3}},
		{"#if X\n#else\n#else\n#endif", []int{1, 2, 3, 4}},
		{"#if X\n#else\n#elif Y\n#endif", []int{1, 2, 3, 4}},
		{"#elif Y", []int{1}},
	} {
		doc := readWithExtension(t, Reader{}, tc.src, ".h")
		checkCoverage(t, doc, tc.src)
		if doc.Status != "partial" || len(doc.Gaps) != len(tc.lines) {
			t.Errorf("%q: %+v", tc.src, doc)
			continue
		}
		for i, n := range tc.lines {
			if g := doc.Gaps[i]; g.Loc != loc(n, n) || g.Reason != "macro" {
				t.Errorf("%q: %+v", tc.src, g)
			}
		}
	}
}

func TestNestedConditionals(t *testing.T) {
	const src = "#if A\n# ifdef B\n# elif C\n# else /* fallback */ // B\n# endif /* B */\n#endif // A"
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src)
	if doc.Status != "ok" || len(doc.Blocks) != 6 {
		t.Fatal(doc)
	}
	for _, b := range doc.Blocks {
		if b.Kind != "code_other" || len(b.Headings) != 0 {
			t.Error(b)
		}
	}
}

func TestBranchAcrossSymbol(t *testing.T) {
	for _, src := range []string{
		"void f() {\n#if CHECK\nrun();\n#endif\n}",
		"#ifdef WIDE\nvoid f(long a)\n#else\nvoid f(int a)\n#endif\n{\n  g();\n}",
		"#ifdef WIDE\nvoid f(long a) {\n#else\nvoid f(int a) {\n#endif\n  g();\n}",
		"#ifdef WIDE\nstruct Wide {\n#else\nstruct Narrow {\n#endif\n  int value;\n};",
	} {
		for _, ext := range []string{".c", ".cpp"} {
			doc := readWithExtension(t, Reader{}, src, ext)
			checkCoverage(t, doc, src)
			if doc.Status != "partial" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 ||
				doc.Gaps[0].Loc != loc(1, strings.Count(src, "\n")+1) || doc.Gaps[0].Reason != "macro" {
				t.Errorf("%s: %+v", ext, doc)
			}
		}
	}
}

func TestBranchExtent(t *testing.T) {
	for _, tc := range []struct {
		src   string
		spans []Span
		want  string
	}{
		// The group extends beyond the tag and includes another indexed statement.
		{"void f() {\n#if A\n}\n#else\nint y;\n}\n#endif", []Span{
			{Start: 1, End: 3, Kind: "code_function"}, {Start: 5, End: 5, Kind: "code_other"},
		}, "L1-L7"},
		// A later tag can expand backwards over earlier indexed branches.
		{"#if A\nstruct A {\n#elif B\nstruct B {\n#else\nstruct C {\n#endif\n};", []Span{
			{Start: 2, End: 2, Kind: "code_type"}, {Start: 6, End: 8, Kind: "code_type"},
		}, "L1-L8"},
	} {
		doc := model.Document{Status: "ok"}
		if err := assemble(&doc, strings.Split(tc.src, "\n"), tc.spans); err != nil {
			t.Fatal(err)
		}
		checkCoverage(t, doc, tc.src)
		if doc.Status != "partial" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 ||
			doc.Gaps[0].Loc != tc.want || doc.Gaps[0].Reason != "macro" {
			t.Errorf("%s: %+v", tc.src, doc)
		}
	}
}

func TestConditionalInsideSplitGap(t *testing.T) {
	const src = "#if FLAG\nBEGIN_PUMP_BLOCK(a)\n#else\nBEGIN_PUMP_BLOCK(b)\n#endif\nvoid f() {}"
	doc := model.Document{Status: "ok"}
	gap := Span{Start: 2, End: 6, Reason: "ambiguous_macro", Detail: "ambiguous header"}
	if err := assemble(&doc, strings.Split(src, "\n"), []Span{gap}); err != nil {
		t.Fatal(err)
	}
	checkCoverage(t, doc, src)
	if doc.Status != "partial" || len(doc.Blocks) != 3 || len(doc.Gaps) != 3 {
		t.Fatal(doc)
	}
	for i, n := range []int{1, 3, 5} {
		if b := doc.Blocks[i]; b.Kind != "code_other" || b.Loc != loc(n, n) || len(b.Headings) != 0 {
			t.Error(b)
		}
		if g := doc.Gaps[i]; g.Loc != loc(n+1, n+1) || g.Reason != gap.Reason || g.Detail != gap.Detail {
			t.Error(g)
		}
	}
}

func TestGaps(t *testing.T) {
	const src = `#define JOIN(a,b) a ## b
#define LONG(x) \
  ((x) + 1)
#if FLAG
void left() {}
# ifdef SECOND
}
# endif
#else
void right() {}
#endif
int safe() { return 0; }
void broken() {
  run();
`
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src)
	if doc.Status != "partial" || len(doc.Blocks) != 8 || len(doc.Gaps) != 3 {
		t.Fatal(doc)
	}
	for i, want := range []string{"L1-L1 code_macro", "L2-L3 code_macro", "L4-L4 code_other", "L5-L5 code_function",
		"L6-L6 code_other", "L8-L8 code_other", "L9-L9 code_other", "L11-L11 code_other"} {
		if b := doc.Blocks[i]; b.Loc+" "+b.Kind != want {
			t.Error(doc.Blocks)
		}
	}
	for i, loc := range []string{"L7-L7", "L10-L10", "L12-L14"} {
		if doc.Gaps[i].Loc != loc || doc.Gaps[i].Reason != "unknown_element" {
			t.Error(doc.Gaps)
		}
	}
}

func TestIndexedRegions(t *testing.T) {
	for _, test := range []struct{ src, kind, heading string }{
		{"Widget w(42);", "code_other", "w"},
		{"class Mixed { public: void f(); };", "code_type", "Mixed"},
		{"namespace A { int hidden(); }", "code_other", ""},
		{"template<typename T>\nT max(T a,T b) {return a;}", "code_function", "max(T a, T b)"},
		{"enum E { A, B };", "code_type", "E"},
		{"union U { int n; };", "code_type", "U"},
		{"typedef int Count;", "code_type", "Count"},
	} {
		doc := read(t, Reader{}, test.src)
		checkCoverage(t, doc, test.src)
		if len(doc.Blocks) != 1 || doc.Blocks[0].Kind != test.kind || strings.Join(doc.Blocks[0].Headings, "/") != test.heading {
			t.Fatal(doc)
		}
		if doc.Status != "ok" || len(doc.Gaps) != 0 || doc.Blocks[0].Text != test.src {
			t.Error(doc)
		}
	}
}

func TestUncertainRegions(t *testing.T) {
	for _, src := range []string{
		"void f() { if (v]) {} }", "void f( {", "}", "namespace N {\nint f();",
		"void f() {\n if (v]) {\n  int hidden();\n }\n}", "DEFINE(f);",
		"/* open\nvoid fake();", "int a; int b;", "void f() { auto x = R\"tag(};\n}",
	} {
		doc := read(t, Reader{}, src)
		checkCoverage(t, doc, src)
		if doc.Status != "partial" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 {
			t.Errorf("%q: %+v", src, doc)
		}
	}
}

func TestScopeBoundaries(t *testing.T) {
	const src = "class Box { public:\n  Box() {}\n};\nstruct Point { int x; };"
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src)
	if doc.Status != "ok" || len(doc.Blocks) != 2 || doc.Blocks[0].Kind != "code_type" || doc.Blocks[0].Loc != "L1-L3" ||
		!slices.Equal(doc.Blocks[0].Headings, []string{"Box"}) || doc.Blocks[1].Kind != "code_type" {
		t.Fatal(doc)
	}
	deep := strings.Repeat("namespace N {\n", 130) + "void nested() {}\n" + strings.Repeat("}\n", 130) + "void after() {}"
	doc = read(t, Reader{}, deep)
	checkCoverage(t, doc, deep)
	if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "L129-L133" ||
		!slices.Equal(doc.Blocks[len(doc.Blocks)-1].Headings, []string{"after()"}) {
		t.Fatal(doc.Status, doc.Gaps)
	}
}

func TestLongInputAndLimit(t *testing.T) {
	src := "// " + strings.Repeat("가", 100000) + "\nint f() {}"
	doc := read(t, Reader{MaxBytes: int64(len(src))}, src)
	if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Text != src {
		t.Fatal("long source changed")
	}
	doc = read(t, Reader{MaxBytes: int64(len(src) - 1)}, src)
	if doc.Status != "rejected" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "limit" {
		t.Fatal(doc.Status, doc.Gaps)
	}
}

type mockSplitter struct{ seen []string }

func (s *mockSplitter) Split(_ context.Context, lines []string) ([]Span, error) {
	s.seen = lines
	return []Span{{Start: 2, End: 2, Kind: "code_type", Headings: []string{"Custom"}}}, nil
}

func TestReplaceableSplitter(t *testing.T) {
	mock := new(mockSplitter)
	d := read(t, Reader{Splitter: mock}, "first\r\nsecond\r\nlast")
	want := []model.Block{{Loc: "L2-L2", Kind: "code_type", Headings: []string{"Custom"}, Text: "second"}}
	if !slices.Equal(mock.seen, []string{"first", "second", "last"}) || !reflect.DeepEqual(d.Blocks, want) || d.Status != "partial" || len(d.Gaps) != 2 || d.Gaps[0].Loc != "L1-L1" || d.Gaps[1].Loc != "L3-L3" {
		t.Fatal(d)
	}
}

func TestLeadingDeclarations(t *testing.T) {
	for _, test := range []struct{ kind, src string }{
		{"code_function", "// REQ-RT\nstatic int\nfoo(int a)\n{\n return a;\n}"},
		{"code_function", `/* declaration
   details */
// REQ-TMPL
template <
    typename T,
    // secondary type
    class U = int
>
[[nodiscard]]
static inline /* qualifier */
std::vector<T>
maxv(T a, T b) {
    return {};
}`},
		{"code_function", "// REQ-ATTR\n__declspec(dllexport)\nint\nfetch() {}"},
		{"code_type", "// REQ-CLASS\ntemplate<typename T>\nclass Box { T value; };"},
		{"code_type", "// REQ-STRUCT\ntypedef\nstruct\n{\n int n;\n}\nPoint;"},
		{"code_const", "// REQ-LIMIT\nstatic\nconstexpr int\nlimit = 3;"},
		{"code_macro", "// REQ-DEF\n/* definition */\n#define COUNT 4"},
	} {
		doc := read(t, Reader{}, test.src)
		checkCoverage(t, doc, test.src)
		if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Kind != test.kind || doc.Blocks[0].Text != test.src {
			t.Errorf("%s: %+v", test.src, doc)
		}
	}
}

func TestDeclarationBoundaries(t *testing.T) {
	const src = `// file
/* detached
   note */

// before include
#include "file.h"
#ifndef FLAG
// inside guard
#endif
int prototype();
// REQ-RUN
static void
run() {}
// after
// still detached

namespace A {
// REQ-CHECK
bool
check() { return true; }
}`
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src, 4, 6, 16)
	if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "L10-L10" || doc.Gaps[0].Reason != "unknown_element" {
		t.Fatal(doc)
	}
	want := []string{"L1-L3 code_comment", "L5-L5 code_comment", "L7-L7 code_other", "L8-L8 code_comment",
		"L9-L9 code_other", "L11-L13 code_function", "L14-L15 code_comment",
		"L17-L17 code_other", "L18-L20 code_function", "L21-L21 code_other"}
	if len(doc.Blocks) != len(want) {
		t.Fatal(doc)
	}
	for i, b := range doc.Blocks {
		if b.Loc+" "+b.Kind != want[i] || b.Kind == "code_comment" && len(b.Headings) != 0 {
			t.Error(b)
		}
	}
}

func TestHeaderStopsAtDirectiveAndBlank(t *testing.T) {
	const src = `// separate
#if ENABLED
// REQ-ONE
static int
one() { return 1; }
#endif
// separate too

// REQ-TWO
int
two() { return 2; }`
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src, 8)
	if doc.Status != "ok" || len(doc.Gaps) != 0 || len(doc.Blocks) != 6 ||
		doc.Blocks[0].Kind != "code_comment" || doc.Blocks[1].Kind != "code_other" || doc.Blocks[2].Loc != "L3-L5" ||
		doc.Blocks[3].Kind != "code_other" || doc.Blocks[4].Kind != "code_comment" || doc.Blocks[5].Loc != "L9-L11" {
		t.Fatal(doc)
	}
}
