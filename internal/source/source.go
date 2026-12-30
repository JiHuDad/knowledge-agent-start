// Package source는 폴더, 로컬 git 저장소, Defect·현장 이슈 CSV를
// 동일한 읽기 전용 인터페이스로 열거하고 여는 어댑터를 제공한다.
package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"kl/internal/model"
)

// DefaultMaxFileBytes는 단일 원본 파일의 기본 크기 상한(30 MiB)이다.
const DefaultMaxFileBytes int64 = 30 * 1024 * 1024

// Source는 원본 목록 조회와 읽기 전용 열기를 추상화한다.
type Source interface {
	List(ctx context.Context) ([]model.SourceRef, error)
	Open(ctx context.Context, ref model.SourceRef) (io.ReadCloser, error)
}

var (
	ErrInvalidConfig = errors.New("source: invalid configuration")
	ErrInvalidPath   = errors.New("source: invalid path")
	ErrSymlink       = errors.New("source: symbolic link not allowed")
	ErrNonRegular    = errors.New("source: non-regular file not allowed")
	ErrLimitExceeded = errors.New("source: file size limit exceeded")
	ErrNotFound      = errors.New("source: file not found")
	ErrUnsafeGitArg  = errors.New("source: unsafe git argument")
	ErrDisallowedGit = errors.New("source: disallowed git subcommand")
	ErrHashMismatch  = errors.New("source: sha256 mismatch")
)

// ValidateRelPath는 SourceRef.Path가 "/" 구분자를 사용하는 안전한 상대 경로인지 검사한다.
// 빈 경로, NUL 바이트, 백슬래시, 절대 경로, Windows 드라이브 경로, ".", ".." 세그먼트를 거부한다.
func ValidateRelPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if strings.ContainsRune(p, '\x00') {
		return "", fmt.Errorf("%w: NUL byte in path", ErrInvalidPath)
	}
	if strings.ContainsRune(p, '\\') {
		return "", fmt.Errorf("%w: backslash not allowed in %q", ErrInvalidPath, p)
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return "", fmt.Errorf("%w: leading or trailing slash in %q", ErrInvalidPath, p)
	}
	if hasWindowsDrivePrefix(p) {
		return "", fmt.Errorf("%w: windows drive prefix in %q", ErrInvalidPath, p)
	}
	parts := strings.Split(p, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: unsafe segment %q in %q", ErrInvalidPath, seg, p)
		}
	}
	return p, nil
}

func hasWindowsDrivePrefix(p string) bool {
	if len(p) < 2 {
		return false
	}
	c := p[0]
	return ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) && p[1] == ':'
}

// isIgnoredMetaDir는 열거에서 제외하는 시스템 메타 디렉터리 이름이다.
func isIgnoredMetaDir(name string) bool {
	return name == ".git"
}

// isIgnoredMetaFile은 열거에서 제외하는 OS 시스템 메타 파일 이름이다.
func isIgnoredMetaFile(name string) bool {
	switch name {
	case ".DS_Store", "Thumbs.db", "desktop.ini":
		return true
	default:
		return false
	}
}

// resolveSafeFile은 root 아래의 검증된 상대 경로 rel에 대해
// 중간 경로와 대상 파일 전체에 심볼릭 링크가 없고 대상이 일반 파일인지 Lstat으로 확인한다.
func resolveSafeFile(root, rel string) (string, os.FileInfo, error) {
	if _, err := ValidateRelPath(rel); err != nil {
		return "", nil, err
	}
	parts := strings.Split(rel, "/")
	cur := root
	for i, seg := range parts {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", nil, fmt.Errorf("%w: %s", ErrNotFound, rel)
			}
			return "", nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", nil, fmt.Errorf("%w: %s", ErrSymlink, rel)
		}
		isLast := i == len(parts)-1
		if !isLast {
			if !info.IsDir() {
				return "", nil, fmt.Errorf("%w: %s is not a directory", ErrInvalidPath, seg)
			}
		} else {
			if !info.Mode().IsRegular() {
				return "", nil, fmt.Errorf("%w: %s", ErrNonRegular, rel)
			}
			return cur, info, nil
		}
	}
	return "", nil, fmt.Errorf("%w: %s", ErrInvalidPath, rel)
}

func hashFile(ctx context.Context, path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum, _, err := hashReader(ctx, f, maxBytes)
	return sum, err
}

func hashReader(ctx context.Context, r io.Reader, maxBytes int64) (string, int64, error) {
	h := sha256.New()
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", total, err
		}
		n, err := r.Read(buf)
		if n > 0 {
			total += int64(n)
			if maxBytes > 0 && total > maxBytes {
				return "", total, fmt.Errorf("%w: exceeds %d bytes", ErrLimitExceeded, maxBytes)
			}
			_, _ = h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", total, err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}
