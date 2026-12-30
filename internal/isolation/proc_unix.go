//go:build unix

package isolation

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// isolateGroup은 작업자를 새 프로세스 그룹에 둔다.
func isolateGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// killGroup은 작업자의 프로세스 그룹 전체를 강제 종료한다.
func killGroup(p *os.Process) error {
	err := syscall.Kill(-p.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
