//go:build !unix && !windows

package isolation

import (
	"os"
	"os/exec"
)

func isolateGroup(*exec.Cmd) {}

// killGroup은 작업자 프로세스를 종료한다. 작업자는 다른 프로세스를 만들지 않는다.
func killGroup(p *os.Process) error { return p.Kill() }
