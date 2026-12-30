//go:build unix

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type taskTree struct {
	CLI, Child int
	Dir        string
}

func TestTaskTreeHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	if os.Args[len(os.Args)-1] == "child" {
		sleepForever()
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTaskTreeHelper$", "--", "child")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(taskTree{os.Getpid(), cmd.Process.Pid, dir})
	if err != nil {
		t.Fatal(err)
	}
	write(t, os.Getenv("KL_TASK_TEST_LOG"), data)
	sleepForever()
}

func TestTaskSignalsKillTree(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			x := taskSample(t, 1)
			x.configure(t, "internal", "tree")
			cfg := strings.Replace(string(taskBytes(t, x.config)), "TestTaskHelper", "TestTaskTreeHelper", 1)
			write(t, x.config, []byte(strings.Replace(cfg, "seconds: 5", "seconds: 60", 1)))
			x.invoke(t, 0, "make")

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "task", "run", "--config", x.config, "--docs", x.docs, "--work", x.work)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			var tree taskTree
			for {
				data, err := os.ReadFile(x.log)
				if err == nil && json.Unmarshal(data, &tree) == nil {
					break
				}
				if ctx.Err() != nil {
					t.Fatal("fake CLI did not start")
				}
				time.Sleep(10 * time.Millisecond)
			}
			for _, pid := range []int{tree.CLI, tree.Child} {
				if pid <= 1 || syscall.Kill(pid, 0) != nil {
					t.Fatalf("invalid helper pid %d", pid)
				}
				t.Cleanup(func() {
					if t.Failed() {
						_ = syscall.Kill(pid, syscall.SIGKILL)
					}
				})
			}
			// Unix locks both directories directly, without creating a lock file.
			checkLocks := func(held bool) {
				t.Helper()
				for _, dir := range []string{x.work, filepath.Join(x.root, "knowledge")} {
					f, err := os.Open(dir)
					if err != nil {
						t.Fatal(err)
					}
					err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
					f.Close()
					if held && !errors.Is(err, syscall.EWOULDBLOCK) || !held && err != nil {
						t.Fatalf("%s lock held=%t: %v", dir, held, err)
					}
					if files, err := filepath.Glob(filepath.Join(dir, "*.lock")); err != nil || len(files) != 0 {
						t.Fatalf("unexpected lock files: %v (%v)", files, err)
					}
				}
			}
			checkLocks(true)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != exitUnavailable {
				t.Fatalf("expected cancellation exit 3, got %v", err)
			}
			for _, pid := range []int{tree.CLI, tree.Child} {
				for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
					if ctx.Err() != nil {
						t.Fatalf("process %d survived %v", pid, sig)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if _, err := os.Stat(tree.Dir); !os.IsNotExist(err) || !strings.HasPrefix(filepath.Base(tree.Dir), "kl-task-") {
				t.Fatalf("temporary directory %s: %v", tree.Dir, err)
			}
			checkLocks(false)
			t.Logf("exit 3, CLI %d and child %d gone, locks released, temporary directory removed", tree.CLI, tree.Child)
		})
	}
}
