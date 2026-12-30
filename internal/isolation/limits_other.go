//go:build !linux && !windows && !darwin

package isolation

import (
	"os"
	"time"
)

const (
	enforced = false
	notice   = "이 운영체제에서는 OS 수준의 하드 메모리·CPU 상한을 보장하지 않는다. " +
		"시간 상한과 Go 런타임의 메모리 소프트 상한만 적용한다."
)

func applyOS(Limits) error { return nil }

func osCPUExceeded(*os.ProcessState, time.Duration) bool { return false }
