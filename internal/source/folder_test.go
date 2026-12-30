package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"kl/internal/model"
)

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestFolderSource_ListOpenAndMetaPolicy(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "b.txt"), []byte("beta"))
	mustWriteFile(t, filepath.Join(root, "하위 폴더", "펌프 문서.txt"), []byte("펌프 본문"))
	mustWriteFile(t, filepath.Join(root, "a", "1.md"), []byte("# title\n"))
	// 시스템 메타 파일/디렉터리
	mustWriteFile(t, filepath.Join(root, ".DS_Store"), []byte("ds"))
	mustWriteFile(t, filepath.Join(root, "a", "Thumbs.db"), []byte("thumbs"))
	mustWriteFile(t, filepath.Join(root, "desktop.ini"), []byte("ini"))
	mustWriteFile(t, filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"))

	src, err := NewFolder("docs", root)
	if err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	var _ Source = src

	ctx := context.Background()
	refs, err := src.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	wantPaths := []string{
		"a/1.md",
		"b.txt",
		"하위 폴더/펌프 문서.txt",
	}
	if len(refs) != len(wantPaths) {
		t.Fatalf("got %d refs, want %d: %+v", len(refs), len(wantPaths), refs)
	}
	for i, want := range wantPaths {
		ref := refs[i]
		if ref.Source != "docs" {
			t.Errorf("ref[%d].Source = %q, want docs", i, ref.Source)
		}
		if ref.Path != want {
			t.Errorf("ref[%d].Path = %q, want %q", i, ref.Path, want)
		}
		if ref.Revision == "" {
			t.Errorf("ref[%d].Revision is empty", i)
		}
		if len(ref.SHA256) != 64 {
			t.Errorf("ref[%d].SHA256 len = %d, want 64", i, len(ref.SHA256))
		}
	}

	// Open 및 내용·SHA256 일치 확인
	rc, err := src.Open(ctx, refs[2])
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "펌프 본문" {
		t.Fatalf("content = %q, want 펌프 본문", string(got))
	}
	if sha256Hex(got) != refs[2].SHA256 {
		t.Fatalf("sha256 mismatch: %s != %s", sha256Hex(got), refs[2].SHA256)
	}
}

func TestFolderSource_RejectsSymlinkAndTraversal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	mustWriteFile(t, outside, []byte("secret"))
	mustWriteFile(t, filepath.Join(root, "ok.txt"), []byte("ok"))

	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	src, err := NewFolder("docs", root)
	if err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	ctx := context.Background()

	if _, err := src.List(ctx); !errors.Is(err, ErrSymlink) {
		t.Fatalf("List with symlink err = %v, want ErrSymlink", err)
	}
	if _, err := src.Open(ctx, model.SourceRef{Source: "docs", Path: "link.txt"}); !errors.Is(err, ErrSymlink) {
		t.Fatalf("Open symlink err = %v, want ErrSymlink", err)
	}

	badPaths := []string{
		"",
		"../secret.txt",
		"a/../../secret.txt",
		"/etc/passwd",
		"C:/Windows/win.ini",
		`C:\Windows\win.ini`,
		`a\b.txt`,
		"./ok.txt",
		"a//b.txt",
		"ok.txt\x00",
	}
	for _, p := range badPaths {
		if _, err := src.Open(ctx, model.SourceRef{Source: "docs", Path: p}); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("Open(%q) err = %v, want ErrInvalidPath", p, err)
		}
	}
}

func TestFolderSource_ContextCancelAndLimit(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "big.txt"), []byte("0123456789"))

	src, err := NewFolder("docs", root, WithFolderMaxBytes(5))
	if err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	if _, err := src.List(context.Background()); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("List limit err = %v, want ErrLimitExceeded", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("List canceled err = %v, want context.Canceled", err)
	}
	if _, err := src.Open(ctx, model.SourceRef{Source: "docs", Path: "big.txt"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open canceled err = %v, want context.Canceled", err)
	}
}

func TestFolderSource_SamplesWiki(t *testing.T) {
	sampleDir := filepath.Join("..", "..", "samples", "a", "wiki")
	if _, err := os.Stat(sampleDir); err != nil {
		t.Skipf("samples/a/wiki not present: %v", err)
	}
	src, err := NewFolder("wiki", sampleDir)
	if err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	refs, err := src.List(context.Background())
	if err != nil {
		t.Fatalf("List samples/a/wiki: %v", err)
	}
	if len(refs) == 0 {
		t.Fatalf("expected non-empty refs from samples/a/wiki")
	}
	rc, err := src.Open(context.Background(), refs[0])
	if err != nil {
		t.Fatalf("Open first sample: %v", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if sha256Hex(data) != refs[0].SHA256 {
		t.Fatalf("sample sha256 mismatch")
	}
}
