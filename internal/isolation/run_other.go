//go:build !windows

package isolation

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

func runCommand(ctx context.Context, spec Spec, stdout, stderr io.Writer) (*os.ProcessState, error) {
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	cmd.Env, cmd.Dir = spec.Env, spec.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = spec.Stdin, stdout, stderr
	cmd.WaitDelay = 2 * time.Second // 작업자가 끝난 뒤에도 열린 파이프를 기다리는 한도
	isolateGroup(cmd)
	cmd.Cancel = func() error { return killGroup(cmd.Process) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	err := cmd.Wait()
	_ = killGroup(cmd.Process) // 작업자가 남긴 프로세스가 있으면 함께 끝낸다.
	return cmd.ProcessState, err
}
