package isolation

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWorkerPathRelativeToDir(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "가짜 실행 파일.exe")
	if err := os.WriteFile(want, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := workerPath(`.\가짜 실행 파일.exe`, dir)
	if err != nil || got != want {
		t.Fatalf("path=%q err=%v", got, err)
	}
}

func processExited(pid int) bool {
	p, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err == syscall.Errno(87) // ERROR_INVALID_PARAMETER: 이미 사라진 PID
	}
	defer syscall.CloseHandle(p)
	result, err := syscall.WaitForSingleObject(p, 0)
	return err == nil && result == syscall.WAIT_OBJECT_0
}
