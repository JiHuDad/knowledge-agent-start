package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kl/internal/isolation"
	"kl/internal/model"
)

// TestSampleAEndToEnd의 공통 비교에 더해 원문 공백과 누락 상세까지 대조한다.
func checkMarkdownSample(t *testing.T, rel string, got, want model.Document, r report) {
	t.Helper()
	src := filepath.Join(samples, strings.TrimSuffix(rel, ".json"))
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	// 정답의 빈 출처 필드는 원본에서 독립적으로 계산해 검증한다.
	revision := info.ModTime().UTC().Format(time.RFC3339Nano)
	digest := fmt.Sprintf("%x", sha256.Sum256(must(t, src)))
	if got.Ref.Revision != revision || got.Ref.SHA256 != digest {
		t.Errorf("%s: ref=%+v want revision=%s sha256=%s", rel, got.Ref, revision, digest)
	}
	if want.Ref.Revision == "" {
		want.Ref.Revision = revision
	}
	if want.Ref.SHA256 == "" {
		want.Ref.SHA256 = digest
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got=%+v\nwant=%+v", rel, got, want)
	}
	if !slices.ContainsFunc(r.Documents, func(d model.Document) bool { return reflect.DeepEqual(d, got) }) {
		t.Errorf("%s: 저장한 문서가 report.json과 다름", rel)
	}
}

func TestReadMarkdownWorkerLimits(t *testing.T) {
	seen := inject(t, "hang", "memory")
	root := t.TempDir()
	src, cfg, out := filepath.Join(root, "원본 폴더"), filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	const (
		hang = "hang-대기.md"
		ok   = "하위 폴더/memory-점검 안내서.MD"
	)
	normal := sample(t, "docs/점검 안내서.md")
	write(t, filepath.Join(src, "big.md"), bytes.Repeat([]byte("a"), (1<<20)+1))
	write(t, filepath.Join(src, hang), normal)
	write(t, filepath.Join(src, filepath.FromSlash(ok)), normal)
	write(t, cfg, []byte(config("  - {name: docs, type: folder, path: 원본 폴더, format: markdown}\n")+
		"limits: {file_mb: 1, seconds: 2, memory_mb: 128}\n"))
	before := snapshot(t, src)
	if code, stdout, stderr := kl("read", "--config", cfg, "--out", out); code != exitFindings {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	if snapshot(t, src) != before {
		t.Fatal("원본 폴더가 바뀜")
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	want := map[string]string{"docs:big.md": "rejected", "docs:" + hang: "failed", "docs:" + ok: "ok"}
	if len(r.SourceErrors) != 0 || len(r.Documents) != len(want) || !maps.Equal(statuses(r), want) {
		t.Fatalf("documents=%v source_errors=%v", statuses(r), r.SourceErrors)
	}
	wantFailed(t, r, hang, "timeout")
	big := readJSON[model.Document](t, filepath.Join(out, "read", "docs", "big.md.json"))
	if big.Status != "rejected" || len(big.Blocks) != 0 || len(big.Gaps) != 1 || big.Gaps[0].Reason != "limit" {
		t.Errorf("크기 상한 초과: %+v", big)
	}
	hangPID := string(must(t, filepath.Join(seen, hang+".pid")))
	okPID := string(must(t, filepath.Join(seen, filepath.Base(ok)+".pid")))
	parent := strconv.Itoa(os.Getpid())
	if hangPID == okPID || hangPID == parent || okPID == parent {
		t.Errorf("작업자 PID: %s, %s (부모 %s)", hangPID, okPID, parent)
	}
	soft := int64(128 << 20)
	if isolation.Enforced {
		soft -= soft / 10
	}
	if got := string(must(t, filepath.Join(seen, "memory.txt"))); got != strconv.FormatInt(soft, 10) {
		t.Errorf("메모리 상한=%s want=%d", got, soft)
	}
	checkGapsMatch(t, out)
}

// readOne은 사본을 만들 때 큰 파일을 거부하므로 리더에 전달되는 상한도 따로 확인한다.
func TestMarkdownWorkerFileBytes(t *testing.T) {
	data := []byte("# 점검\n")
	local := filepath.Join(t.TempDir(), "점검 안내서.MD")
	write(t, local, data)
	req := workerRequest{
		Ref:       model.SourceRef{Source: "docs", Path: `하위 폴더\점검 안내서.MD`, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))},
		FileBytes: int64(len(data)),
	}
	if doc := readCopy(t.Context(), req, local); doc.Status != "ok" || len(doc.Blocks) != 1 || doc.Blocks[0].Text != "점검" {
		t.Fatalf("상한과 같은 크기: %+v", doc)
	}
	req.FileBytes--
	if doc := readCopy(t.Context(), req, local); doc.Status != "rejected" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "limit" {
		t.Errorf("상한보다 1바이트 큼: %+v", doc)
	}
}

func TestReadMarkdownEmptyAndRelatedExtensions(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	write(t, filepath.Join(src, "empty.md"), nil)
	exts := []string{".markdown", ".MKD", ".mkdn", ".mdown", ".mdx"}
	for _, ext := range exts {
		write(t, filepath.Join(src, "점검 문서"+ext), []byte("# 점검\n"))
	}
	if code, stdout, stderr := kl("read", "--out", out, src); code != exitFindings {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.SourceErrors) != 0 || len(r.Documents) != len(exts)+1 {
		t.Fatalf("documents=%v source_errors=%v", statuses(r), r.SourceErrors)
	}
	got := statuses(r)
	empty := readJSON[model.Document](t, filepath.Join(out, "read", "docs", "empty.md.json"))
	if got["docs:empty.md"] != "partial" || empty.Status != "partial" || len(empty.Blocks) != 0 ||
		len(empty.Gaps) != 1 || empty.Gaps[0].Loc != "document" || empty.Gaps[0].Reason != "empty" {
		t.Errorf("빈 문서: %+v", empty)
	}
	for _, ext := range exts {
		name := "점검 문서" + ext
		d := readJSON[model.Document](t, filepath.Join(out, "read", "docs", name+".json"))
		if d.Ref.Path != name || got["docs:"+name] != "unsupported" || d.Status != "unsupported" || len(d.Gaps) != 1 ||
			d.Gaps[0].Loc != "document" || d.Gaps[0].Reason != "unsupported" ||
			!strings.Contains(d.Gaps[0].Detail, strings.ToLower(ext)) {
			t.Errorf("%s: %+v", name, d)
		}
	}
	checkGapsMatch(t, out)
}
