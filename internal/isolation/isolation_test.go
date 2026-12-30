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
