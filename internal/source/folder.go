package source

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kl/internal/model"
)

// FolderOption은 FolderSource 동작을 설정한다.
type FolderOption func(*FolderSource)

// WithFolderMaxBytes는 폴더 어댑터의 단일 파일 크기 상한을 지정한다.
// 0 이하이면 상한을 두지 않는다.
func WithFolderMaxBytes(n int64) FolderOption {
	return func(f *FolderSource) {
		f.maxBytes = n
	}
}

// FolderSource는 로컬 디렉터리를 읽기 전용으로 열거·열기하는 Source 어댑터다.
//
// 시스템 메타 정책:
//   - 디렉터리: ".git"은 열거에서 제외한다.
//   - 파일: ".DS_Store", "Thumbs.db", "desktop.ini"는 열거에서 제외한다.
//   - 심볼릭 링크 및 비일반 파일(FIFO, 소켓, 장치 등)은 거부한다.
type FolderSource struct {
	name     string
	root     string
	maxBytes int64
}

// NewFolder는 name과 root 디렉터리로 FolderSource를 생성한다.
func NewFolder(name, root string, opts ...FolderOption) (*FolderSource, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: source name is empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: root path is empty", ErrInvalidConfig)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	info, err := os.Lstat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: root %q", ErrSymlink, root)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: root %q is not a directory", ErrInvalidConfig, root)
	}
	fs := &FolderSource{
		name:     name,
		root:     absRoot,
		maxBytes: DefaultMaxFileBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(fs)
		}
	}
	return fs, nil
}

// List는 root 아래의 모든 일반 파일을 결정적 정렬 순서로 열거한다.
func (s *FolderSource) List(ctx context.Context) ([]model.SourceRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var refs []model.SourceRef
	if err := s.walkDir(ctx, s.root, "", &refs); err != nil {
		return nil, err
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].Path < refs[j].Path
	})
	return refs, nil
}

func (s *FolderSource) walkDir(ctx context.Context, absDir, relDir string, refs *[]model.SourceRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		fullPath := filepath.Join(absDir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s", ErrSymlink, joinSlash(relDir, name))
		}
		if info.IsDir() {
			if isIgnoredMetaDir(name) {
				continue
			}
			if err := s.walkDir(ctx, fullPath, joinSlash(relDir, name), refs); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %s", ErrNonRegular, joinSlash(relDir, name))
		}
		if isIgnoredMetaFile(name) {
			continue
		}
		relPath := joinSlash(relDir, name)
		if _, err := ValidateRelPath(relPath); err != nil {
			return err
		}
		if s.maxBytes > 0 && info.Size() > s.maxBytes {
			return fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, relPath, info.Size())
		}
		sum, err := hashFile(ctx, fullPath, s.maxBytes)
		if err != nil {
			return err
		}
		*refs = append(*refs, model.SourceRef{
			Source:   s.name,
			Path:     relPath,
			Revision: info.ModTime().UTC().Format(time.RFC3339Nano),
			SHA256:   sum,
		})
	}
	return nil
}

// Open은 ref가 가리키는 파일을 읽기 전용으로 연다.
// 경로 이탈, 심볼릭 링크, 비일반 파일은 모두 거부한다.
func (s *FolderSource) Open(ctx context.Context, ref model.SourceRef) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ref.Source != "" && ref.Source != s.name {
		return nil, fmt.Errorf("%w: source mismatch %q != %q", ErrInvalidPath, ref.Source, s.name)
	}
	fullPath, info, err := resolveSafeFile(s.root, ref.Path)
	if err != nil {
		return nil, err
	}
	if s.maxBytes > 0 && info.Size() > s.maxBytes {
		return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, ref.Path, info.Size())
	}
	return os.Open(fullPath)
}

func joinSlash(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}
