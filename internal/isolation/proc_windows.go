package isolation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	jobLimitKillOnClose = 0x00002000
	createSuspended     = 0x00000004
	processSetQuota     = 0x0100
	threadSuspendResume = 0x0002
)

var (
	threadFirst  = kernel32.NewProc("Thread32First")
	threadNext   = kernel32.NewProc("Thread32Next")
	openThread   = kernel32.NewProc("OpenThread")
	resumeThread = kernel32.NewProc("ResumeThread")
)

// os.StartProcess는 주 스레드 핸들을 닫으므로 정지 상태인 프로세스의
// 스레드를 다시 연다. Job에 넣기 전에는 자식 코드가 실행되지 않는다.
func assignAndResume(job syscall.Handle, pid uint32) error {
	process, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer syscall.CloseHandle(process)
	if err := assignJob(job, process); err != nil {
		return err
	}

	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer syscall.CloseHandle(snapshot)
	var entry struct { // THREADENTRY32
		Size, Usage, ThreadID, OwnerPID uint32
		BasePriority, DeltaPriority     int32
		Flags                           uint32
	}
	for next := threadFirst; ; next = threadNext {
		entry.Size = uint32(unsafe.Sizeof(entry))
		if ok, _, err := next.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry))); ok == 0 {
			return fmt.Errorf("worker thread: %w", err)
		}
		if entry.OwnerPID != pid {
			continue
		}
		thread, _, err := openThread.Call(threadSuspendResume, 0, uintptr(entry.ThreadID))
		if thread == 0 {
			return fmt.Errorf("OpenThread: %w", err)
		}
		defer syscall.CloseHandle(syscall.Handle(thread))
		count, _, err := resumeThread.Call(thread)
		if uint32(count) == ^uint32(0) {
			return fmt.Errorf("ResumeThread: %w", err)
		}
		return nil
	}
}

func workerPath(path, dir string) (string, error) {
	if !strings.ContainsAny(path, `:/\`) {
		return exec.LookPath(path)
	}
	// .\worker 같은 명시적 상대 경로를 PATH에서 찾지 않는다.
	if filepath.VolumeName(path) == "" && !os.IsPathSeparator(path[0]) {
		path = filepath.Join(dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return exec.LookPath(abs)
}

// exec.Cmd는 Windows에서 부모의 SYSTEMROOT를 자동으로 추가한다.
// 명시된 환경만 전달하기 위해 os.StartProcess에 직접 파이프를 연결한다.
func runCommand(ctx context.Context, spec Spec, stdout, stderr io.Writer) (*os.ProcessState, error) {
	path, err := workerPath(spec.Path, spec.Dir)
	if err != nil {
		return nil, err
	}

	job, err := createJob(&jobExtendedLimits{Basic: jobBasicLimits{LimitFlags: jobLimitKillOnClose}})
	if err != nil {
		return nil, err
	}
	// 취소와 정상 종료가 겹쳐도 마지막 핸들은 한 번만 닫는다.
	killGroup := sync.OnceValue(func() error { return syscall.CloseHandle(job) })
	defer killGroup()

	in, send, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	defer send.Close()
	out, writeOut, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer out.Close()
	defer writeOut.Close()
	diag, writeDiag, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer diag.Close()
	defer writeDiag.Close()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := os.StartProcess(path, append([]string{spec.Path}, spec.Args...), &os.ProcAttr{
		Env: spec.Env, Dir: spec.Dir, Files: []*os.File{in, writeOut, writeDiag},
		Sys: &syscall.SysProcAttr{CreationFlags: createSuspended},
	})
	if err != nil {
		return nil, err
	}
	in.Close()
	writeOut.Close()
	writeDiag.Close()
	if err := assignAndResume(job, uint32(p.Pid)); err != nil {
		_ = p.Kill()
		_, _ = p.Wait()
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() { killGroup() })
	defer stop()
	copied := make(chan error, 3)
	go func() {
		var err error
		if spec.Stdin != nil {
			_, err = io.Copy(send, spec.Stdin)
			// 정상 종료한 작업자가 입력을 전부 읽지 않은 경우.
			if errors.Is(err, syscall.ERROR_BROKEN_PIPE) || errors.Is(err, syscall.Errno(232)) {
				err = nil
			}
		}
		send.Close()
		copied <- err
	}()
	go func() { _, err := io.Copy(stdout, out); copied <- err }()
	go func() { _, err := io.Copy(stderr, diag); copied <- err }()

	state, err := p.Wait()
	// 손자가 표준 출력을 붙들고 있어도 파이프를 기다리기 전에 끝낸다.
	closeErr := killGroup()
	for range 3 {
		err = errors.Join(err, <-copied)
	}
	if err == nil && !state.Success() {
		err = &exec.ExitError{ProcessState: state}
	}
	return state, errors.Join(err, closeErr, ctx.Err())
}
