package main

import (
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

// TestSampleAEndToEnd의 공통 비교와 원본 변경 검사에 더해 PPT의 숨김, 제목,
// 원문 공백, 누락 상세, 저장한 문서와 보고서의 일치 여부를 확인한다.
func checkPPTXSample(t *testing.T, rel string, got, want model.Document, r report) {
	t.Helper()
	src := filepath.Join(samples, strings.TrimSuffix(rel, ".json"))
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	want.Ref.Revision = info.ModTime().UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256(must(t, src))
	if got.Ref != want.Ref || got.Ref.SHA256 != fmt.Sprintf("%x", sum) {
		t.Errorf("%s: ref=%+v want=%+v sha256=%x", rel, got.Ref, want.Ref, sum)
	}
	if !reflect.DeepEqual(got.Blocks, want.Blocks) || !maps.Equal(got.Ignored, want.Ignored) ||
		!slices.Equal(got.SourceValues, want.SourceValues) {
		t.Errorf("%s: blocks=%+v ignored=%v source_values=%+v", rel, got.Blocks, got.Ignored, got.SourceValues)
	}
	for _, w := range want.Gaps {
		if !slices.ContainsFunc(got.Gaps, func(g model.Gap) bool {
			// 손상 XML의 파서 오류 문구는 Go 버전에 따라 달라질 수 있다.
			return g.Loc == w.Loc && g.Reason == w.Reason &&
				(g.Detail == w.Detail || w.Reason == "corrupt" && strings.HasPrefix(g.Detail, w.Detail))
		}) {
			t.Errorf("%s: 누락 상세 불일치 want=%+v got=%+v", rel, w, got.Gaps)
		}
	}
	if !slices.ContainsFunc(r.Documents, func(d model.Document) bool { return reflect.DeepEqual(d, got) }) {
		t.Errorf("%s: 저장한 문서가 report.json과 다름", rel)
	}
}

func TestReadPPTXWorkerLimits(t *testing.T) {
	seen := inject(t, "hang", "memory")
	root := t.TempDir()
	src, cfg, out := filepath.Join(root, "원본 폴더"), filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	normal := sample(t, "docs/정상 발표.pptx")
	write(t, filepath.Join(src, "big.pptx"), make([]byte, (1<<20)+1))
	// 정상 발표는 ZIP 항목 6개, 복합 발표는 6개 초과다.
	write(t, filepath.Join(src, "entries.pptx"), sample(t, "docs/복합 발표.pptx"))
	write(t, filepath.Join(src, "hang-발표.pptx"), normal)
	write(t, filepath.Join(src, "memory-정상 발표.PPTX"), normal)
	write(t, cfg, []byte(config("  - {name: docs, type: folder, path: 원본 폴더, format: pptx}\n")+
		"limits: {file_mb: 1, zip_entries: 6, seconds: 2, memory_mb: 128}\n"))
	before := snapshot(t, src)
	if code, stdout, stderr := kl("read", "--config", cfg, "--out", out); code != exitFindings {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	if snapshot(t, src) != before {
		t.Fatal("원본 폴더가 바뀜")
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	wantFailed(t, r, "hang-발표.pptx", "timeout")
	want := map[string]string{
		"docs:big.pptx": "rejected", "docs:entries.pptx": "rejected",
		"docs:hang-발표.pptx": "failed", "docs:memory-정상 발표.PPTX": "ok",
	}
	if len(r.SourceErrors) != 0 || len(r.Documents) != len(want) || !maps.Equal(statuses(r), want) {
		t.Fatalf("documents=%+v", r.Documents)
	}
	for _, d := range r.Documents {
		if d.Status == "rejected" && (len(d.Blocks) != 0 || len(d.Gaps) != 1 || d.Gaps[0].Reason != "limit") {
			t.Errorf("%s: %+v", d.Ref.Path, d)
		}
	}
	hangPID := string(must(t, filepath.Join(seen, "hang-발표.pptx.pid")))
	normalPID := string(must(t, filepath.Join(seen, "memory-정상 발표.PPTX.pid")))
	if hangPID == normalPID || normalPID == strconv.Itoa(os.Getpid()) {
		t.Errorf("작업자 PID: %s, %s", hangPID, normalPID)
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

func TestReadPPTXRelatedExtensions(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	exts := []string{".ppt", ".pptm", ".pps", ".ppsx", ".PPSM", ".pot", ".potx", ".potm"}
	normal := sample(t, "docs/정상 발표.pptx")
	for _, ext := range exts {
		write(t, filepath.Join(src, "발표 자료"+ext), normal)
	}
	if code, stdout, stderr := kl("read", "--out", out, src); code != exitFindings {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.SourceErrors) != 0 || len(r.Documents) != len(exts) {
		t.Fatalf("documents=%v", statuses(r))
	}
	got := statuses(r)
	for _, ext := range exts {
		name := "발표 자료" + ext
		d := readJSON[model.Document](t, filepath.Join(out, "read", "docs", name+".json"))
		if d.Ref.Path != name || got["docs:"+name] != "unsupported" || d.Status != "unsupported" || len(d.Gaps) != 1 ||
			d.Gaps[0].Loc != "document" || d.Gaps[0].Reason != "unsupported" ||
			!strings.Contains(d.Gaps[0].Detail, strings.ToLower(ext)) {
			t.Errorf("%s: %+v", name, d)
		}
	}
	checkGapsMatch(t, out)
}
