//go:build unix || windows

package isolation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "__child" {
		switch os.Args[2] {
		case "echo":
			fmt.Print(strings.Join(os.Args[3:], "|"), "|env=", len(os.Environ()))
		case "env":
			_, secret := os.LookupEnv("SECRET_TOKEN")
			fmt.Printf("%s|secret=%t|env=%d", os.Getenv("ALLOWED"), secret, len(os.Environ()))
		case "stdin":
			if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
				os.Exit(3)
			}
		case "diagnostic":
			fmt.Fprint(os.Stderr, "\x1b[2K\r\n \x1b[31m\x1b[0m\t\n")
			fmt.Fprintln(os.Stderr, "\x1b[31m  거부\x1b[0m", os.Getenv("KL_API_KEY"))
			fmt.Fprint(os.Stderr, "\x1b]0;hidden\x07인증 Bear\x1b[1mer syntheticToken  \r")
			fmt.Fprint(os.Stderr, "\x1b]8;;hidden\x1b\\실패 sk-syntheticKey\x1b]8;;\x1b\\\nfour\nfive\n")
			os.Exit(2)
		case "spawn": // 손자 프로세스가 stdout을 붙든 채 남는다.
			child := exec.Command(os.Args[0], "__child", "sleep")
			child.Stdout = os.Stdout
			if err := child.Start(); err != nil {
				os.Exit(3)
			}
			if err := os.WriteFile(os.Args[3], []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
				os.Exit(3)
			}
			time.Sleep(time.Hour)
		case "sleep":
			time.Sleep(time.Hour)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func spec(t *testing.T, args ...string) Spec {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Spec{Path: exe, Args: append([]string{"__child"}, args...), Dir: t.TempDir(), MaxOutput: 1024}
}

func TestRunPassesArgumentsWithoutShellOrEnvironment(t *testing.T) {
	t.Setenv("KL_TEST_SECRET", "topsecret")
	out, err := Run(context.Background(), spec(t, "echo", "a b", "$(x); *"))
	if err != nil || string(out) != "a b|$(x); *|env=0" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestRunOnlyExplicitEnvironment(t *testing.T) {
	t.Setenv("SECRET_TOKEN", "xyz")
	t.Setenv("ALLOWED", "parent")
	s := spec(t, "env")
	s.Env = []string{"ALLOWED=1"}
	out, err := Run(context.Background(), s)
	if err != nil || string(out) != "1|secret=false|env=1" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestRunStdin(t *testing.T) {
	s := spec(t, "stdin")
	s.Stdin = strings.NewReader("order-data")
	out, err := Run(context.Background(), s)
	if err != nil || string(out) != "order-data" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestRunRedactedStderr(t *testing.T) {
	s := spec(t, "diagnostic")
	s.Env = []string{"KL_API_KEY=syntheticLiteral"}
	redact := strings.NewReplacer("syntheticLiteral", "[literal]", "Bearer syntheticToken", "[bearer]", "sk-syntheticKey", "[key]")
	out, err := RunWithRedaction(t.Context(), s, redact.Replace)
	var f *Failure
	const want = "작업자 비정상 종료 (exit code 2): stderr: 거부 [literal]\n인증 [bearer]\n실패 [key]"
	if out != nil || !errors.As(err, &f) || f.Reason != "crash" || f.Detail != want {
		t.Fatalf("unexpected CLI failure: %v", err)
	}
}

func TestRedactedStderrBoundary(t *testing.T) {
	const marker = "[가림:stderr 상한 초과]"
	for _, tc := range []struct {
		name, kept, extra, want string
	}{
		{"empty", " \r\n\x1b[2K", "", ""},
		{"exact", "one\ntwo\nthree", "", "one\ntwo\nthree"},
		{"partial first", "\n \nprivate", "Key", marker},
		{"partial second", "one\r\n\x1b[31mprivate", "Key", "one\n" + marker},
		{"partial third", "one\n\ntwo\rprivate", "Key\n", "one\ntwo\n" + marker},
		{"after newline", "one\ntwo\n", "privateKey", "one\ntwo\n" + marker},
		{"after third", "one\ntwo\nthree\r", "\nprivateKey", "one\ntwo\nthree"},
		{"inside OSC", "one\nprivate\x1b]title\n", "\x07Key", "one\n" + marker},
		{"controls", "\x1b7\x1b(B\x1b[?25l한글\x00\x07\x1b[2A\x1b8\n\x1bPpayload\x1b\\끝", "", "한글\n끝"},
		{"C1", "\x9b31m경고\u009b0m\u009dtitle\x9c\nC:\\작업 폴더", "", "경고\nC:\\작업 폴더"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := capped{limit: int64(len(tc.kept))}
			if _, err := c.Write([]byte(tc.kept + tc.extra)); err != nil {
				t.Fatal(err)
			}
			if got := c.redactedLines(func(s string) string { return s }); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunSampleStdin(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "samples", "a", "expected", "read", "docs", "점검 안내서.md.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := spec(t, "stdin")
	s.MaxOutput = int64(len(want))
	s.Stdin = bytes.NewReader(want)
	out, err := Run(context.Background(), s)
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("sample round trip: got %d bytes, want %d, err=%v", len(out), len(want), err)
	}
}

func TestRunLargeStdinOutputLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := spec(t, "stdin")
	s.Stdin = strings.NewReader(strings.Repeat("x", 1<<20))
	out, err := Run(ctx, s)
	var f *Failure
	if !errors.As(err, &f) || f.Reason != "limit" || out != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestRunOutputLimit(t *testing.T) {
	s := spec(t, "echo", strings.Repeat("x", 100))
	s.MaxOutput = 10
	out, err := Run(context.Background(), s)
	var f *Failure
	if !errors.As(err, &f) || f.Reason != "limit" || out != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	pidFile := t.TempDir() + "/pid"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := Run(ctx, spec(t, "spawn", pidFile))
	var f *Failure
	if !errors.As(err, &f) || f.Reason != "timeout" {
		t.Fatalf("err=%v", err)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 { // 고아가 된 손자는 init이 거둘 때까지 잠깐 남는다.
		if processExited(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("손자 프로세스 %d가 남음", pid)
}

func TestRunCanceledIsNotFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	_, err := Run(ctx, spec(t, "sleep"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestRunMissingExecutable(t *testing.T) {
	_, err := Run(context.Background(), Spec{Path: t.TempDir() + "/없음", MaxOutput: 1})
	var f *Failure
	if !errors.As(err, &f) || f.Reason != "crash" {
		t.Fatalf("err=%v", err)
	}
}
