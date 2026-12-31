package code

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCtagsInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	dir := filepath.Join(t.TempDir(), "가짜 도구")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TMPDIR", dir)
	t.Setenv("KL_TEST_SECRET", "not for ctags")
	const script = `#!/bin/sh
set -eu
[ "$1" = --options=NONE ]
[ "$2" = --output-format=json ]
[ "$3" = --fields=+neKSZ ]
[ -z "${KL_TEST_SECRET-}" ]
case "$#" in
  5) input="$5" ;;
  7) [ "$5" = -I ] && [ "$6" = Q_DECLARE,_M2 ] || exit 1
     input="$7" ;;
  *) exit 1 ;;
esac
case "$input" in
  */src.c|*/src.C) [ "$4" = --language-force=C ] ;;
  *) [ "$4" = --language-force=C++ ] ;;
esac
case "$input" in
  */src.cc)
    [ "$#" = 7 ] ;;
  */src.CPP)
    [ "$#" = 5 ]
    [ "$(/bin/cat "$input")" = '// 한글
int f() {}' ] ;;
  */src.cpp)
    [ "$(/bin/cat "$input")" = '// fallback
int f() {}' ] ;;
  */src.c|*/src.C|*/src.CC|*/src.HPP|*/src.h|*/src.hh|*/src.cxx)
    [ "$#" = 5 ] ;;
  *) exit 1 ;;
esac
echo '{"_type":"tag","name":"f","line":2,"kind":"function","signature":"()","end":2}'
`
	if err := os.WriteFile(filepath.Join(dir, "ctags"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	doc := read(t, Reader{}, "// \xc7\xd1\xb1\xdb\r\nint f() {}\r")
	if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Text != "// 한글\nint f() {}" {
		t.Fatal(doc)
	}
	for _, ext := range []string{".c", ".C", ".CC", ".HPP", ".h", ".hh", ".cxx"} {
		t.Run(ext, func(t *testing.T) {
			const src = "// sample\nint f() {}"
			d := readWithExtension(t, Reader{}, src, ext)
			checkCoverage(t, d, src)
			if d.Status != "ok" || len(d.Gaps) != 0 || len(d.Blocks) != 1 ||
				d.Blocks[0].Kind != "code_function" || !slices.Equal(d.Blocks[0].Headings, []string{"f()"}) {
				t.Fatal(d)
			}
		})
	}
	if spans, err := (CtagsSplitter{}).Split(t.Context(), []string{"// fallback", "int f() {}"}); err != nil || len(spans) != 1 {
		t.Fatal(spans, err)
	}
	filtered := CtagsSplitter{Extension: ".cc", IgnoreMacros: []string{"Q_DECLARE", "_M2"}}
	if spans, err := filtered.Split(t.Context(), []string{"Q_DECLARE(Foo)", "int f() {}"}); err != nil || len(spans) != 1 {
		t.Fatal(spans, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "ctags" {
		t.Fatalf("temporary files left: %v %v", entries, err)
	}
}

func TestCtagsJSONVersions(t *testing.T) {
	// JSON 0.0 and 1.0 differ in how pseudo-tags describe a language and kind.
	for _, pseudo := range []string{
		`{"_type":"ptag","name":"TAG_ROLE_DESCRIPTION","parserName":"C++!function"}`,
		`{"_type":"ptag","name":"TAG_ROLE_DESCRIPTION","parserName":"C++","kindName":"function"}`,
	} {
		const record = `{"_type":"tag","name":"f","path":"src.CC","line":2,"kind":"function","scope":"A","scopeKind":"class","signature":"()","end":3}`
		tags, err := readTags(strings.NewReader(pseudo+"\n"+record), 3)
		want := tag{Type: "tag", Name: "f", Line: 2, End: 3, Kind: "function", Scope: "A", Signature: "()"}
		if err != nil || len(tags) != 1 || tags[0] != want {
			t.Fatalf("%s: %+v %v", pseudo, tags, err)
		}
	}
}

func TestCtagsInvalidIndex(t *testing.T) {
	const good = `{"_type":"tag","name":"f","line":1,"kind":"function","end":1}`
	for _, bad := range []string{"null", "{}", "[]", good + "\nnot JSON", strings.Replace(good, `"end":1`, `"end":2`, 1)} {
		if tags, err := readTags(strings.NewReader(bad), 1); !errors.Is(err, errCtags) || len(tags) != 0 {
			t.Errorf("accepted %q: %+v %v", bad, tags, err)
		}
	}
}

func TestCommentOwnershipAndVariables(t *testing.T) {
	const src = `/* detached
   comment */
namespace A {
// global
int value = 1;
// const
constexpr int limit = 2;
/* method */
// REQ-001
bool Unit::ok(int n, bool b) const { return b; }
}
# include "unused.h"
` + " \t\t\n" + `/* end */ // note`
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src, 12, 13)
	if doc.Status != "ok" || !reflect.DeepEqual(doc.Ignored, map[string]int{"include": 1, "blank_line": 1}) || len(doc.Blocks) != 8 {
		t.Fatal(doc)
	}
	for i, want := range []struct {
		loc, kind string
		names     []string
	}{
		{"L1-L2", "code_comment", nil},
		{"L3-L3", "code_other", nil},
		{"L4-L4", "code_comment", nil},
		{"L5-L5", "code_other", []string{"A", "value"}},
		{"L6-L7", "code_const", []string{"A", "limit"}},
		{"L8-L10", "code_function", []string{"A", "Unit", "ok(int n, bool b) const"}},
		{"L11-L11", "code_other", nil},
		{"L14-L14", "code_comment", nil},
	} {
		b := doc.Blocks[i]
		if b.Loc != want.loc || b.Kind != want.kind || !slices.Equal(b.Headings, want.names) {
			t.Error(b)
		}
	}
}

func TestSparseIndex(t *testing.T) {
	const src = "void prototype();\nvoid next();\n// comment\n#if CHECK\nvoid branch();\n#else\n#endif\n\nvoid last();"
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src, 8)
	if doc.Status != "partial" || len(doc.Blocks) != 4 || doc.Blocks[0].Kind != "code_comment" ||
		doc.Blocks[0].Loc != "L3-L3" || len(doc.Gaps) != 3 {
		t.Fatal(doc)
	}
	for i, loc := range []string{"L4-L4", "L6-L6", "L7-L7"} {
		if b := doc.Blocks[i+1]; b.Loc != loc || b.Kind != "code_other" || len(b.Headings) != 0 {
			t.Error(b)
		}
	}
	for i, loc := range []string{"L1-L2", "L5-L5", "L9-L9"} {
		g := doc.Gaps[i]
		if g.Loc != loc || g.Reason != "unknown_element" {
			t.Error(g)
		}
	}
}

func TestStandaloneComments(t *testing.T) {
	const src = "// header\n\t \n#include <sample.h>\n/* first\n * second */\n"
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src, 2, 3)
	if doc.Status != "ok" || !reflect.DeepEqual(doc.Ignored, map[string]int{"include": 1, "blank_line": 1}) ||
		len(doc.Blocks) != 2 || doc.Blocks[0].Loc != "L1-L1" || doc.Blocks[1].Loc != "L4-L5" {
		t.Fatal(doc)
	}
	for _, b := range doc.Blocks {
		if b.Kind != "code_comment" || len(b.Headings) != 0 {
			t.Fatal(b)
		}
	}
}

func TestCtagsUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ctags"), []byte("not executable"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := read(t, Reader{Splitter: CtagsSplitter{TempDir: dest}}, "int f() {}")
	if doc.Status != "unsupported" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "document" || doc.Gaps[0].Reason != "unsupported" || doc.Gaps[0].Detail == "" {
		t.Fatal(doc)
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatalf("temporary files left: %v %v", entries, err)
	}
}

func TestAnonymousNamesAndTypedefs(t *testing.T) {
	const src = `namespace {
typedef struct {
    int x;
} Point;
typedef enum { Low, High }
Level;
typedef union { float f; int i; } Value;
struct { int n; } state;
enum { Default };
union { long raw; } storage;
void hidden() {}
}
namespace Outer {
typedef struct { int y; } Nested;
}`
	want := []struct{ loc, names string }{
		{"L1-L1", ""},
		{"L2-L4", "(anonymous)/Point"},
		{"L5-L6", "(anonymous)/Level"},
		{"L7-L7", "(anonymous)/Value"},
		{"L8-L8", "(anonymous)/(anonymous)"},
		{"L9-L9", "(anonymous)/(anonymous)"},
		{"L10-L10", "(anonymous)/(anonymous)"},
		{"L11-L11", "(anonymous)/hidden()"},
		{"L12-L13", ""},
		{"L14-L14", "Outer/Nested"},
		{"L15-L15", ""},
	}
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src)
	if doc.Status != "ok" || len(doc.Blocks) != len(want) {
		t.Fatal(doc)
	}
	for i, w := range want {
		b := doc.Blocks[i]
		if b.Loc != w.loc || strings.Join(b.Headings, "/") != w.names ||
			w.names != "" && i != 7 && b.Kind != "code_type" {
			t.Errorf("%+v want %+v", b, w)
		}
	}
	for range 3 {
		if again := read(t, Reader{}, src); !reflect.DeepEqual(again, doc) {
			t.Fatal("unstable document", again)
		}
	}
}

func TestAmbiguousMacro(t *testing.T) {
	for _, src := range []string{
		"Q_DECLARE(Foo)\nvoid after() {\n}",
		`IMPLEMENT_DYNAMIC(CPumpDlg, CDialog)

BEGIN_MESSAGE_MAP(CPumpDlg, CDialog)
    ON_BN_CLICKED(IDC_STOP, &CPumpDlg::OnStop)
END_MESSAGE_MAP()

// REQ-PUMP-007
void CPumpDlg::OnStop()
{
    stop();
}`,
	} {
		doc := read(t, Reader{}, src)
		checkCoverage(t, doc, src)
		if doc.Status != "partial" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 ||
			doc.Gaps[0].Reason != "ambiguous_macro" || doc.Gaps[0].Loc != loc(1, strings.Count(src, "\n")+1) {
			t.Fatal(doc)
		}
	}
}

func TestFunctionHeaderExceptions(t *testing.T) {
	for _, src := range []string{
		`Pump::Pump() : running_(true), value_(0) {}`,
		`Pump::Pump()
  : running_(true),
    value_(start())
{
    run();
}`,
		`void test(
    int x = defaultValue()) // another()
    /* skip() */
{
    call();
}`,
		`void test()
    noexcept(noexcept(run()))
{}`,
	} {
		doc := read(t, Reader{}, src)
		checkCoverage(t, doc, src)
		if doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Kind != "code_function" || doc.Blocks[0].Text != src {
			t.Error(doc)
		}
	}
}

func TestCtagsIgnoreMacros(t *testing.T) {
	const src = "Q_DECLARE(Foo)\nvoid after() {}"
	doc := read(t, Reader{IgnoreMacros: []string{"Q_DECLARE", "_M2"}}, src)
	checkCoverage(t, doc, src)
	if len(doc.Blocks) != 1 || doc.Blocks[0].Kind != "code_function" || doc.Blocks[0].Loc != "L2-L2" ||
		!slices.Equal(doc.Blocks[0].Headings, []string{"after()"}) ||
		len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "L1-L1" || doc.Gaps[0].Reason != "macro" {
		t.Fatal(doc)
	}
	for _, bad := range []string{"@file", "Q+", "A=B", "A,B", "A(x)", "", "-a", "1a", "A\n", "한글"} {
		s := CtagsSplitter{IgnoreMacros: []string{"OK", bad}}
		if _, err := s.Split(t.Context(), []string{"int n;"}); err == nil || !strings.Contains(err.Error(), "ignore_macros") {
			t.Errorf("accepted %q or failed after validation: %v", bad, err)
		}
	}
}

func TestNamespaceBracesAndHeaderBoundaries(t *testing.T) {
	const src = `namespace Outer
{
namespace
{
// REQ-LOCAL
static int
hidden() { return 1; }
}
}`
	doc := read(t, Reader{}, src)
	checkCoverage(t, doc, src)
	if doc.Status != "ok" || len(doc.Blocks) != 3 || doc.Blocks[0].Loc != "L1-L4" ||
		doc.Blocks[1].Loc != "L5-L7" || !slices.Equal(doc.Blocks[1].Headings, []string{"Outer", "(anonymous)", "hidden()"}) ||
		doc.Blocks[2].Loc != "L8-L9" {
		t.Fatal(doc)
	}
}

func TestGuardedPrototypeTail(t *testing.T) {
	for _, tc := range []struct {
		decl  string
		valid bool
	}{
		{"int f(); BEGIN_PUMP_BLOCK(x)", false},
		{"int f(); @@@ $$$ garbage", false},
		{"int f(); /* ok */ more();", false},
		{"int f(); /* ok */ \"token\"", false},
		{"int f(); int value;", false},
		{"int f(); void g() {\n}", false},
		{"int f(); /* ok */ // ;", true},
		{"int f(int n = 1'000);", true},
		{"int f(const char *s = \";\"); // ok", true},
		{"int f(\n int n\n); /* ok */", true},
		{"int f(\n int n\n); /* ok */ garbage", false},
	} {
		src := "#ifndef H\n#define H\n" + tc.decl + "\n#endif"
		doc := readWithExtension(t, Reader{}, src, ".h")
		checkCoverage(t, doc, src)
		if tc.valid {
			if doc.Status != "ok" || len(doc.Blocks) != 4 || doc.Blocks[2].Text != tc.decl {
				t.Errorf("%q: %+v", tc.decl, doc)
			}
		} else if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != loc(3, 3+strings.Count(tc.decl, "\n")) {
			t.Errorf("%q: %+v", tc.decl, doc)
		}
	}
}

func TestPrototypeSourceExtent(t *testing.T) {
	for _, end := range []int{0, 3} {
		for _, tail := range []string{" /* ; */", " /* ; */ extra;"} {
			lines := []string{"int f(", " int n = 1", ");" + tail}
			s := prototypeSpan(lines, tag{Line: 1, End: end, Name: "f", Signature: "(int n = 1)"})
			if s.Start != 1 || s.End != 3 || (s.Kind == "code_other") != (tail == " /* ; */") {
				t.Errorf("end=%d tail=%q: %+v", end, tail, s)
			}
		}
	}
	s := prototypeSpan([]string{"int f()", "int y;"}, tag{Line: 1, Name: "f", Signature: "()"})
	if s.Reason == "" || s.End != 1 {
		t.Fatal(s)
	}
}

func TestPrototypeEndVersions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, end := range []string{"", `,"end":0`, `,"end":3`} {
		script := `#!/bin/sh
set -eu
[ "$#" = 6 ]
[ "$1 $2 $3 $4 $5" = "--options=NONE --output-format=json --fields=+neKSZ --language-force=C++ --kinds-C++=+p" ]
echo '{"_type":"tag","name":"H","line":2,"kind":"macro","end":2}'
echo '{"_type":"tag","name":"f","line":3,"kind":"prototype","typeref":"typename:int","signature":"()"` + end + `}'
`
		if err := os.WriteFile(filepath.Join(dir, "ctags"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		for _, tail := range []string{" // ok", " BEGIN_PUMP_BLOCK(x)", " @@@ $$$ garbage"} {
			src := "#ifndef H\n#define H\nint f();" + tail + "\n#endif"
			doc := readWithExtension(t, Reader{}, src, ".h")
			checkCoverage(t, doc, src)
			if tail == " // ok" {
				if doc.Status != "ok" || len(doc.Blocks) != 4 || !slices.Equal(doc.Blocks[2].Headings, []string{"f()"}) {
					t.Errorf("end %q: %+v", end, doc)
				}
			} else if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "L3-L3" {
				t.Errorf("end %q: %+v", end, doc)
			}
		}
	}
}
