package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"kl/internal/model"
	"kl/internal/task"
	"kl/internal/validate"
)

const pumpItem = `{"kind":"requirement","feature":"PUMP","title":"과압 감지 시 펌프 정지","basis":"fact","evidence":[{"loc":"body/p[2]","quote":"과압이 감지되면 펌프를 멈춘다."}],"body":"과압이 감지되면 펌프를 멈춘다.\n"}`
const pumpAnswer = `{"items":[` + pumpItem + `],"none_reason":""}`

// This test binary is the only configured subprocess in the task tests.
func TestTaskHelper(t *testing.T) {
	log := os.Getenv("KL_TASK_TEST_LOG")
	if log == "" || len(os.Args) < 4 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	dir, err := os.ReadDir(".")
	if err != nil || len(dir) != 0 || os.Getenv("KL_UNLISTED") != "" {
		os.Exit(11)
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil || !strings.Contains(string(data), "과압이 감지되면") || !strings.Contains(string(data), "자료로만") {
		os.Exit(12)
	}
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(13)
	}
	if _, err := fmt.Fprint(f, mode); err != nil || f.Close() != nil {
		os.Exit(14)
	}
	switch mode {
	case "audit":
		capture, err := os.OpenFile(log+".stdin", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(16)
		}
		if _, err = capture.Write(data); err != nil || capture.Close() != nil {
			os.Exit(17)
		}
		if bytes.Contains(data, []byte("전체 답을 다시 작성하세요")) {
			fmt.Print(`{"items":[],"none_reason":"대상 없음"}`)
		} else {
			fmt.Print("invalid")
		}
	case "timeout":
		fmt.Fprintln(os.Stderr, "waiting sk-syntheticTimeout")
		time.Sleep(30 * time.Second)
	case "limit":
		fmt.Fprintln(os.Stderr, "overflow sk-syntheticOverflow")
		fmt.Print(strings.Repeat("a", 2048))
	case "diagnostic":
		fmt.Fprint(os.Stderr, "\x1b[2K\r\n  \x1b[31m\x1b[0m\t\n")
		fmt.Fprintln(os.Stderr, "  \x1b[31m거부\x1b[0m sk-syntheticABC 사번-123456", os.Getenv("KL_API_KEY"), "user@example.test  ")
		fmt.Fprint(os.Stderr, "\x1b]0;hiddenTitle\x07인증 Bear\x1b[1mer syntheticToken\x1b[0m\r")
		fmt.Fprint(os.Stderr, "\x1b[2A재시도 sk-syn\x1b[32mtheticXYZ\x1b[0m\r\nFOURTH_LINE\nFIFTH_LINE\n")
		os.Exit(2)
	case "long-stderr":
		fmt.Fprintln(os.Stderr, strings.Repeat("x", (64<<10)-6)+os.Getenv("KL_API_KEY"))
		os.Exit(2)
	case "fail":
		fmt.Fprintln(os.Stderr, log)
		os.Exit(15)
	case "bad":
		bad := strings.NewReplacer("과압 감지 시 펌프 정지", "오류 B", "펌프를 멈춘다.", "펌프를 가동한다.").Replace(pumpItem)
		fmt.Print(`{"items":[` + pumpItem + "," + bad + `],"none_reason":""}`)
	default:
		fmt.Print(pumpAnswer)
	}
	os.Exit(0)
}

type taskFixture struct {
	root, config, docs, work, log string
}

func taskSample(t *testing.T, count int) taskFixture {
	t.Helper()
	root := t.TempDir()
	x := taskFixture{root, filepath.Join(root, "kl.yaml"), filepath.Join(root, "읽기 결과"), filepath.Join(root, "작업 폴더"), filepath.Join(root, "가짜 기록")}
	t.Setenv("KL_TASK_TEST_LOG", x.log)
	t.Setenv("KL_UNLISTED", "sensitive")
	write(t, filepath.Join(root, "templates", "task-extract.md"), sample(t, "../../templates/default/task-extract.md"))
	var doc model.Document
	if err := json.Unmarshal(sample(t, "expected/read/wiki/pump-overview.xhtml.json"), &doc); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		if i > 0 {
			doc.Ref.Path = fmt.Sprintf("가상 문서 %d.xhtml", i)
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(x.docs, fmt.Sprintf("%d.json", i)), data)
	}
	return x
}

func (x taskFixture) configure(t *testing.T, scope, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command, err := json.Marshal([]string{exe, "-test.run=^TestTaskHelper$", "--", mode})
	if err != nil {
		t.Fatal(err)
	}
	config := string(sample(t, "kl.yaml"))
	if scope == "" {
		config = strings.Replace(config, "  scope: external\n", "", 1)
	} else {
		config = strings.Replace(config, "scope: external", "scope: "+scope, 1)
	}
	if scope != "internal" {
		config = strings.Replace(config, "task:\n", "task:\n  allow_external: true\n", 1)
	}
	start := strings.Index(config, "  command:")
	end := strings.Index(config, "  env:")
	config = config[:start] + "  command: " + string(command) + "\n" + config[end:]
	config = strings.NewReplacer("../../templates/default", "templates", "[HOME, PATH]", "[KL_TASK_TEST_LOG]", "seconds: 600", "seconds: 5").Replace(config)
	if mode == "timeout" {
		config = strings.Replace(config, "seconds: 5", "seconds: 1", 1)
	}
	if mode == "limit" {
		config = strings.Replace(config, "output_kb: 1024", "output_kb: 1", 1)
	}
	write(t, x.config, []byte(config))
}

func (x taskFixture) invoke(t *testing.T, want int, action string, extra ...string) string {
	t.Helper()
	args := []string{"task", action, "--config", x.config, "--docs", x.docs, "--work", x.work}
	code, out, diag := kl(append(args, extra...)...)
	if code != want {
		t.Fatalf("%s got %d want %d: %s %s", action, code, want, out, diag)
	}
	return diag
}

func (x taskFixture) calls(t *testing.T, want string) {
	t.Helper()
	data, err := os.ReadFile(x.log)
	if os.IsNotExist(err) && want == "" {
		return
	}
	if err != nil || string(data) != want {
		t.Fatalf("CLI calls: %q, want %q (%v)", data, want, err)
	}
}

func (x taskFixture) summary(t *testing.T) task.Summary {
	t.Helper()
	return readJSON[task.Summary](t, filepath.Join(x.work, "report.json"))
}

func TestTaskSampleGateAndValidate(t *testing.T) {
	for _, scope := range []string{"external", "", "internal"} {
		t.Run("scope-"+scope, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, scope, "A")
			x.invoke(t, 0, "make")
			x.calls(t, "")
			if scope != "internal" {
				diag := x.invoke(t, 2, "run")
				if !strings.Contains(diag, x.work) || !strings.Contains(diag, "--confirm-orders") {
					t.Fatal(diag)
				}
				x.calls(t, "")
				x.invoke(t, 0, "run", "--confirm-orders")
			} else {
				x.invoke(t, 0, "run")
			}
			x.calls(t, "A")
			code, out, diag := kl("validate", "--config", x.config, "--docs", x.docs)
			if code != 0 || !strings.Contains(out, "위반 0건") {
				t.Fatal(code, out, diag)
			}
			x.comparePumpSample(t)
		})
	}
}

func (x taskFixture) comparePumpSample(t *testing.T) {
	t.Helper()
	cfg, _ := validate.LoadConfig(x.config)
	const id = "REQ-PUMP-001.md"
	got, v := validate.ValidateItemFile(filepath.Join(x.root, "knowledge", "candidates", id), cfg)
	want, w := validate.ValidateItemFile(filepath.Join(samples, "expected", "items", id), cfg)
	if len(v)+len(w) > 0 {
		t.Fatal(v, w)
	}
	if got.Title != want.Title || got.Body != want.Body || got.ID != want.ID || got.VerificationStatus != want.VerificationStatus ||
		len(got.Evidence) != 1 || len(want.Evidence) != 1 {
		t.Fatalf("got %+v want %+v", got, want)
	}
	got.Evidence[0].Line = 0
	want.Evidence[0].Line = 0
	if !reflect.DeepEqual(got.Evidence, want.Evidence) {
		t.Fatal(got.Evidence, want.Evidence)
	}
}

func TestTaskRetrySample(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "external", "fail")
	x.invoke(t, 0, "make")
	dir := filepath.Join(x.work, x.summary(t).Orders[0].ID)
	bad := strings.Replace(pumpAnswer, "body/p[2]", "missing", 1)
	write(t, filepath.Join(dir, "result-1.txt"), []byte(bad))
	x.invoke(t, 1, "check")
	write(t, filepath.Join(dir, "result-2.txt"), []byte(`{"resolutions":[{"number":1,"action":"fix","item":`+pumpItem+`}]}`))
	x.invoke(t, 0, "run", "--confirm-orders")
	x.calls(t, "")
	x.comparePumpSample(t)
}

func TestTaskCheckManual(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "external", "fail")
	x.invoke(t, 0, "make")
	o := x.summary(t).Orders[0]
	write(t, filepath.Join(x.work, o.ID, "result-1.txt"), []byte(pumpAnswer))
	x.invoke(t, 0, "check")
	x.calls(t, "")
	st := x.summary(t).States[o.ID]
	if st.Phase != "done" || len(st.Command) != 0 || len(st.ItemIDs) != 1 {
		t.Fatal(st)
	}
	if code, out, diag := kl("validate", "--config", x.config, "--docs", x.docs); code != 0 {
		t.Fatal(out, diag)
	}
}

func TestTaskChangeCommand(t *testing.T) {
	x := taskSample(t, 2)
	x.configure(t, "internal", "A")
	x.invoke(t, 0, "make")
	x.invoke(t, 0, "run", "--limit", "1")
	x.calls(t, "A")
	x.configure(t, "internal", "B")
	x.invoke(t, 0, "run")
	x.calls(t, "AB")
	for i, o := range x.summary(t).Orders {
		st := readJSON[task.State](t, filepath.Join(x.work, o.ID, "state.json"))
		if st.Phase != "done" || st.Command[len(st.Command)-1] != string("AB"[i]) || st.ItemIDs[0] != fmt.Sprintf("REQ-PUMP-%03d", i+1) {
			t.Fatal(st)
		}
	}
}

func TestTaskPartialReport(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "internal", "bad")
	x.invoke(t, 0, "make")
	x.invoke(t, 1, "run")
	x.invoke(t, 1, "run")
	x.calls(t, "badbadbad")
	s := x.summary(t)
	o := s.Orders[0]
	st := readJSON[task.State](t, filepath.Join(x.work, o.ID, "state.json"))
	if !reflect.DeepEqual(st, s.States[o.ID]) || st.Phase != "partial" || st.Attempts != 3 || len(st.ItemIDs) != 1 ||
		len(st.Rejected) != 1 || st.Rejected[0].Title != "오류 B" || !strings.Contains(st.Rejected[0].Reason, "quote") ||
		len(st.UnusedBlocks) == 0 || s.UnusedCount != len(st.UnusedBlocks) {
		t.Fatal(st)
	}
	entries, err := os.ReadDir(filepath.Join(x.root, "knowledge", "candidates"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "REQ-PUMP-001.md" {
		t.Fatal(entries, err)
	}
	for _, file := range []string{"report.json", "report.md", o.ID + "/order-2.md", o.ID + "/order-3.md"} {
		data, err := os.ReadFile(filepath.Join(x.work, file))
		if err != nil || !strings.Contains(string(data), "오류 B") || !strings.Contains(string(data), "quote") ||
			!strings.Contains(string(data), "펌프 개요") {
			t.Fatalf("%s: %v %s", file, err, data)
		}
	}
}

func TestTaskCLIFailures(t *testing.T) {
	for _, mode := range []string{"timeout", "limit", "fail"} {
		t.Run(mode, func(t *testing.T) {
			n, code := 1, 1
			if mode == "fail" {
				n, code = 4, 3
			}
			x := taskSample(t, n)
			x.configure(t, "internal", mode)
			x.invoke(t, 0, "make")
			x.invoke(t, code, "run")
			x.calls(t, strings.Repeat(mode, min(n, 3)))
			stats := readJSON[task.Statistics](t, filepath.Join(x.work, "summary.json"))
			codeName := map[string]string{"timeout": "cli_timeout", "fail": "cli_crash", "limit": "cli_limit"}[mode]
			if len(stats.Failures) != 1 || stats.Failures[codeName] != min(n, 3) || stats.States["failed"] != min(n, 3) || stats.CLIMS <= 0 {
				t.Fatal(mode, stats)
			}
			x.invoke(t, 1, "check")
			if checked := readJSON[task.Statistics](t, filepath.Join(x.work, "summary.json")); checked.Failures[codeName] != min(n, 3) || checked.CLIMS != stats.CLIMS {
				t.Fatal(checked)
			}
			for i, o := range x.summary(t).Orders {
				st := readJSON[task.State](t, filepath.Join(x.work, o.ID, "state.json"))
				if i == 3 && st.Phase == "ready" {
					continue
				}
				if st.Phase != "failed" || st.Attempts != 0 || strings.Contains(st.Failure, x.log) ||
					(mode != "fail" && !strings.Contains(st.Failure, mode)) {
					t.Fatal(st)
				}
				want := map[string]string{"timeout": "waiting [가림:secret]", "limit": "overflow [가림:secret]", "fail": "exit code 15"}[mode]
				if !strings.Contains(st.Failure, want) || strings.Contains(st.Failure, "sk-synthetic") {
					t.Fatalf("%s: missing or unsafe diagnostic", mode)
				}
			}
		})
	}
}

func TestTaskMaskedCLIDiagnostic(t *testing.T) {
	x := taskSample(t, 1)
	const key = "fake.+[key]=only"
	t.Setenv("KL_API_KEY", key)
	x.configure(t, "internal", "diagnostic")
	cfg := strings.Replace(string(taskBytes(t, x.config)), "[KL_TASK_TEST_LOG]", "[KL_TASK_TEST_LOG, KL_API_KEY]", 1)
	write(t, x.config, []byte(cfg))
	x.invoke(t, 0, "make")
	diag := x.invoke(t, 1, "run")
	x.calls(t, "diagnostic")
	s := x.summary(t)
	id := s.Orders[0].ID
	failure := s.States[id].Failure
	const want = "CLI crash: 작업자 비정상 종료 (exit code 2): stderr: 거부 [가림:secret] [가림:custom] [가림:custom] [가림:email]\n" +
		"인증 [가림:secret]\n재시도 [가림:secret]"
	if s.States[id].Phase != "failed" || failure != want {
		t.Fatal("expected exit code 2 and three masked lines")
	}
	md := "    CLI 실패 " + strings.ReplaceAll(want, "\n", "\n    ") + "\n"
	if !strings.Contains(string(taskBytes(t, filepath.Join(x.work, "report.md"))), md) {
		t.Fatal("Markdown and JSON diagnostics differ")
	}
	secrets := []string{key, "sk-syntheticABC", "사번-123456", "user@example.test", "syntheticToken", "sk-syntheticXYZ",
		"FOURTH_LINE", "FIFTH_LINE", "hiddenTitle", "\x1b", "\\u001b", "\r"}
	x.noSecret(t, secrets...)
	auto := string(taskBytes(t, filepath.Join(x.work, "summary.json")))
	code, out, errOut := kl("summary", "--task", x.work)
	if code != 0 || strings.TrimSpace(out) != auto || !strings.Contains(auto, `"cli_crash": 1`) {
		t.Fatal("expected one CLI crash in both summaries")
	}
	for _, text := range append(secrets, "거부", "인증", "재시도", "exit code", "stderr", "[가림:") {
		if strings.Contains(out+errOut+diag, text) {
			t.Fatal("private diagnostic escaped to summary or console")
		}
	}
	// A reviewed manual answer must still recover the sample after CLI failure.
	write(t, filepath.Join(x.work, id, "result-1.txt"), []byte(pumpAnswer))
	x.invoke(t, 0, "check")
	x.comparePumpSample(t)
}

func TestCLIRedactor(t *testing.T) {
	redact := cliRedactor([]string{"xABC"}, []string{"HOME=/home/test", "PATH=/usr/bin", "VALUE=ABCD", "SHORT=xyz"})
	if got := redact("/home/test /usr/bin xABCD xyz"); got != "/home/test /usr/bin [가림:custom] xyz" {
		t.Fatal("path exemptions, length threshold or overlapping masks")
	}
	if got := cliRedactor([]string{"["}, nil)("hidden"); !strings.HasPrefix(got, "[가림:") {
		t.Fatal("invalid mask must fail closed")
	}
	redact = cliRedactor([]string{"^local-only$"}, []string{"KL_API_KEY=firstPart\r\n secondPart ", "TOKEN=abc"})
	if got := redact("denied firstPart\nlocal-only\nsecondPart abc"); got != "denied [가림:custom]\n[가림:custom]\n[가림:custom] [가림:custom]" {
		t.Fatal("multiline credential, anchored mask or short token exposed")
	}
	if got := redact("denied\n-----BEGIN PRIVATE KEY-----\nsyntheticPayload"); got != "denied\n[가림:secret]" {
		t.Fatal("incomplete private key exposed")
	}
}

func TestTaskTruncatedStderr(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "internal", "long-stderr")
	t.Setenv("KL_API_KEY", "prefix-private")
	cfg := strings.Replace(string(taskBytes(t, x.config)), "[KL_TASK_TEST_LOG]", "[KL_TASK_TEST_LOG, KL_API_KEY]", 1)
	write(t, x.config, []byte(cfg))
	x.invoke(t, 0, "make")
	x.invoke(t, 1, "run")
	s := x.summary(t)
	failure := s.States[s.Orders[0].ID].Failure
	if !strings.Contains(failure, "exit code 2") || !strings.Contains(failure, "[가림:stderr 상한 초과]") {
		t.Fatal("truncated stderr must be withheld")
	}
	x.noSecret(t, "prefix")
}

func TestTaskMissingCLI(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "internal", "A")
	cfg, issues := validate.LoadConfig(x.config)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	t.Setenv("KL_API_KEY", "syntheticMissing")
	cfg.Task.Env = []string{"KL_API_KEY"}
	cfg.Task.Command = []string{filepath.Join(x.root, "syntheticMissing")}
	_, err := (commandRunner{cfg}).Run(t.Context(), nil)
	if err == nil || !strings.Contains(err.Error(), "CLI crash") || !strings.Contains(err.Error(), "[가림:") ||
		strings.Contains(err.Error(), "syntheticMissing") || strings.Contains(err.Error(), "exit code") {
		t.Fatal("missing executable must have a masked error and no invented exit code")
	}
}

func TestTaskWorkAndArguments(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "internal", "A")
	x.invoke(t, 2, "run", "--limit=-1")
	x.invoke(t, 2, "check", "--confirm-orders")
	for _, path := range []string{"docs", "wiki", "knowledge"} {
		x.work = filepath.Join(x.root, path, "작업")
		x.invoke(t, 2, "run")
		if _, err := os.Stat(x.work); !os.IsNotExist(err) {
			t.Fatal("unsafe work created")
		}
	}
	x.calls(t, "")
}

func TestTaskResumeRunningAndSaving(t *testing.T) {
	const second = `{"kind":"requirement","feature":"PUMP","title":"펌프 개요","basis":"fact","evidence":[{"loc":"body/p[1]","quote":"펌프 개요"}],"body":"펌프 개요"}`
	answer := []byte(`{"items":[` + pumpItem + "," + second + `],"none_reason":""}`)
	base := taskSample(t, 1)
	base.configure(t, "internal", "A")
	base.invoke(t, 0, "make")
	o := base.summary(t).Orders[0]
	write(t, filepath.Join(base.work, o.ID, "result-1.txt"), answer)
	base.invoke(t, 0, "run")
	want := base.summary(t).States[o.ID]
	if len(want.ItemIDs) != 2 || want.Phase != "done" {
		t.Fatal(want)
	}
	candidates := func(x taskFixture) string { return filepath.Join(x.root, "knowledge", "candidates") }
	for _, phase := range []string{"running", "saving"} {
		t.Run(phase, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, "internal", "fail")
			x.invoke(t, 0, "make")
			dir := filepath.Join(x.work, o.ID)
			write(t, filepath.Join(dir, "result-1.txt"), answer)
			st := task.State{Phase: phase, Command: []string{"previous"}}
			if phase == "saving" {
				st.Attempts = 1
				st.ItemIDs = want.ItemIDs
				name := want.ItemIDs[0] + ".md"
				write(t, filepath.Join(candidates(x), name), taskBytes(t, filepath.Join(candidates(base), name)))
			}
			state, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "state.json"), state)
			x.invoke(t, 0, "run")
			x.invoke(t, 0, "run")
			x.calls(t, "")
			got := x.summary(t).States[o.ID]
			if got.Phase != "done" || !reflect.DeepEqual(got.ItemIDs, want.ItemIDs) || !reflect.DeepEqual(got.Command, st.Command) {
				t.Fatal(got)
			}
			files, err := os.ReadDir(candidates(x))
			if err != nil || len(files) != 2 {
				t.Fatal(files, err)
			}
			for _, file := range files {
				name := file.Name()
				if !bytes.Equal(taskBytes(t, filepath.Join(candidates(x), name)), taskBytes(t, filepath.Join(candidates(base), name))) {
					t.Fatalf("different result %s", name)
				}
			}
		})
	}
}

func taskBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (x taskFixture) appendBlocks(t *testing.T, blocks ...model.Block) {
	t.Helper()
	path := filepath.Join(x.docs, "0.json")
	doc := readJSON[model.Document](t, path)
	doc.Blocks = append(doc.Blocks, blocks...)
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, data)
}

func TestTaskRequiresMake(t *testing.T) {
	for _, scope := range []string{"external", "", "internal"} {
		t.Run("scope-"+scope, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, scope, "A")
			for range 2 {
				diag := x.invoke(t, 2, "run", "--confirm-orders")
				if !strings.Contains(diag, "kl task make") {
					t.Fatal(diag)
				}
				x.calls(t, "")
				for _, name := range []string{"order.json", "order-1.md"} {
					if files, err := filepath.Glob(filepath.Join(x.work, "*", name)); err != nil || len(files) != 0 {
						t.Fatal("run created an order", err)
					}
				}
			}
		})
	}
}

func TestTaskConfirmationBoundToInput(t *testing.T) {
	for _, change := range []string{"source", "order-1.md", "order.json", "template", "new document"} {
		t.Run(change, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, "external", "A")
			x.invoke(t, 0, "make")
			o := x.summary(t).Orders[0]
			x.invoke(t, 0, "run", "--confirm-orders")
			x.calls(t, "A")
			dir := filepath.Join(x.work, o.ID)
			switch change {
			case "source":
				x.appendBlocks(t, model.Block{Loc: "body/p[99]", Kind: "paragraph", Text: "새 자료"})
			case "template":
				write(t, filepath.Join(x.root, "templates", "task-extract.md"), []byte("수정 {{blocks}}"))
			case "new document":
				doc := readJSON[model.Document](t, filepath.Join(x.docs, "0.json"))
				doc.Ref.Path = "가상 추가.xhtml"
				data, err := json.Marshal(doc)
				if err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(x.docs, "1.json"), data)
			case "order.json":
				o.InputSHA256 = strings.Repeat("0", 64)
				data, err := json.MarshalIndent(o, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(dir, change), data)
			case "order-1.md":
				write(t, filepath.Join(dir, change), []byte("새 자료"))
			}
			for range 2 {
				if diag := x.invoke(t, 2, "run", "--confirm-orders"); !strings.Contains(diag, "kl task make") {
					t.Fatal(diag)
				}
				x.calls(t, "A")
			}
		})
	}
}

func TestTaskPreflightAllOrders(t *testing.T) {
	for _, name := range []string{"order.json", "order-1.md", "order-2.md", "order-3.md"} {
		t.Run(name, func(t *testing.T) {
			x := taskSample(t, 2)
			x.configure(t, "", "A")
			x.invoke(t, 0, "make")
			path := filepath.Join(x.work, x.summary(t).Orders[1].ID, name)
			if name == "order.json" || name == "order-1.md" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, path, []byte("확인하지 않은 원문"))
			}
			x.invoke(t, 2, "run", "--confirm-orders", "--limit", "1")
			x.calls(t, "")
		})
	}
}

func TestTaskRedactionAndExternalRetries(t *testing.T) {
	values := []string{
		"aws" + "ExampleValue", "base" + "ExampleValue", "key" + "ExampleValue",
		"pem" + "ExampleValue", "가상" + "비밀값", "가상" + "암호값", "u:" + "pw",
		"xoxb-" + "123456789012-abcdefghijklmnop", "AIza" + "SyA1234567890abcdefghijklmnopqrstuv",
		"eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJ" + "zdWIiOiIxIn0." + "c2lnbmF0dXJl",
		"열" + "가상값", "행" + "가상값", "010-" + "1234-5678",
	}
	body := strings.Join([]string{
		"AWS_SECRET_ACCESS_KEY=" + values[0], "SECRET_KEY_BASE=" + values[1], "private_key: " + values[2],
		"-----BEGIN " + "RSA PRIVATE KEY-----\n" + values[3] + "\n-----END " + "RSA PRIVATE KEY-----",
		"비밀번호: " + values[4], "암호 = " + values[5], "postgres://" + values[6] + "@host", values[7], values[8], values[9],
	}, "\n")
	for _, scope := range []string{"external", ""} {
		t.Run("scope-"+scope, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, scope, "bad")
			x.appendBlocks(t,
				model.Block{Loc: "body/p[80]", Kind: "paragraph", Text: body},
				model.Block{Loc: "body/p[81]", Kind: "paragraph", Text: strings.Join([]string{"postgres://" + values[6] + "@host", values[7], values[8], values[9]}, " "), Headings: []string{values[12], "token=" + values[1]}},
				model.Block{Loc: "body/tbl[1]/r[1]/c[1]", Kind: "table_cell", Text: "항목"},
				model.Block{Loc: "body/tbl[1]/r[1]/c[2]", Kind: "table_cell", Text: "비밀번호"},
				model.Block{Loc: "body/tbl[1]/r[2]/c[2]", Kind: "table_cell", Text: values[10]},
				model.Block{Loc: "sheet[설정]/A1", Kind: "cell", Text: "API Token"},
				model.Block{Loc: "sheet[설정]/B1", Kind: "cell", Text: values[11]},
			)
			x.invoke(t, 1, "make")
			if len(x.summary(t).Skipped) != 6 {
				t.Fatal("expected six secret omissions")
			}
			o := x.summary(t).Orders[0]
			dir := filepath.Join(x.work, o.ID)
			base := taskBytes(t, filepath.Join(dir, "order-1.md"))
			check := func(path string) {
				t.Helper()
				data := string(taskBytes(t, path))
				for i, value := range values {
					if strings.Contains(data, value) {
						t.Fatalf("%s leaked value %d", filepath.Base(path), i)
					}
				}
				if strings.Count(data, "[가림:secret]") < 4 || strings.Contains(data, "비밀번호") || strings.Contains(data, "API Token") || !strings.Contains(data, "[가림:phone]") {
					t.Fatalf("%s missing redactions", filepath.Base(path))
				}
			}
			check(filepath.Join(dir, "order-1.md"))
			for n := 0; n < 2; n++ {
				for _, name := range []string{"report.json", "report.md", o.ID + "/state.json"} {
					check(filepath.Join(x.work, name))
				}
				if n == 0 {
					x.invoke(t, 1, "run", "--confirm-orders")
					x.calls(t, "badbadbad")
				}
			}
			for _, name := range []string{"order-2.md", "order-3.md"} {
				retry := taskBytes(t, filepath.Join(dir, name))
				if !bytes.HasPrefix(retry, base) || !bytes.Contains(retry, []byte("quote")) || bytes.Contains(retry, []byte("오류 B")) {
					t.Fatalf("%s must only add validation reasons", name)
				}
			}
		})
	}
}

func TestTaskRetryOmissionsAndRepair(t *testing.T) {
	const source = "압력 10\u00a0bar 초과"
	a := strings.NewReplacer("body/p[2]", "L3-L3", "과압이 감지되면 펌프를 멈춘다.", "압력 10 bar 초과").Replace(pumpItem)
	b := strings.Replace(a, "과압 감지 시 펌프 정지", "비상 정지 요구", 1)
	bad := strings.Replace(b, "10 bar", "20 bar", 1)
	items := func(values ...string) string {
		return `{"items":[` + strings.Join(values, ",") + `],"none_reason":""}`
	}
	c := strings.NewReplacer("PUMP", "미분류", "과압 감지 시 펌프 정지", "분류 대기", "L3-L3", "L5-L5", "압력 10 bar 초과", "냉각 기준 온도").Replace(a)
	fix := func(number int, item string) string {
		return fmt.Sprintf(`{"resolutions":[{"number":%d,"action":"fix","item":%s}]}`, number, item)
	}
	const withdraw = `{"resolutions":[{"number":1,"action":"withdraw","reason":"근거 불충분 fake@example.org"}]}`
	for _, tc := range []struct {
		name, first, second, phase                string
		count, code, pending, unclassified, extra int
	}{
		{"omitted", items(a, bad), items(a), "partial", 1, 1, 1, 0, 1},
		{"renamed", items(a, bad), fix(1, strings.Replace(bad, "비상 정지 요구", "이름 변경", 1)), "partial", 1, 1, 1, 0, 0},
		{"missing", items(a, bad), `{"resolutions":[]}`, "partial", 1, 1, 1, 0, 0},
		{"empty", items(bad), `{"items":[],"none_reason":"없음"}`, "rejected", 0, 1, 1, 0, 0},
		{"repaired", items(a, bad), fix(1, b), "done", 2, 0, 0, 0, 0},
		{"different loc", items(a, bad), fix(1, strings.Replace(c, "미분류", "PUMP", 1)), "done", 2, 0, 0, 0, 0},
		{"unclassified", items(a, c, bad), fix(1, b), "partial", 2, 1, 0, 1, 0},
		{"invalid retry", items(a, c, bad), "broken", "partial", 1, 1, 1, 1, 0},
		{"withdraw", items(a, bad), withdraw, "done", 1, 0, 0, 0, 0},
		{"unrequested", items(a, bad), fix(99, c), "partial", 1, 1, 1, 0, 1},
		{"invalid first", "not JSON", items(a), "done", 1, 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, "internal", "fail")
			write(t, x.config, bytes.Replace(taskBytes(t, x.config), []byte("retries: 2"), []byte("retries: 1"), 1))
			x.appendBlocks(t, model.Block{Loc: "L3-L3", Kind: "paragraph", Text: source},
				model.Block{Loc: "L5-L5", Kind: "paragraph", Text: "냉각 기준 온도"})
			x.invoke(t, 0, "make")
			id := x.summary(t).Orders[0].ID
			dir := filepath.Join(x.work, id)
			write(t, filepath.Join(dir, "result-1.txt"), []byte(tc.first))
			x.invoke(t, 1, "check")
			first := x.summary(t).States[id]
			retry := string(taskBytes(t, filepath.Join(dir, "order-2.md")))
			var original []byte
			if tc.name == "invalid first" {
				if len(first.ItemIDs)+len(first.Unclassified)+len(first.Rejected) != 0 || !strings.Contains(retry, "none_reason") || strings.Contains(retry, "resolutions") {
					t.Fatal(first, retry)
				}
			} else {
				if len(first.Rejected) != 1 || first.Rejected[0].Number != 1 || !strings.Contains(retry, "resolutions") ||
					!strings.Contains(retry, "비상 정지 요구") || strings.Contains(retry, "과압 감지 시 펌프 정지") || strings.Contains(retry, "분류 대기") ||
					len(first.Unclassified) != tc.unclassified {
					t.Fatal(first, retry)
				}
				if tc.count > 0 {
					if len(first.ItemIDs) != 1 {
						t.Fatal(first)
					}
					original = taskBytes(t, filepath.Join(x.root, "knowledge", "candidates", first.ItemIDs[0]+".md"))
				}
			}
			write(t, filepath.Join(dir, "result-2.txt"), []byte(tc.second))
			x.invoke(t, tc.code, "run")
			x.calls(t, "")
			st := readJSON[task.State](t, filepath.Join(dir, "state.json"))
			if !reflect.DeepEqual(st, x.summary(t).States[id]) || st.Phase != tc.phase || st.Attempts != 2 ||
				len(st.ItemIDs) != tc.count || len(st.Rejected) != tc.pending || len(st.Unclassified) != tc.unclassified || len(st.Unrequested) != tc.extra {
				t.Fatal(st)
			}
			md := string(taskBytes(t, filepath.Join(x.work, "report.md")))
			if original != nil && !bytes.Equal(original, taskBytes(t, filepath.Join(x.root, "knowledge", "candidates", st.ItemIDs[0]+".md"))) {
				t.Fatal("changed initial candidate")
			}
			if tc.name == "withdraw" {
				if len(st.Withdrawn) != 1 || st.Withdrawn[0].Number != 1 || !strings.Contains(st.Withdrawn[0].Reason, "근거 불충분 [가림:email]") ||
					!strings.Contains(md, "철회 번호 1") || !strings.Contains(md, st.Withdrawn[0].Reason) {
					t.Fatal(st, md)
				}
				for _, name := range []string{"report.md", "report.json", id + "/state.json"} {
					if bytes.Contains(taskBytes(t, filepath.Join(x.work, name)), []byte("fake@example.org")) {
						t.Fatal(name)
					}
				}
			}
			if tc.name == "unrequested" && (st.Unrequested[0].Number != 99 || !strings.Contains(md, "번호 외 항목") || !strings.Contains(md, "99")) {
				t.Fatal(st, md)
			}
			if tc.unclassified > 0 && (st.Unclassified[0].Title != "분류 대기" || !strings.Contains(md, "분류 대기")) {
				t.Fatal(st, md)
			}
			for loc, used := range map[string]bool{"L3-L3": tc.count > 0, "L5-L5": tc.unclassified > 0 || tc.name == "different loc"} {
				if slices.Contains(st.UsedLocs, loc) != used || slices.ContainsFunc(st.UnusedBlocks, func(b task.UnusedBlock) bool { return b.Loc == loc }) == used {
					t.Fatal(loc, st)
				}
			}
			if tc.pending == 1 {
				r := st.Rejected[0]
				if r.Number != 1 || r.Title != "비상 정지 요구" || !strings.Contains(r.Reason, "quote") || !strings.Contains(md, r.Title) || !strings.Contains(md, r.Reason) {
					t.Fatal(r, md)
				}
			} else if strings.Contains(md, "실패 항목") || len(st.Issues) > 0 {
				t.Fatal(md)
			}
			if tc.count == 0 {
				return
			}
			cfg, _ := validate.LoadConfig(x.config)
			for i, itemID := range st.ItemIDs {
				path := filepath.Join(x.root, "knowledge", "candidates", itemID+".md")
				item, issues := validate.ValidateItemFile(path, cfg)
				want := source
				if i == 1 && tc.name == "different loc" {
					want = "냉각 기준 온도"
				}
				if len(issues) > 0 || len(item.Evidence) != 1 || item.Evidence[0].Quote != want {
					t.Fatal(item, issues)
				}
			}
			if code, out, diag := kl("validate", "--config", x.config, "--docs", x.docs); code != 0 || !strings.Contains(out, "위반 0건") {
				t.Fatal(code, out, diag)
			}
		})
	}
}

func TestTaskVerifySavedCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, phase, reason string
		changed             bool
	}{
		{"missing", "saving", "누락", true},
		{"edited", "saving", "SHA-256", true},
		{"finished", "done", "SHA-256", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, "internal", "fail")
			x.invoke(t, 0, "make")
			id := x.summary(t).Orders[0].ID
			dir := filepath.Join(x.work, id)
			second := strings.Replace(pumpItem, "과압 감지 시 펌프 정지", "비상 정지 요구", 1)
			write(t, filepath.Join(dir, "result-1.txt"), []byte(`{"items":[`+pumpItem+","+second+`],"none_reason":""}`))
			x.invoke(t, 0, "run")
			st := x.summary(t).States[id]
			st.Phase = tc.phase
			data, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "state.json"), data)
			const missing = "REQ-PUMP-002"
			path := filepath.Join(x.root, "knowledge", "candidates", missing+".md")
			if tc.name == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, path, append(taskBytes(t, path), []byte("수정")...))
			}
			if tc.changed {
				x.appendBlocks(t, model.Block{Loc: "body/p[99]", Kind: "paragraph", Text: "추가 문단"})
			}
			for range 2 {
				x.invoke(t, 1, "run")
				st = readJSON[task.State](t, filepath.Join(dir, "state.json"))
				if !reflect.DeepEqual(st, x.summary(t).States[id]) || st.Phase != "changed" ||
					!reflect.DeepEqual(st.ItemIDs, []string{"REQ-PUMP-001"}) || len(st.Reprocess) != 1 ||
					!strings.Contains(st.Reprocess[0], missing) || !strings.Contains(st.Reprocess[0], tc.reason) {
					t.Fatal(st)
				}
				md := string(taskBytes(t, filepath.Join(x.work, "report.md")))
				if !strings.Contains(md, "저장 ID REQ-PUMP-001\n") || !strings.Contains(md, "재처리 필요 "+st.Reprocess[0]) {
					t.Fatal(md)
				}
			}
			x.calls(t, "")
		})
	}
}

func TestTaskExternalLock(t *testing.T) {
	for _, scope := range []string{"external", "", "internal"} {
		for _, setting := range []string{"", "false", "true"} {
			t.Run("scope-"+scope+"/allow-"+setting, func(t *testing.T) {
				x := taskSample(t, 1)
				x.configure(t, scope, "A")
				cfg := strings.Replace(string(taskBytes(t, x.config)), "  allow_external: true\n", "", 1)
				if setting != "" {
					cfg = strings.Replace(cfg, "task:\n", "task:\n  allow_external: "+setting+"\n", 1)
				}
				write(t, x.config, []byte(cfg))
				x.invoke(t, 0, "make")
				x.calls(t, "")
				if scope == "internal" {
					x.invoke(t, 0, "run")
					x.calls(t, "A")
					return
				}
				if setting != "true" {
					if diag := x.invoke(t, 2, "run", "--confirm-orders"); !strings.Contains(diag, "allow_external") {
						t.Fatal(diag)
					}
					x.calls(t, "")
					o := x.summary(t).Orders[0]
					write(t, filepath.Join(x.work, o.ID, "result-1.txt"), []byte(pumpAnswer))
					x.invoke(t, 0, "check")
					x.comparePumpSample(t)
					x.calls(t, "")
					return
				}
				x.invoke(t, 2, "run")
				x.calls(t, "")
				x.invoke(t, 0, "run", "--confirm-orders")
				x.calls(t, "A")
			})
		}
	}
}

func TestTaskExternalNonBoolean(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "external", "A")
	cfg := strings.Replace(string(taskBytes(t, x.config)), "allow_external: true", "allow_external: 'true'", 1)
	write(t, x.config, []byte(cfg))
	for _, action := range []string{"make", "run", "check"} {
		if diag := x.invoke(t, 2, action); !strings.Contains(diag, "invalid_task_allow_external") {
			t.Fatal(diag)
		}
	}
	x.calls(t, "")
}
