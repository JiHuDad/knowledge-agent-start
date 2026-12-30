package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kl/internal/isolation"
	"kl/internal/model"
)

// faultArg로 시작하는 작업자 인자는 시험 바이너리에서만 뜻이 있다. 제품 바이너리에는
// 실패를 주입하는 길이 없다.
const faultArg = "__fault"

// TestMain은 kl read가 시험 바이너리를 작업자로 다시 실행했을 때 그 역할을 한다.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case workerCommand, "task":
			os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
		case faultArg:
			os.Exit(fault(os.Args[2], os.Args[3], os.Args[4], os.Args[5]))
		}
	}
	os.Exit(m.Run())
}

func fault(mode, pidDir, local, request string) int {
	_ = os.WriteFile(filepath.Join(pidDir, filepath.Base(local)+".pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	switch mode {
	case "hang":
		sleepForever()
	case "memory":
		code := run(context.Background(), []string{workerCommand, local, request}, os.Stdout, os.Stderr)
		// 실제 작업자가 적용한 Go 메모리 상한을 변경 없이 조회한다.
		limit := strconv.FormatInt(debug.SetMemoryLimit(-1), 10)
		if err := os.WriteFile(filepath.Join(pidDir, "memory.txt"), []byte(limit), 0o600); err != nil {
			return 3
		}
		return code
	case "kill":
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Kill()
		}
		sleepForever()
	case "panic":
		panic("주입한 패닉")
	case "flood":
		chunk := []byte(strings.Repeat("x", 1<<20))
		for {
			if _, err := os.Stdout.Write(chunk); err != nil {
				return 1
			}
		}
	case "oom":
		if !isolation.Enforced { // 하드 상한이 없는 OS에서는 런타임의 종료 모습만 흉내 낸다.
			fmt.Fprintln(os.Stderr, "fatal error: runtime: out of memory")
			return 2
		}
		if err := isolation.Apply(isolation.Limits{MemoryBytes: 128 << 20}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 3
		}
		var held [][]byte
		for range 64 {
			b := make([]byte, 16<<20)
			for i := 0; i < len(b); i += 4096 {
				b[i] = 1
			}
			held = append(held, b)
		}
		fmt.Fprintln(os.Stdout, len(held))
		return 0
	case "garbage":
		fmt.Fprint(os.Stdout, `{"status":"ok"`)
		return 0
	case "other":
		fmt.Fprint(os.Stdout, `{"ref":{"sha256":"0"},"status":"ok","blocks":[],"gaps":[],"ignored":{}}`)
		return 0
	case "env": // 받은 환경을 결과에 실어 보낸 뒤 실제 작업자처럼 읽는다.
		var b strings.Builder
		for _, e := range os.Environ() {
			fmt.Fprintln(&b, e)
		}
		if err := os.WriteFile(filepath.Join(pidDir, "env.txt"), []byte(b.String()), 0o600); err != nil {
			return 3
		}
		info, err := os.Stat(local)
		if err != nil {
			return 3
		}
		wd, _ := os.Getwd()
		_ = os.WriteFile(filepath.Join(pidDir, "copy.txt"),
			[]byte(fmt.Sprintf("%o\n%s\n%s", info.Mode().Perm(), local, wd)), 0o600)
		return run(context.Background(), []string{workerCommand, local, request}, os.Stdout, os.Stderr)
	}
	return 3
}

func sleepForever() {
	for {
		time.Sleep(time.Hour)
	}
}

// inject는 이름이 "<mode>-"로 시작하는 원본의 작업자에 실패를 넣고, 작업자가 pid를
// 남기는 폴더를 돌려준다.
func inject(t *testing.T, modes ...string) string {
	t.Helper()
	dir, original := t.TempDir(), workerArgv
	workerArgv = func(ref model.SourceRef, local, request string) []string {
		for _, mode := range modes {
			if strings.HasPrefix(filepath.Base(ref.Path), mode+"-") {
				return []string{faultArg, mode, dir, local, request}
			}
		}
		return original(ref, local, request)
	}
	t.Cleanup(func() { workerArgv = original })
	return dir
}

// faultRun은 실패할 문서 first와 뒤이은 정상 .docx를 읽고 결과를 돌려준다.
func faultRun(t *testing.T, limits string, names ...string) (report, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range names {
		write(t, filepath.Join(root, "원본 폴더", name), sample(t, "docs/정비 절차서.docx"))
	}
	write(t, filepath.Join(root, "원본 폴더", "z 정상.docx"), sample(t, "docs/정비 절차서.docx"))
	cfg, out := filepath.Join(root, "kl.yaml"), filepath.Join(root, "out")
	write(t, cfg, []byte(config("  - {name: s, type: folder, path: \"원본 폴더\"}\n")+limits))
	before := snapshot(t, filepath.Join(root, "원본 폴더"))
	code, stdout, stderr := kl("read", "--config", cfg, "--out", out)
	if code != 1 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	if snapshot(t, filepath.Join(root, "원본 폴더")) != before {
		t.Fatal("원본 폴더가 바뀜")
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	if len(r.Documents) != len(names)+1 {
		t.Fatalf("documents=%v", statuses(r))
	}
	if got := statuses(r)["s:z 정상.docx"]; got != "ok" {
		t.Fatalf("뒤이은 정상 문서: %s %v", got, r.Documents)
	}
	checkGapsMatch(t, out)
	return r, out
}

func wantFailed(t *testing.T, r report, path string, reasons ...string) {
	t.Helper()
	for _, d := range r.Documents {
		if d.Ref.Path != path {
			continue
		}
		if d.Status != "failed" || len(d.Gaps) != 1 || d.Gaps[0].Loc != "document" ||
			!slices.Contains(reasons, d.Gaps[0].Reason) || d.Gaps[0].Detail == "" || len(d.Ref.SHA256) != 64 {
			t.Errorf("%s: status=%s gaps=%+v", path, d.Status, d.Gaps)
		}
		return
	}
	t.Errorf("%s가 보고서에 없음", path)
}

// checkGapsMatch는 gaps.md의 누락·원본 오류 표가 report.json과 행 단위로 같은지 본다.
func checkGapsMatch(t *testing.T, out string) {
	t.Helper()
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	md, err := os.ReadFile(filepath.Join(out, "gaps.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := func(title string) []string {
		_, section, _ := strings.Cut(string(md), "\n## "+title+"\n")
		section, _, _ = strings.Cut(section, "\n## ")
		var found []string
		for _, line := range strings.Split(section, "\n") {
			if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| source |") {
				found = append(found, line)
			}
		}
		return found
	}
	row := func(values ...string) string {
		for i, v := range values {
			values[i] = cell(v)
		}
		return "| " + strings.Join(values, " | ") + " |"
	}
	var gaps, sourceErrors []string
	for _, d := range r.Documents {
		for _, g := range d.Gaps {
			gaps = append(gaps, row(d.Ref.Source, d.Ref.Path, g.Loc, g.Reason, g.Detail))
		}
	}
	for _, g := range r.SourceErrors {
		sourceErrors = append(sourceErrors, row(g.Loc, g.Reason, g.Detail))
	}
	if got := rows("누락 목록"); !slices.Equal(got, gaps) {
		t.Errorf("gaps.md 누락\n%q\nreport.json\n%q", got, gaps)
	}
	if got := rows("원본 오류 (SourceErrors)"); !slices.Equal(got, sourceErrors) {
		t.Errorf("gaps.md 원본 오류\n%q\nreport.json\n%q", got, sourceErrors)
	}
}

// T142 예시 2
func TestWorkerTimeout(t *testing.T) {
	inject(t, "hang")
	start := time.Now()
	r, _ := faultRun(t, "limits: {seconds: 3}\n", "hang-1.docx")
	wantFailed(t, r, "hang-1.docx", "timeout")
	if d := time.Since(start); d.Seconds() > 15 {
		t.Errorf("강제 종료가 늦음: %v", d)
	}
}

// T142 예시 3
func TestWorkerCrash(t *testing.T) {
	inject(t, "kill", "panic")
	r, _ := faultRun(t, "", "kill-1.docx", "panic-1.docx")
	wantFailed(t, r, "kill-1.docx", "crash")
	wantFailed(t, r, "panic-1.docx", "crash")
}

// T142 예시 4
func TestWorkerOutputAndMemoryLimits(t *testing.T) {
	inject(t, "flood", "oom", "garbage", "other")
	r, _ := faultRun(t, "limits: {memory_mb: 128}\n", "flood-1.docx", "oom-1.docx", "garbage-1.docx", "other-1.docx")
	wantFailed(t, r, "flood-1.docx", "limit")
	wantFailed(t, r, "oom-1.docx", "limit", "crash")
	wantFailed(t, r, "garbage-1.docx", "corrupt")
	wantFailed(t, r, "other-1.docx", "corrupt")
}

// T142 예시 5
func TestWorkerEnvironmentIsEmpty(t *testing.T) {
	t.Setenv("KL_TEST_SECRET", "topsecret")
	seen := inject(t, "env")
	root := t.TempDir()
	src := filepath.Join(root, "원본 폴더")
	write(t, filepath.Join(src, "env-1.docx"), sample(t, "docs/정비 절차서.docx"))
	before := snapshot(t, src)
	out := filepath.Join(root, "out")
	if code, stdout, stderr := kl("read", "--out", out, src); code != 0 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	env, err := os.ReadFile(filepath.Join(seen, "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows는 Go가 SYSTEMROOT 하나를 반드시 넣는다.
	for _, e := range strings.Fields(string(env)) {
		if !strings.HasPrefix(e, "SYSTEMROOT=") {
			t.Errorf("작업자에 환경 변수가 전달됨: %s", e)
		}
	}
	info := strings.Split(string(must(t, filepath.Join(seen, "copy.txt"))), "\n")
	mode, local, wd := info[0], info[1], info[2]
	if mode != "400" && mode != "444" { // Windows의 읽기 전용은 444로 보인다.
		t.Errorf("사본 권한 %s", mode)
	}
	if strings.HasPrefix(local, src) || strings.HasPrefix(wd, src) {
		t.Errorf("작업자가 원본 폴더를 봄: %s %s", local, wd)
	}
	if _, err := os.Stat(filepath.Dir(local)); !os.IsNotExist(err) {
		t.Errorf("임시 폴더가 남음: %v", err)
	}
	if snapshot(t, src) != before {
		t.Fatal("원본 폴더가 바뀜")
	}
}

// 문서마다 서로 다른 작업자 프로세스에서 읽는다.
func TestOneWorkerPerDocument(t *testing.T) {
	seen := t.TempDir()
	original := workerArgv
	var locals []string
	workerArgv = func(ref model.SourceRef, local, request string) []string {
		locals = append(locals, filepath.Dir(local))
		return []string{faultArg, "env", seen, local, request}
	}
	t.Cleanup(func() { workerArgv = original })
	dir, out := goodFolder(t), t.TempDir()
	if code, _, stderr := kl("read", "--out", out, dir); code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	pids, _ := filepath.Glob(filepath.Join(seen, "*.pid"))
	if len(pids) != 2 || len(locals) != 2 || locals[0] == locals[1] {
		t.Fatalf("pids=%v dirs=%v", pids, locals)
	}
	a, b := string(must(t, pids[0])), string(must(t, pids[1]))
	if a == b || a == strconv.Itoa(os.Getpid()) || b == strconv.Itoa(os.Getpid()) {
		t.Fatalf("pid %s %s", a, b)
	}
}

func must(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 실제 작업자도 상한을 걸지 못하는 인자에는 결과를 내지 않는다.
func TestWorkerRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{{workerCommand}, {workerCommand, "x", "{"}} {
		if code := run(context.Background(), args, io.Discard, io.Discard); code != exitUsage {
			t.Errorf("%q: code=%d", args, code)
		}
	}
}

const unreferencedPage = `<p>배관 확인</p><ac:image><ri:attachment ri:filename="pic.png"/></ac:image>` +
	`<ac:image><ri:attachment ri:filename="other.png"><ri:page ri:content-title="다른 페이지"/></ri:attachment></ac:image>` +
	`<p><ac:link><ri:attachment ri:filename="linked.pdf"/></ac:link></p>`

// T142 예시 6: N-1 회귀
func TestUnreferencedAttachmentIsReported(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "page.xhtml"), []byte(unreferencedPage))
	write(t, filepath.Join(dir, "page.meta.json"), []byte(`{"id":"1","title":"page","version":1}`))
	for _, name := range []string{"pic.png", "other.png", "linked.pdf", "unreferenced.txt", "unreferenced.pdf", "unused.png"} {
		write(t, filepath.Join(dir, "page.attachments", name), []byte("x"))
	}
	if code, stdout, stderr := kl("read", "--out", out, dir); code != 1 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	r := readJSON[report](t, filepath.Join(out, "report.json"))
	want := map[string]string{
		"docs:page.xhtml":                        "partial",
		"docs:page.attachments/unreferenced.txt": "unsupported",
		"docs:page.attachments/unreferenced.pdf": "unsupported",
		"docs:page.attachments/unused.png":       "unsupported",
		// other.png는 본문이 다른 페이지의 것을 가리키므로 이 파일은 참조되지 않는다.
		"docs:page.attachments/other.png": "unsupported",
		// 그림이 아닌 첨부는 본문이 가리켜도 내용을 읽지 못하므로 보고한다.
		"docs:page.attachments/linked.pdf": "unsupported",
	}
	if got := statuses(r); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	md := string(must(t, filepath.Join(out, "gaps.md")))
	if !strings.Contains(md, "| docs | page.attachments/unreferenced.txt | document | unsupported |") {
		t.Errorf("gaps.md:\n%s", md)
	}
	if strings.Contains(md, "page.meta.json") {
		t.Errorf("짝 파일이 gaps.md에만 있음:\n%s", md)
	}
	checkGapsMatch(t, out)
}
