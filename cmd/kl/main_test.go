package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/isolation"
	"kl/internal/model"
)

const samples = "../../samples/a"

func kl(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func write(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sample(t *testing.T, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(samples, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readJSON[T any](t *testing.T, name string) T {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func statuses(r report) map[string]string {
	m := map[string]string{}
	for _, d := range r.Documents {
		m[d.Ref.Source+":"+d.Ref.Path] = d.Status
	}
	return m
}

// snapshot은 폴더 안 모든 파일의 경로와 SHA-256이다.
func snapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "%s %x\n", p, sha256.Sum256(data))
		} else {
			fmt.Fprintln(&b, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// 예시 1
func TestVersion(t *testing.T) {
	code, out, _ := kl("version")
	if code != 0 || out != "kl "+version+"\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func goodFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "원본 폴더")
	write(t, filepath.Join(dir, "점검표.xlsx"), sample(t, "docs/설비 점검표.xlsx"))
	write(t, filepath.Join(dir, "하위 폴더", "절차서.docx"), sample(t, "docs/정비 절차서.docx"))
	return dir
}

// 예시 2
func TestReadGoodFolder(t *testing.T) {
	dir, out := goodFolder(t), filepath.Join(t.TempDir(), "out")
	code, stdout, stderr := kl("read", "--out", out, dir)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	for _, rel := range []string{"점검표.xlsx", "하위 폴더/절차서.docx"} {
		doc := readJSON[model.Document](t, filepath.Join(out, "read", "docs", filepath.FromSlash(rel)+".json"))
		if doc.Status != "ok" || doc.Ref.Path != rel || len(doc.Ref.SHA256) != 64 {
			t.Errorf("%s: %+v status=%s", rel, doc.Ref, doc.Status)
		}
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.Documents) != 2 || len(r.SourceErrors) != 0 {
		t.Fatalf("report: %d docs, %v", len(r.Documents), r.SourceErrors)
	}
	raw, _ := os.ReadFile(filepath.Join(out, "report.json"))
	if !strings.Contains(string(raw), `"source_errors": []`) {
		t.Error("source_errors는 빈 배열이어야 함")
	}
	if md, err := os.ReadFile(filepath.Join(out, "gaps.md")); err != nil || !strings.Contains(string(md), "점검표.xlsx") {
		t.Errorf("gaps.md: %v", err)
	}
}

// 예시 3
func TestReadIsolatesFailures(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "a.xlsx"), sample(t, "docs/손상 문서.xlsx"))
	write(t, filepath.Join(dir, "b.txt"), []byte("memo"))
	write(t, filepath.Join(dir, "c.docx"), sample(t, "docs/정비 절차서.docx"))
	code, stdout, stderr := kl("read", "--out", out, dir)
	if code != 1 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	got := statuses(r)
	want := map[string]string{"docs:a.xlsx": "failed", "docs:b.txt": "unsupported", "docs:c.docx": "ok"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	txt := readJSON[model.Document](t, filepath.Join(out, "read", "docs", "b.txt.json"))
	if len(txt.Gaps) != 1 || txt.Gaps[0].Loc != "document" || txt.Gaps[0].Reason != "unsupported" {
		t.Errorf("gaps=%+v", txt.Gaps)
	}
}

// 예시 4
func TestReadRejectsOutputInsideSource(t *testing.T) {
	dir := goodFolder(t)
	link := filepath.Join(t.TempDir(), "link")
	hasLink := os.Symlink(dir, link) == nil
	before := snapshot(t, dir)
	outs := []string{filepath.Join(dir, "sub"), dir, filepath.Join(dir, "a", "..", "b")}
	if hasLink {
		outs = append(outs, filepath.Join(link, "sub"))
	}
	for _, out := range outs {
		code, _, stderr := kl("read", "--out", out, dir)
		if code != 2 || stderr == "" {
			t.Errorf("--out %s: code=%d stderr=%q", out, code, stderr)
		}
	}
	// 출력 폴더의 read/가 원본을 가리키는 링크여도 거부한다.
	out := t.TempDir()
	if hasLink && os.Symlink(dir, filepath.Join(out, "read")) == nil {
		if code, _, _ := kl("read", "--out", out, dir); code != 2 {
			t.Errorf("read 링크: code=%d", code)
		}
	}
	if after := snapshot(t, dir); after != before {
		t.Fatalf("원본 폴더가 바뀜\n%s\n%s", before, after)
	}
}

// 원본이 <out>/read 아래에 있어도 원본 안에는 쓰지 않는다.
func TestReadRejectsSourceUnderOutput(t *testing.T) {
	out := t.TempDir()
	dir := filepath.Join(out, "read", "docs")
	write(t, filepath.Join(dir, "a.txt"), []byte("x"))
	before := snapshot(t, dir)
	if code, _, _ := kl("read", "--out", out, dir); code != 2 {
		t.Fatalf("code=%d", code)
	}
	if snapshot(t, dir) != before {
		t.Fatal("원본이 바뀜")
	}
}

// 예시 5
func TestReadGitReportsSymlink(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	root := t.TempDir()
	repo, out := filepath.Join(root, "repo"), filepath.Join(root, "out")
	write(t, filepath.Join(repo, "점검 표.xlsx"), sample(t, "docs/설비 점검표.xlsx"))
	if err := os.Symlink("점검 표.xlsx", filepath.Join(repo, "link.xlsx")); err != nil {
		t.Skipf("symlink 불가: %v", err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false",
			"commit", "-q", "-m", "synthetic"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, msg)
		}
	}
	cfg := filepath.Join(root, "kl.yaml")
	write(t, cfg, []byte(config("  - {name: code, type: git, path: repo}\n")))
	code, stdout, stderr := kl("read", "--config", cfg, "--out", out)
	if code != 1 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if got := statuses(r); len(got) != 1 || got["code:점검 표.xlsx"] != "ok" {
		t.Fatalf("documents=%v", got)
	}
	if len(r.SourceErrors) != 1 || r.SourceErrors[0].Loc != "code" ||
		!strings.Contains(r.SourceErrors[0].Detail, "link.xlsx") || len(r.ConfigSHA256) != 64 {
		t.Fatalf("source_errors=%+v sha=%q", r.SourceErrors, r.ConfigSHA256)
	}
}

func config(sources string) string {
	return "version: 1\nproject: sample\nsources:\n" + sources +
		"kinds: {requirement: REQ, design: DES, test: TST}\n" +
		"ids: \"{kind}-{feature}-{num:03}\"\n" +
		"links: {satisfies: {from: [design], to: [requirement]}, verifies: {from: [test], to: [requirement]}}\n" +
		"templates: templates/default\noutput: knowledge/\n"
}

// normalize는 설계 5절 2항의 비교 규칙이다.
func normalize(s string) string {
	s = strings.ReplaceAll(norm.NFC.String(s), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		for strings.Contains(l, "  ") {
			l = strings.ReplaceAll(l, "  ", " ")
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

func item(id, kind, sha, quote, links string) []byte {
	return []byte(fmt.Sprintf(`---
id: %s
kind: %s
title: 합성 항목
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: docs, path: 설비 점검표.xlsx, sha256: %s, loc: "sheet[점검]/A2", quote: %q}
links: %s
---
합성 본문
`, id, kind, sha, quote, links))
}

// 예시 6: 견본 A 종단 시험
func TestSampleAEndToEnd(t *testing.T) {
	abs, err := filepath.Abs(samples)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, abs)
	tmp := t.TempDir()
	cfg, out := filepath.Join(tmp, "kl.yaml"), filepath.Join(tmp, "out")
	write(t, cfg, []byte(config(fmt.Sprintf(
		"  - {name: docs, type: folder, path: %q}\n  - {name: wiki, type: folder, path: %q, format: confluence}\n  - {name: code, type: folder, path: %q, format: code}\n",
		filepath.ToSlash(filepath.Join(abs, "docs")), filepath.ToSlash(filepath.Join(abs, "wiki")),
		filepath.ToSlash(filepath.Join(abs, "src"))))))

	code, stdout, stderr := kl("read", "--config", cfg, "--out", out)
	if code != 1 { // 견본에는 손상·부분 문서가 있다.
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.SourceErrors) != 0 {
		t.Fatalf("source_errors=%+v", r.SourceErrors)
	}
	if md, err := os.ReadFile(filepath.Join(out, "gaps.md")); err != nil || !strings.Contains(string(md), isolation.Notice()) ||
		runtime.GOOS == "darwin" && !strings.Contains(string(md), "macOS에서는 OS 수준의 하드 메모리·CPU 상한을 보장하지 않는다") {
		t.Fatalf("OS 제한 안내 없음: %v", err)
	}
	checkGapsMatch(t, out)

	// 견본 정답과 status·블록·누락을 비교한다. 정답 수와 문서 수도 같아야 한다.
	expectedRoot := filepath.Join(abs, "expected", "read")
	expected := 0
	err = filepath.WalkDir(expectedRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		expected++
		rel, err := filepath.Rel(expectedRoot, p)
		if err != nil {
			return err
		}
		want := readJSON[model.Document](t, p)
		got := readJSON[model.Document](t, filepath.Join(out, "read", rel))
		if strings.HasSuffix(rel, ".pptx.json") {
			checkPPTXSample(t, rel, got, want, r)
		}
		if strings.HasSuffix(rel, ".md.json") {
			checkMarkdownSample(t, rel, got, want, r)
		}
		isCode := strings.HasPrefix(filepath.ToSlash(rel), "code/")
		key := func(doc model.Document) string {
			var b strings.Builder
			fmt.Fprintln(&b, doc.Status)
			if isCode {
				fmt.Fprintf(&b, "ignored %v\n", doc.Ignored)
			}
			for _, bl := range doc.Blocks {
				if isCode {
					fmt.Fprintf(&b, "headings %q ", bl.Headings)
				}
				fmt.Fprintf(&b, "%s %s %q %d %d\n", bl.Loc, bl.Kind, normalize(bl.Text), bl.RowSpan, bl.ColSpan)
			}
			// 누락은 순서가 아니라 (loc, reason)으로 짝짓는다(설계 5절 3항).
			var gaps []string
			for _, g := range doc.Gaps {
				gaps = append(gaps, "gap "+g.Loc+" "+g.Reason)
			}
			slices.Sort(gaps)
			return b.String() + strings.Join(gaps, "\n")
		}
		if key(got) != key(want) {
			t.Errorf("%s\n--- got\n%s--- want\n%s", rel, key(got), key(want))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if expected != len(r.Documents) {
		t.Errorf("정답 %d개, 문서 %d개", expected, len(r.Documents))
	}

	doc := readJSON[model.Document](t, filepath.Join(out, "read", "docs", "설비 점검표.xlsx.json"))
	items := filepath.Join(tmp, "knowledge")
	write(t, filepath.Join(items, "REQ-PUMP-001.md"), item("REQ-PUMP-001", "requirement", doc.Ref.SHA256, "펌프 압력", "[]"))
	docs := filepath.Join(out, "read")
	check := func(wantCode int, wantIssue string, args ...string) {
		t.Helper()
		code, stdout, stderr := kl(append([]string{"validate", "--config", cfg, "--docs", docs}, args...)...)
		if code != wantCode || !strings.Contains(stdout, wantIssue) {
			t.Fatalf("code=%d want %d/%s\n%s%s", code, wantCode, wantIssue, stdout, stderr)
		}
	}
	check(0, "위반 0건")
	check(0, "위반 0건", "--items", items)

	bad := filepath.Join(items, "DES-PUMP-001.md")
	write(t, bad, item("DES-PUMP-001", "design", doc.Ref.SHA256, "없는 문장", "[]"))
	check(1, "DES-PUMP-001.md:8: [source.quote_not_found]")
	write(t, bad, item("DES-PUMP-001", "design", doc.Ref.SHA256, "펌프 압력", "[{type: satisfies, to: REQ-PUMP-999}]"))
	check(1, "REQ-PUMP-999")

	if after := snapshot(t, abs); after != before {
		t.Fatal("samples/a가 바뀜")
	}
}

func TestReadCompanionsAttachmentsAndCSV(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for _, ext := range []string{".xhtml", ".meta.json"} {
		write(t, filepath.Join(dir, "펌프 운전 절차"+ext), sample(t, "wiki/펌프 운전 절차"+ext))
	}
	att := filepath.Join(dir, "펌프 운전 절차.attachments")
	write(t, filepath.Join(att, "배관 도면.png"), sample(t, "wiki/펌프 운전 절차.attachments/배관 도면.png"))
	write(t, filepath.Join(att, "첨부.docx"), sample(t, "docs/정비 절차서.docx"))
	write(t, filepath.Join(dir, "issues.csv"), []byte("id,title\n1,펌프\n"))
	write(t, filepath.Join(dir, "orphan.meta.json"), []byte("{}"))
	write(t, filepath.Join(dir, "empty.csv"), nil)
	kl("read", "--out", out, dir)
	got := statuses(readJSON[report](t, filepath.Join(out, "report.json")))
	want := map[string]string{
		"docs:issues.csv": "ok", "docs:empty.csv": "partial", "docs:orphan.meta.json": "unsupported",
		"docs:펌프 운전 절차.xhtml": "partial", "docs:펌프 운전 절차.attachments/첨부.docx": "ok",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// 큰 파일 하나는 그 문서만 rejected이고 나머지는 읽는다.
func TestReadLimitIsPerDocument(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "src", "big.csv"), bytes.Repeat([]byte("a\n"), 1<<20))
	write(t, filepath.Join(root, "src", "small.csv"), []byte("a\n"))
	cfg := filepath.Join(root, "kl.yaml")
	write(t, cfg, []byte(config("  - {name: s, type: folder, path: src}\n")+"limits: {file_mb: 1}\n"))
	out := filepath.Join(root, "out")
	if code, _, stderr := kl("read", "--config", cfg, "--out", out); code != 1 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	got := statuses(readJSON[report](t, filepath.Join(out, "report.json")))
	if got["s:big.csv"] != "rejected" || got["s:small.csv"] != "ok" {
		t.Fatalf("got %v", got)
	}
}

func TestRereadRemovesStaleResults(t *testing.T) {
	dir, out := goodFolder(t), t.TempDir()
	kl("read", "--out", out, dir)
	stale := filepath.Join(out, "read", "docs", "점검표.xlsx.json")
	mine := filepath.Join(out, "read", "mine.json")
	write(t, mine, []byte("{}"))
	if err := os.Remove(filepath.Join(dir, "점검표.xlsx")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := kl("read", "--out", out, dir); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("옛 결과가 남음")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("kl이 만들지 않은 파일을 지움")
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "kl.yaml")
	write(t, cfg, []byte(config("  - {name: s, type: p4, path: .}\n")))
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{}, {"nope"}, {"version", "x"}, {"read"}, {"read", "--bad", dir},
		{"read", filepath.Join(dir, "missing")}, {"read", "--config", cfg, dir},
		{"read", "--config", cfg}, {"read", "--out", "", dir},
		{"validate"}, {"validate", "--config", filepath.Join(dir, "missing.yaml")},
		{"validate", "--config", cfg, "--docs", filepath.Join(dir, "missing")},
		{"validate", "--config", cfg, "extra"},
	} {
		if code, _, _ := kl(args...); code != 2 {
			t.Errorf("%q: code=%d", args, code)
		}
	}
}

func TestDefaultOutput(t *testing.T) {
	dir := goodFolder(t)
	t.Chdir(t.TempDir())
	if code, _, stderr := kl("read", dir); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join("read-out", "report.json")); err != nil {
		t.Fatal(err)
	}
}
