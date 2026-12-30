//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package task

import (
	"os"
	"syscall"
)

// Lock the directory itself so no lock file is left among candidate items.
func lockDir(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
