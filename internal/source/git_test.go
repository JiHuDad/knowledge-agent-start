package source

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"kl/internal/model"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test Committer",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestGitSource_CommitsRevisionsKoreanAndSymlink(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init")

	// 1차 커밋: 일반 파일 + 한글/공백 파일명
	mustWriteFile(t, filepath.Join(repo, "src", "main.go"), []byte("package main\n// v1\n"))
	mustWriteFile(t, filepath.Join(repo, "문서 모음", "펌프 제어.md"), []byte("버전 1\n"))
	runGitTestCmd(t, repo, "add", ".")
	runGitTestCmd(t, repo, "commit", "-m", "commit 1")
	commit1 := runGitTestCmd(t, repo, "rev-parse", "HEAD")

	// 2차 커밋: 파일 수정 + 심볼릭 링크 추가
	mustWriteFile(t, filepath.Join(repo, "src", "main.go"), []byte("package main\n// v2\n"))
	if runtime.GOOS != "windows" {
		if err := os.Symlink("src/main.go", filepath.Join(repo, "link_to_main")); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	runGitTestCmd(t, repo, "add", ".")
	runGitTestCmd(t, repo, "commit", "-m", "commit 2")
	commit2 := runGitTestCmd(t, repo, "rev-parse", "HEAD")

	ctx := context.Background()

	// HEAD(commit2) 조회: 심볼릭 링크가 있어도 일반 파일은 반환하고 심볼릭 링크만 누락으로 격리한다 (N11)
	gsHead, err := NewGit("code", repo, "")
	if err != nil {
		t.Fatalf("NewGit HEAD: %v", err)
	}
	var _ Source = gsHead

	if runtime.GOOS != "windows" {
		refsHead, err := gsHead.List(ctx)
		if err != nil {
			t.Fatalf("List HEAD with symlink err = %v, want nil", err)
		}
		if len(refsHead) != 2 {
			t.Fatalf("List HEAD refs = %d, want 2: %+v", len(refsHead), refsHead)
		}
		skipped := gsHead.Skipped()
		if len(skipped) != 1 || skipped[0].Loc != "link_to_main" || skipped[0].Reason != "unsupported" {
			t.Fatalf("Skipped() = %+v, want 1 unsupported gap for link_to_main", skipped)
		}
		// 심볼릭 링크 Open 거부 확인
		if _, err := gsHead.Open(ctx, model.SourceRef{Source: "code", Path: "link_to_main"}); !errors.Is(err, ErrSymlink) {
			t.Fatalf("Open git symlink err = %v, want ErrSymlink", err)
		}
	}

	// HEAD의 일반 파일 Open 확인
	rc2, err := gsHead.Open(ctx, model.SourceRef{Source: "code", Path: "src/main.go", Revision: commit2})
	if err != nil {
		t.Fatalf("Open HEAD main.go: %v", err)
	}
	b2, _ := io.ReadAll(rc2)
	rc2.Close()
	if string(b2) != "package main\n// v2\n" {
		t.Fatalf("HEAD main.go = %q", string(b2))
	}

	// 과거 리비전(commit1, 일반 파일만 존재) 조회
	gsOld, err := NewGit("code", repo, commit1)
	if err != nil {
		t.Fatalf("NewGit commit1: %v", err)
	}
	refsOld, err := gsOld.List(ctx)
	if err != nil {
		t.Fatalf("List commit1: %v", err)
	}
	if len(refsOld) != 2 {
		t.Fatalf("commit1 refs = %d, want 2: %+v", len(refsOld), refsOld)
	}
	if refsOld[0].Path != "src/main.go" || refsOld[1].Path != "문서 모음/펌프 제어.md" {
		t.Fatalf("unexpected paths: %+v", refsOld)
	}
	for _, r := range refsOld {
		if r.Source != "code" || r.Revision != commit1 || len(r.SHA256) != 64 {
			t.Errorf("invalid SourceRef: %+v", r)
		}
	}
	rc1, err := gsOld.Open(ctx, refsOld[0])
	if err != nil {
		t.Fatalf("Open commit1 main.go: %v", err)
	}
	b1, _ := io.ReadAll(rc1)
	rc1.Close()
	if string(b1) != "package main\n// v1\n" {
		t.Fatalf("commit1 main.go = %q", string(b1))
	}
	if sha256Hex(b1) != refsOld[0].SHA256 {
		t.Fatalf("commit1 sha256 mismatch")
	}
}

func TestGitSource_SecurityAndInjectionBlocking(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init")
	mustWriteFile(t, filepath.Join(repo, "a.txt"), []byte("hello"))
	runGitTestCmd(t, repo, "add", ".")
	runGitTestCmd(t, repo, "commit", "-m", "init")

	// 옵션 인젝션 리비전 차단
	for _, badRev := range []string{"--all", "-c", "--upload-pack=evil", "HEAD\n--all", "HEAD --all"} {
		if _, err := NewGit("code", repo, badRev); !errors.Is(err, ErrUnsafeGitArg) {
			t.Errorf("NewGit(%q) err = %v, want ErrUnsafeGitArg", badRev, err)
		}
	}

	gs, err := NewGit("code", repo, "HEAD")
	if err != nil {
		t.Fatalf("NewGit: %v", err)
	}
	ctx := context.Background()

	// 화이트리스트 외 쓰기/원격 명령 차단
	for _, badCmd := range []string{"push", "fetch", "pull", "clone", "commit", "checkout", "reset", "clean"} {
		if _, err := gs.runGit(ctx, badCmd); !errors.Is(err, ErrDisallowedGit) {
			t.Errorf("runGit(%q) err = %v, want ErrDisallowedGit", badCmd, err)
		}
	}

	// 경로 이탈 및 Windows 경로 차단
	for _, badPath := range []string{"../a.txt", "/etc/passwd", "C:/a.txt", `a\b.txt`} {
		if _, err := gs.Open(ctx, model.SourceRef{Source: "code", Path: badPath}); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("Open(%q) err = %v, want ErrInvalidPath", badPath, err)
		}
	}

	// 컨텍스트 취소
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := gs.List(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("List canceled err = %v, want context.Canceled", err)
	}
}

func TestGitSource_SubmoduleIsolatedInList(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	sub := t.TempDir()
	runGitTestCmd(t, sub, "init")
	mustWriteFile(t, filepath.Join(sub, "sub.txt"), []byte("sub\n"))
	runGitTestCmd(t, sub, "add", ".")
	runGitTestCmd(t, sub, "commit", "-m", "sub init")
	subCommit := runGitTestCmd(t, sub, "rev-parse", "HEAD")

	repo := t.TempDir()
	runGitTestCmd(t, repo, "init")
	mustWriteFile(t, filepath.Join(repo, "ok.txt"), []byte("ok\n"))
	runGitTestCmd(t, repo, "add", "ok.txt")
	// gitlink(160000) 엔트리를 인덱스에 직접 추가해 서브모듈 재현
	runGitTestCmd(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+subCommit+",vendor_sub")
	runGitTestCmd(t, repo, "commit", "-m", "add submodule")

	gs, err := NewGit("code", repo, "")
	if err != nil {
		t.Fatalf("NewGit: %v", err)
	}
	ctx := context.Background()
	refs, err := gs.List(ctx)
	if err != nil {
		t.Fatalf("List with submodule err = %v, want nil", err)
	}
	if len(refs) != 1 || refs[0].Path != "ok.txt" {
		t.Fatalf("refs = %+v, want [ok.txt]", refs)
	}
	skipped := gs.Skipped()
	if len(skipped) != 1 || skipped[0].Loc != "vendor_sub" || skipped[0].Reason != "external_ref" || skipped[0].Detail != "submodule: vendor_sub" {
		t.Fatalf("Skipped() = %+v, want external_ref for vendor_sub", skipped)
	}
	if _, err := gs.Open(ctx, model.SourceRef{Source: "code", Path: "vendor_sub"}); !errors.Is(err, ErrNonRegular) {
		t.Fatalf("Open submodule err = %v, want ErrNonRegular", err)
	}
}

func TestGitSource_ListWithGapsMixedAndOnlySymlink(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink test skipped on windows")
	}

	// 서브모듈용 커밋 준비
	sub := t.TempDir()
	runGitTestCmd(t, sub, "init")
	mustWriteFile(t, filepath.Join(sub, "s.txt"), []byte("sub\n"))
	runGitTestCmd(t, sub, "add", ".")
	runGitTestCmd(t, sub, "commit", "-m", "sub init")
	subCommit := runGitTestCmd(t, sub, "rev-parse", "HEAD")

	// 케이스 5: 일반 파일(a.txt, b.txt) + 심볼릭 링크(link) + 서브모듈(sub) 혼합
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init")
	mustWriteFile(t, filepath.Join(repo, "a.txt"), []byte("a\n"))
	mustWriteFile(t, filepath.Join(repo, "b.txt"), []byte("b\n"))
	if err := os.Symlink("a.txt", filepath.Join(repo, "link")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	runGitTestCmd(t, repo, "add", "a.txt", "b.txt", "link")
	runGitTestCmd(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+subCommit+",sub")
	runGitTestCmd(t, repo, "commit", "-m", "mixed")

	gs, err := NewGit("code", repo, "")
	if err != nil {
		t.Fatalf("NewGit mixed: %v", err)
	}
	ctx := context.Background()
	refs, gaps, err := gs.ListWithGaps(ctx)
	if err != nil {
		t.Fatalf("ListWithGaps mixed err = %v, want nil", err)
	}
	if len(refs) != 2 || refs[0].Path != "a.txt" || refs[1].Path != "b.txt" {
		t.Fatalf("mixed refs = %+v, want [a.txt, b.txt]", refs)
	}
	if len(gaps) != 2 {
		t.Fatalf("mixed gaps = %+v, want 2", gaps)
	}
	if gaps[0].Loc != "link" || gaps[0].Reason != "unsupported" || gaps[0].Detail != "symlink: link" {
		t.Errorf("gaps[0] = %+v", gaps[0])
	}
	if gaps[1].Loc != "sub" || gaps[1].Reason != "external_ref" || gaps[1].Detail != "submodule: sub" {
		t.Errorf("gaps[1] = %+v", gaps[1])
	}
	if _, err := gs.Open(ctx, model.SourceRef{Source: "code", Path: "link"}); !errors.Is(err, ErrSymlink) {
		t.Fatalf("Open(link) err = %v, want ErrSymlink", err)
	}
	if _, err := gs.Open(ctx, model.SourceRef{Source: "code", Path: "sub"}); !errors.Is(err, ErrNonRegular) {
		t.Fatalf("Open(sub) err = %v, want ErrNonRegular", err)
	}

	// 케이스 6: 심볼릭 링크(only-link)만 존재
	onlyLinkRepo := t.TempDir()
	runGitTestCmd(t, onlyLinkRepo, "init")
	if err := os.Symlink("nonexistent", filepath.Join(onlyLinkRepo, "only-link")); err != nil {
		t.Fatalf("Symlink only-link: %v", err)
	}
	runGitTestCmd(t, onlyLinkRepo, "add", "only-link")
	runGitTestCmd(t, onlyLinkRepo, "commit", "-m", "only symlink")

	gsOnly, err := NewGit("code", onlyLinkRepo, "")
	if err != nil {
		t.Fatalf("NewGit only-link: %v", err)
	}
	refsOnly, gapsOnly, err := gsOnly.ListWithGaps(ctx)
	if err != nil {
		t.Fatalf("ListWithGaps only-link err = %v, want nil", err)
	}
	if len(refsOnly) != 0 {
		t.Fatalf("only-link refs = %+v, want 0", refsOnly)
	}
	if len(gapsOnly) != 1 || gapsOnly[0].Loc != "only-link" || gapsOnly[0].Reason != "unsupported" || gapsOnly[0].Detail != "symlink: only-link" {
		t.Fatalf("only-link gaps = %+v, want 1 unsupported gap for only-link", gapsOnly)
	}
}

func TestGitSource_PartialCloneNoLazyFetch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	origin := t.TempDir()
	runGitTestCmd(t, origin, "init")
	runGitTestCmd(t, origin, "config", "uploadpack.allowFilter", "true")
	mustWriteFile(t, filepath.Join(origin, "a.txt"), []byte("hello partial clone\n"))
	runGitTestCmd(t, origin, "add", ".")
	runGitTestCmd(t, origin, "commit", "-m", "init")

	cloneParent := t.TempDir()
	cloneDir := filepath.Join(cloneParent, "partial")
	runGitTestCmd(t, cloneParent, "clone", "--no-checkout", "--filter=blob:none", "file://"+filepath.ToSlash(origin), cloneDir)

	missingBefore := runGitTestCmd(t, cloneDir, "rev-list", "--objects", "--all", "--missing=print")
	if !strings.Contains(missingBefore, "?") {
		t.Skip("git partial clone did not omit blob objects in this environment")
	}

	gs, err := NewGit("c", cloneDir, "")
	if err != nil {
		t.Fatalf("NewGit: %v", err)
	}
	if _, err := gs.List(context.Background()); err == nil {
		t.Fatalf("List on partial clone succeeded, want error without lazy fetch")
	}

	missingAfter := runGitTestCmd(t, cloneDir, "rev-list", "--objects", "--all", "--missing=print")
	if missingAfter != missingBefore {
		t.Fatalf("partial clone objects changed after List:\nbefore:\n%s\nafter:\n%s", missingBefore, missingAfter)
	}
}

func TestGitSource_IgnoresInheritedGitDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	repoA := t.TempDir()
	runGitTestCmd(t, repoA, "init")
	mustWriteFile(t, filepath.Join(repoA, "a.txt"), []byte("from A\n"))
	runGitTestCmd(t, repoA, "add", ".")
	runGitTestCmd(t, repoA, "commit", "-m", "A")

	repoB := t.TempDir()
	runGitTestCmd(t, repoB, "init")
	mustWriteFile(t, filepath.Join(repoB, "b.txt"), []byte("from B\n"))
	runGitTestCmd(t, repoB, "add", ".")
	runGitTestCmd(t, repoB, "commit", "-m", "B")

	t.Setenv("GIT_DIR", filepath.Join(repoB, ".git"))
	t.Setenv("GIT_WORK_TREE", repoB)

	gs, err := NewGit("c", repoA, "")
	if err != nil {
		t.Fatalf("NewGit: %v", err)
	}
	refs, err := gs.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 || refs[0].Path != "a.txt" {
		t.Fatalf("List returned %+v, want only a.txt from repoA", refs)
	}
}
