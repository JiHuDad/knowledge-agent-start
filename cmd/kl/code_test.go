package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/validate"
)

func TestCodeReadAndTaskMake(t *testing.T) {
	x := taskSample(t, 0)
	x.configure(t, "internal", "A")
	cfg := string(must(t, x.config))
	sources := `sources:
  - {name: src, type: folder, path: 코드 원본, format: code}
  - {name: docs, type: folder, path: docs}
`
	cfg = cfg[:strings.Index(cfg, "sources:")] + sources + cfg[strings.Index(cfg, "kinds:"):]
	write(t, x.config, []byte(cfg))
	parsed, issues := validate.LoadConfig(x.config)
	if len(issues) != 0 || parsed == nil || parsed.Sources[0].Format != "code" || !parsed.Sources[0].SupportedReadFormat() {
		t.Fatal(issues)
	}
	src := filepath.Join(x.root, "코드 원본")
	files := map[string]string{}
	for _, ext := range []string{".c", ".CC", ".cpp", ".cxx", ".h", ".hh", ".HPP"} {
		name := "하위 폴더/읽기 시험" + ext
		data := "// 합성\nint sample() { return 7; }\n"
		if ext == ".cpp" {
			data = "// \xc7\xd1\xb1\xdb\r\nint sample() { return 7; }\r\n"
		}
		files[name] = data
		write(t, filepath.Join(src, name), []byte(data))
	}
	const md = "docs/점검 안내서.md"
	write(t, filepath.Join(x.root, md), sample(t, md))
	before := snapshot(t, src)
	out := filepath.Join(x.root, "out")
	x.docs = filepath.Join(out, "read")
	expected := readJSON[model.Document](t, filepath.Join(samples, "expected/read", md+".json"))
	wantExit := exitOK
	if expected.Status != "ok" {
		wantExit = exitFindings
	}
	if n, stdout, stderr := kl("read", "--config", x.config, "--out", out); n != wantExit {
		t.Fatalf("exit=%d %s %s", n, stdout, stderr)
	}
	if snapshot(t, src) != before {
		t.Fatal("source changed")
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.SourceErrors) != 0 || len(r.Documents) != len(files)+1 {
		t.Fatal(statuses(r), r.SourceErrors)
	}
	for name, data := range files {
		d := readJSON[model.Document](t, filepath.Join(x.docs, "src", name+".json"))
		if d.Ref.Path != name || d.Ref.Source != "src" || d.Ref.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) || d.Ref.Revision == "" || d.Status != "ok" || len(d.Blocks) != 1 || d.Blocks[0].Kind != "code_function" || d.Blocks[0].Loc != "L1-L2" {
			t.Fatalf("%s: %+v", name, d)
		}
		if strings.HasSuffix(name, ".cpp") && !strings.HasPrefix(d.Blocks[0].Text, "// 한글\n") {
			t.Fatal(d)
		}
	}
	// Compare the non-code reader to the existing sample answer in the same run.
	got := readJSON[model.Document](t, filepath.Join(x.docs, md+".json"))
	if got.Status != expected.Status || !reflect.DeepEqual(got.Blocks, expected.Blocks) || !reflect.DeepEqual(got.Gaps, expected.Gaps) {
		t.Fatalf("sample mismatch: %+v", got)
	}
	x.invoke(t, exitFindings, "make")
	x.calls(t, "")
	s := x.summary(t)
	if len(s.Skipped) != len(files) || len(s.Orders) == 0 {
		t.Fatal(s.Skipped, len(s.Orders))
	}
	for _, sk := range s.Skipped {
		if _, ok := files[sk.Ref.Path]; !ok || sk.Ref.Source != "src" || sk.Loc != "document" || sk.Reason != "not_applicable" {
			t.Fatal(sk)
		}
		delete(files, sk.Ref.Path)
	}
	for _, o := range s.Orders {
		if o.Ref.Source != "docs" || strings.Contains(string(must(t, filepath.Join(x.work, o.ID, "order-1.md"))), "int sample()") {
			t.Fatal(o.ID)
		}
	}
	if !strings.Contains(string(must(t, filepath.Join(x.work, "report.md"))), "대상 아님") {
		t.Fatal("missing code exclusion")
	}
}

func TestCodeReadRequiresFormatAndExtension(t *testing.T) {
	root := t.TempDir()
	cfg, out := filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	write(t, cfg, []byte(config("  - {name: docs, type: folder, path: docs}\n  - {name: src, type: folder, path: src, format: code}\n")))
	write(t, filepath.Join(root, "docs", "a.cpp"), []byte("int f();"))
	write(t, filepath.Join(root, "src", "b.hxx"), []byte("int f();"))
	write(t, filepath.Join(root, "src", "c.h"), []byte{0xff})
	write(t, filepath.Join(root, "src", "d.CC"), []byte("#if FLAG\nvoid f();\n#else\n#endif\n"))
	write(t, filepath.Join(root, "src", "e.c"), []byte("int g(void) {}"))
	write(t, filepath.Join(root, "src", "guard.HPP"), []byte("#ifndef FOO_H\n#define FOO_H\nclass Foo {};\n#endif\n"))
	if n, stdout, stderr := kl("read", "--config", cfg, "--out", out); n != exitFindings {
		t.Fatalf("%d %s %s", n, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	want := map[string]string{"docs:a.cpp": "unsupported", "src:b.hxx": "unsupported", "src:c.h": "failed",
		"src:d.CC": "partial", "src:e.c": "ok", "src:guard.HPP": "ok"}
	if !reflect.DeepEqual(statuses(r), want) || len(r.SourceErrors) > 0 {
		t.Fatal(statuses(r), r.SourceErrors)
	}
	guard := readJSON[model.Document](t, filepath.Join(out, "read/src/guard.HPP.json"))
	if guard.Status != "ok" || len(guard.Gaps) != 0 || len(guard.Blocks) != 4 ||
		guard.Blocks[0].Kind != "code_other" || guard.Blocks[1].Kind != "code_macro" ||
		guard.Blocks[2].Kind != "code_type" || guard.Blocks[3].Kind != "code_other" {
		t.Fatal(guard)
	}
	branch := readJSON[model.Document](t, filepath.Join(out, "read/src/d.CC.json"))
	directives := []model.Block{
		{Loc: "L1-L1", Kind: "code_other", Text: "#if FLAG"},
		{Loc: "L3-L3", Kind: "code_other", Text: "#else"},
		{Loc: "L4-L4", Kind: "code_other", Text: "#endif"},
	}
	if branch.Status != "partial" || !reflect.DeepEqual(branch.Blocks, directives) ||
		len(branch.Gaps) != 1 || branch.Gaps[0].Loc != "L2-L2" || branch.Gaps[0].Reason != "unknown_element" {
		t.Fatal(branch)
	}
	checkGapsMatch(t, out)
}

func TestCodeReadCtagsFallback(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "kl.yaml")
	const others = "  - {name: docs, type: folder, path: docs}\n  - {name: wiki, type: folder, path: wiki, format: confluence}\n"
	files := []string{"docs/점검 안내서.md", "docs/정비 절차서.docx", "docs/설비 점검표.xlsx", "docs/정상 발표.pptx", "wiki/pump-overview.xhtml"}
	for _, name := range append(files, "wiki/pump-overview.meta.json") {
		write(t, filepath.Join(root, name), sample(t, name))
	}
	write(t, filepath.Join(root, "docs/a.csv"), []byte("id,name\n1,sample\n"))
	files = append(files, "docs/a.csv")
	write(t, cfg, []byte(config(others)))
	baseline := filepath.Join(root, "baseline")
	if n, stdout, stderr := kl("read", "--config", cfg, "--out", baseline); n != exitOK {
		t.Fatalf("baseline exit=%d %s %s", n, stdout, stderr)
	}

	write(t, cfg, []byte(config("  - {name: src, type: folder, path: src, format: code}\n"+others)))
	write(t, filepath.Join(root, "src/env-example.cpp"), []byte("int f() {return 1;}"))
	for _, test := range []struct{ name, script string }{
		{"missing", ""},
		{"nonJSON", "echo 'f example.cpp 1'"},
		{"oldVersion", "exit 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bin := t.TempDir()
			if test.script != "" {
				if runtime.GOOS == "windows" {
					t.Skip("POSIX script fixture")
				}
				if err := os.WriteFile(filepath.Join(bin, "ctags"), []byte("#!/bin/sh\n"+test.script+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			t.Setenv("KL_TEST_SECRET", "must not leak")
			seen := inject(t, "env")
			out := filepath.Join(root, test.name)
			if n, stdout, stderr := kl("read", "--config", cfg, "--out", out); n != exitFindings {
				t.Fatalf("exit=%d %s %s", n, stdout, stderr)
			}
			env := strings.TrimSpace(string(must(t, filepath.Join(seen, "env.txt"))))
			if runtime.GOOS != "windows" && env != "PATH="+bin || strings.Contains(env, "KL_TEST_SECRET") {
				t.Fatal("unexpected code worker environment")
			}
			doc := readJSON[model.Document](t, filepath.Join(out, "read/src/env-example.cpp.json"))
			if doc.Status != "unsupported" || len(doc.Blocks) != 0 || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "document" || doc.Gaps[0].Reason != "unsupported" || !strings.Contains(doc.Gaps[0].Detail, "Ctags") {
				t.Fatal(doc)
			}
			r := readJSON[report](t, filepath.Join(out, "report.json"))
			if len(r.SourceErrors) != 0 || len(r.Documents) != len(files)+1 {
				t.Fatal(r.SourceErrors, statuses(r))
			}
			for _, name := range files {
				p := filepath.Join("read", name+".json")
				if string(must(t, filepath.Join(out, p))) != string(must(t, filepath.Join(baseline, p))) {
					t.Errorf("non-code document changed: %s", name)
				}
			}
			checkGapsMatch(t, out)
		})
	}
}

func TestCodeReadSourceMacros(t *testing.T) {
	root := t.TempDir()
	cfg, out := filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	sources := `  - {name: plain, type: folder, path: plain, format: code}
  - {name: filtered, type: folder, path: filtered, format: code, ignore_macros: [_M2, Q_DECLARE]}
`
	write(t, cfg, []byte(config(sources)))
	for _, name := range []string{"plain", "filtered"} {
		write(t, filepath.Join(root, name, "a.cpp"), []byte("Q_DECLARE(Foo)\nvoid after() {}"))
	}
	// Keep a sample with a constructor in the same worker pipeline.
	const sampleName = "pump_controller.cpp"
	write(t, filepath.Join(root, "filtered", sampleName), sample(t, "src/"+sampleName))
	write(t, filepath.Join(root, "plain", "types.c"), []byte("// file\n\n// REQ-P\ntypedef struct { int x; } Point;"))
	if n, stdout, stderr := kl("read", "--config", cfg, "--out", out); n != exitFindings {
		t.Fatalf("%d %s %s", n, stdout, stderr)
	}
	checkGapsMatch(t, out)
	readDoc := func(name string) model.Document {
		return readJSON[model.Document](t, filepath.Join(out, "read", name+".json"))
	}
	plain := readDoc("plain/a.cpp")
	if plain.Status != "partial" || len(plain.Blocks) != 0 || len(plain.Gaps) != 1 ||
		plain.Gaps[0].Reason != "ambiguous_macro" || plain.Gaps[0].Loc != "L1-L2" {
		t.Fatal(plain)
	}
	filtered := readDoc("filtered/a.cpp")
	if len(filtered.Blocks) != 1 || filtered.Blocks[0].Kind != "code_function" ||
		strings.Join(filtered.Blocks[0].Headings, "/") != "after()" || filtered.Blocks[0].Loc != "L2-L2" ||
		len(filtered.Gaps) != 1 || filtered.Gaps[0].Reason != "macro" || filtered.Gaps[0].Loc != "L1-L1" {
		t.Fatal(filtered)
	}
	types := readDoc("plain/types.c")
	if types.Status != "ok" || len(types.Blocks) != 2 || types.Blocks[0].Kind != "code_comment" ||
		types.Blocks[1].Kind != "code_type" || types.Blocks[1].Loc != "L3-L4" ||
		strings.Join(types.Blocks[1].Headings, "/") != "Point" || !reflect.DeepEqual(types.Ignored, map[string]int{"blank_line": 1}) {
		t.Fatal(types)
	}
	got := readDoc("filtered/" + sampleName)
	want := readJSON[model.Document](t, filepath.Join(samples, "expected/read/code", sampleName+".json"))
	if got.Status != want.Status || !reflect.DeepEqual(got.Blocks, want.Blocks) ||
		!reflect.DeepEqual(got.Ignored, want.Ignored) || !reflect.DeepEqual(got.Gaps, want.Gaps) {
		t.Fatal(got)
	}

	write(t, cfg, []byte(config(strings.Replace(sources, "_M2", "'@file'", 1))))
	if n, _, stderr := kl("read", "--config", cfg, "--out", out); n != exitUsage || !strings.Contains(stderr, "ignore_macros") {
		t.Fatalf("invalid ignore_macros: %d %s", n, stderr)
	}
}

func TestCodeReadDamagedBranchesAndPrototypes(t *testing.T) {
	root := t.TempDir()
	cfg, out := filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	write(t, cfg, []byte(config("  - {name: code, type: folder, path: src, format: code}\n")))
	tests := []struct{ name, src, gaps, reason string }{
		{"b.h", "#ifndef H\n#define H\nclass A {};", "L1-L1", "macro"},
		{"c.cpp", "#if FLAG\nint y;", "L1-L1", "macro"},
		{"d.cpp", "int y;\n#endif\n#else", "L2-L2 L3-L3", "macro"},
		{"e.cpp", "#if X\n#endif BEGIN_BLOCK(x)\nint y;", "L1-L1 L2-L2", "macro"},
		{"k.cpp", "#if\n#ifdef\n#endif", "L1-L1 L2-L2 L3-L3", "macro"},
		{"g.h", "#ifndef H\n#define H\nint f(); BEGIN_PUMP_BLOCK(x)\n#endif", "L3-L3", "unknown_element"},
		{"i.h", "#ifndef H\n#define H\nint f(); @@@ $$$ garbage\n#endif", "L3-L3", "unknown_element"},
		{"m.c", "#ifdef WIDE\nvoid f(long a) {\n#else\nvoid f(int a) {\n#endif\n  g();\n}", "L1-L7", "macro"},
	}
	for _, tc := range tests {
		write(t, filepath.Join(root, "src", tc.name), []byte(tc.src))
	}
	headers := []string{"pump_controller.h", "complex_macros.h"}
	for _, name := range headers {
		write(t, filepath.Join(root, "src", name), sample(t, "src/"+name))
	}
	if n, stdout, stderr := kl("read", "--config", cfg, "--out", out); n != exitFindings {
		t.Fatalf("%d %s %s", n, stdout, stderr)
	}
	checkGapsMatch(t, out)
	for _, tc := range tests {
		doc := readJSON[model.Document](t, filepath.Join(out, "read/code", tc.name+".json"))
		var got []string
		for _, g := range doc.Gaps {
			if g.Reason != tc.reason {
				t.Error(tc.name, g)
			}
			got = append(got, g.Loc)
		}
		if doc.Status != "partial" || strings.Join(got, " ") != tc.gaps {
			t.Error(tc.name, doc)
		}
	}
	for _, name := range headers {
		doc := readJSON[model.Document](t, filepath.Join(out, "read/code", name+".json"))
		want := readJSON[model.Document](t, filepath.Join(samples, "expected/read/code", name+".json"))
		if doc.Status != want.Status || doc.Ref.SHA256 != want.Ref.SHA256 ||
			!reflect.DeepEqual(doc.Blocks, want.Blocks) || !reflect.DeepEqual(doc.Ignored, want.Ignored) ||
			len(doc.Gaps) != len(want.Gaps) {
			t.Fatal(name, doc)
		}
		for i, g := range doc.Gaps {
			if g.Loc != want.Gaps[i].Loc || g.Reason != want.Gaps[i].Reason {
				t.Error(name, g)
			}
		}
	}
}
