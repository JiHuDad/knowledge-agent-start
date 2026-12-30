package isolation

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	enforced = true
	notice   = "시간 상한과 함께 메모리·CPU 상한을 Windows Job Object가 강제한다."
)

const (
	jobExtendedLimitInformation = 9
	jobLimitProcessTime         = 0x00000002
	jobLimitProcessMemory       = 0x00000100
	jobLimitDieOnException      = 0x00000400
	errorNotEnoughQuota         = 1816 // CPU 시간 상한으로 끝난 프로세스의 종료 코드
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject = kernel32.NewProc("CreateJobObjectW")
	procSetInformation  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcess   = kernel32.NewProc("AssignProcessToJobObject")
)

type jobBasicLimits struct {
	PerProcessUserTimeLimit int64 // 100ns 단위
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobExtendedLimits struct {
	Basic jobBasicLimits
	// 32비트에서도 C 구조체처럼 다음 필드를 8바이트 경계에 둔다.
	_                     [4 * (1 - ^uintptr(0)>>63)]byte
	IoInfo                [6]uint64
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// applyOS는 자기 자신을 새 Job Object에 넣는다. 원본을 읽기 전에 걸리므로 부모가
// 자식을 넣을 때의 틈이 없다. 핸들은 프로세스가 끝날 때까지 열어 둔다.
func applyOS(l Limits) error {
	var info jobExtendedLimits
	info.Basic.LimitFlags = jobLimitDieOnException
	if l.MemoryBytes > 0 {
		info.Basic.LimitFlags |= jobLimitProcessMemory
		info.ProcessMemoryLimit = uintptr(min(uint64(l.MemoryBytes), uint64(^uintptr(0))))
	}
	if l.CPUSeconds > 0 {
		info.Basic.LimitFlags |= jobLimitProcessTime
		info.Basic.PerProcessUserTimeLimit = int64(l.CPUSeconds) * 10_000_000
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	job, err := createJob(&info)
	if err != nil {
		return err
	}
	if err := assignJob(job, self); err != nil {
		syscall.CloseHandle(job)
		return err
	}
	return nil
}

func createJob(info *jobExtendedLimits) (syscall.Handle, error) {
	job, _, err := procCreateJobObject.Call(0, 0)
	if job == 0 {
		return 0, fmt.Errorf("CreateJobObject: %w", err)
	}
	ok, _, err := procSetInformation.Call(job, jobExtendedLimitInformation,
		uintptr(unsafe.Pointer(info)), unsafe.Sizeof(*info))
	if ok == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return 0, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	return syscall.Handle(job), nil
}

func assignJob(job, process syscall.Handle) error {
	if ok, _, err := procAssignProcess.Call(uintptr(job), uintptr(process)); ok == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

func osCPUExceeded(state *os.ProcessState, _ time.Duration) bool {
	return state.ExitCode() == errorNotEnoughQuota
}
