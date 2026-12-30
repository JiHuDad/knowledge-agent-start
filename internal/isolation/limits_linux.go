package isolation

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

const (
	enforced = true
	notice   = "시간 상한과 함께 메모리(RLIMIT_DATA)·CPU(RLIMIT_CPU) 상한을 OS가 강제한다."
)

func applyOS(l Limits) error {
	// RLIMIT_AS는 Go 런타임이 예약만 하는 주소 공간까지 세므로 쓰지 않는다.
	// RLIMIT_DATA는 실제로 쓸 수 있게 잡은 익명 메모리를 센다(Linux 4.7+).
	if l.MemoryBytes > 0 {
		if err := lower(syscall.RLIMIT_DATA, uint64(l.MemoryBytes), uint64(l.MemoryBytes)); err != nil {
			return fmt.Errorf("RLIMIT_DATA: %w", err)
		}
	}
	// Go는 SIGXCPU를 무시하므로 1초 뒤의 하드 상한에서 SIGKILL로 끝난다.
	if l.CPUSeconds > 0 {
		if err := lower(syscall.RLIMIT_CPU, uint64(l.CPUSeconds), uint64(l.CPUSeconds)+1); err != nil {
			return fmt.Errorf("RLIMIT_CPU: %w", err)
		}
	}
	return nil
}

// lower는 이미 더 낮게 걸린 상한은 올리지 않는다.
func lower(resource int, soft, hard uint64) error {
	var cur syscall.Rlimit
	if err := syscall.Getrlimit(resource, &cur); err != nil {
		return err
	}
	next := syscall.Rlimit{Cur: min(soft, cur.Max), Max: min(hard, cur.Max)}
	return syscall.Setrlimit(resource, &next)
}

func osCPUExceeded(state *os.ProcessState, limit time.Duration) bool {
	return state.UserTime()+state.SystemTime() >= limit
}
