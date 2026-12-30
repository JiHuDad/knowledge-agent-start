package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"kl/internal/model"
)

// allowedGitSubcommands는 읽기 전용 git 하위 명령 화이트리스트다.
var allowedGitSubcommands = map[string]bool{
	"rev-parse": true,
	"ls-tree":   true,
	"cat-file":  true,
}

// GitOption은 GitSource 동작을 설정한다.
type GitOption func(*GitSource)

// WithGitMaxBytes는 git 어댑터의 단일 파일 크기 상한을 지정한다.
func WithGitMaxBytes(n int64) GitOption {
	return func(g *GitSource) {
		g.maxBytes = n
	}
}

// GitSource는 로컬 git 저장소의 지정 리비전(기본 HEAD) 추적 파일을 읽기 전용으로 조회한다.
type GitSource struct {
	name     string
	repoDir  string
	revision string
	maxBytes int64

	mu      sync.Mutex
	skipped []model.Gap
}

// NewGit은 name, 로컬 저장소 경로 repoDir, 리비전(빈 문자열이면 HEAD)으로 GitSource를 생성한다.
func NewGit(name, repoDir, revision string, opts ...GitOption) (*GitSource, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: source name is empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(repoDir) == "" {
		return nil, fmt.Errorf("%w: repoDir is empty", ErrInvalidConfig)
	}
	if revision == "" {
		revision = "HEAD"
	}
	if err := validateGitRevision(revision); err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	info, err := os.Lstat(absDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: repoDir %q", ErrSymlink, repoDir)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: repoDir %q is not a directory", ErrInvalidConfig, repoDir)
	}
	gs := &GitSource{
		name:     name,
		repoDir:  absDir,
		revision: revision,
		maxBytes: DefaultMaxFileBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(gs)
		}
	}
	return gs, nil
}

// validateGitRevision은 옵션 인젝션(선행 "-")이나 제어 문자가 포함된 리비전을 차단한다.
func validateGitRevision(rev string) error {
	if rev == "" {
		return fmt.Errorf("%w: empty revision", ErrUnsafeGitArg)
	}
	if strings.HasPrefix(rev, "-") {
		return fmt.Errorf("%w: revision must not start with '-': %q", ErrUnsafeGitArg, rev)
	}
	for _, r := range rev {
		if r == '\x00' || r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return fmt.Errorf("%w: unsafe character in revision %q", ErrUnsafeGitArg, rev)
		}
	}
	return nil
}

// gitBlockedEnvVars는 지정한 repoDir 외의 저장소나 객체를 가리키도록 덮어쓸 수 있는 git 환경 변수 목록이다.
var gitBlockedEnvVars = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR":                   true,
	"GIT_REPLACE_REFS":                 true,
	"GIT_NAMESPACE":                    true,
	"GIT_GRAFT_FILE":                   true,
	"GIT_SHALLOW_FILE":                 true,
	"GIT_NO_LAZY_FETCH":                true,
	"GIT_TERMINAL_PROMPT":              true,
}

func sanitizedGitEnv() []string {
	src := os.Environ()
	env := make([]string, 0, len(src)+2)
	for _, kv := range src {
		key := kv
		if idx := strings.IndexByte(kv, '='); idx >= 0 {
			key = kv[:idx]
		}
		if gitBlockedEnvVars[strings.ToUpper(key)] {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GIT_NO_LAZY_FETCH=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	return env
}

func (s *GitSource) runGit(ctx context.Context, subcmd string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !allowedGitSubcommands[subcmd] {
		return nil, fmt.Errorf("%w: %q", ErrDisallowedGit, subcmd)
	}
	fullArgs := make([]string, 0, 4+len(args))
	fullArgs = append(fullArgs, "--no-optional-locks", "-c", "gc.auto=0", subcmd)
	fullArgs = append(fullArgs, args...)

	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = s.repoDir
	cmd.Env = sanitizedGitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", subcmd, msg)
	}
	return stdout.Bytes(), nil
}

func (s *GitSource) resolveCommit(ctx context.Context, rev string) (string, error) {
	if err := validateGitRevision(rev); err != nil {
		return "", err
	}
	out, err := s.runGit(ctx, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(string(out))
	if !isHexHash(commit) {
		return "", fmt.Errorf("git rev-parse: unexpected commit hash %q", commit)
	}
	return commit, nil
}

func isHexHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

type gitTreeEntry struct {
	mode   string
	typ    string
	object string
	path   string
}

func parseLsTreeZ(data []byte) ([]gitTreeEntry, error) {
	if len(data) == 0 {
		return nil, nil
	}
	records := bytes.Split(data, []byte{0})
	entries := make([]gitTreeEntry, 0, len(records))
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		tabIdx := bytes.IndexByte(rec, '\t')
		if tabIdx < 0 {
			return nil, fmt.Errorf("git ls-tree: malformed record %q", string(rec))
		}
		meta := strings.Fields(string(rec[:tabIdx]))
		if len(meta) != 3 {
			return nil, fmt.Errorf("git ls-tree: malformed metadata %q", string(rec[:tabIdx]))
		}
		entries = append(entries, gitTreeEntry{
			mode:   meta[0],
			typ:    meta[1],
			object: meta[2],
			path:   string(rec[tabIdx+1:]),
		})
	}
	return entries, nil
}

func isRegularGitBlob(e gitTreeEntry) bool {
	return e.typ == "blob" && (e.mode == "100644" || e.mode == "100755")
}

// List는 지정 리비전의 추적된 일반 파일 목록을 결정적 순서로 반환한다.
// 심볼릭 링크(120000), 서브모듈(160000)은 전체 목록을 실패시키지 않고 격리하며,
// 누락 목록은 Skipped()로 조회할 수 있다.
func (s *GitSource) List(ctx context.Context) ([]model.SourceRef, error) {
	refs, _, err := s.ListWithGaps(ctx)
	return refs, err
}

// Skipped는 가장 최근 List 또는 ListWithGaps 호출에서 격리된 비일반 항목 누락 목록을 반환한다.
func (s *GitSource) Skipped() []model.Gap {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.skipped) == 0 {
		return nil
	}
	out := make([]model.Gap, len(s.skipped))
	copy(out, s.skipped)
	return out
}

// ListWithGaps는 지정 리비전의 추적된 일반 파일 목록과 격리된 비일반 항목(심볼릭 링크·서브모듈)의 누락 목록을 반환한다.
func (s *GitSource) ListWithGaps(ctx context.Context) ([]model.SourceRef, []model.Gap, error) {
	commit, err := s.resolveCommit(ctx, s.revision)
	if err != nil {
		return nil, nil, err
	}
	out, err := s.runGit(ctx, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, nil, err
	}
	entries, err := parseLsTreeZ(out)
	if err != nil {
		return nil, nil, err
	}
	refs := make([]model.SourceRef, 0, len(entries))
	var gaps []model.Gap
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if e.mode == "120000" {
			gaps = append(gaps, model.Gap{
				Loc:    e.path,
				Reason: "unsupported",
				Detail: fmt.Sprintf("symlink: %s", e.path),
			})
			continue
		}
		if e.mode == "160000" {
			gaps = append(gaps, model.Gap{
				Loc:    e.path,
				Reason: "external_ref",
				Detail: fmt.Sprintf("submodule: %s", e.path),
			})
			continue
		}
		if !isRegularGitBlob(e) {
			return nil, nil, fmt.Errorf("%w: %s (mode=%s type=%s)", ErrNonRegular, e.path, e.mode, e.typ)
		}
		if _, err := ValidateRelPath(e.path); err != nil {
			return nil, nil, err
		}
		if !isHexHash(e.object) {
			return nil, nil, fmt.Errorf("git ls-tree: invalid object id %q", e.object)
		}
		blob, err := s.readBlob(ctx, e.object, e.path)
		if err != nil {
			return nil, nil, err
		}
		sum := sha256.Sum256(blob)
		refs = append(refs, model.SourceRef{
			Source:   s.name,
			Path:     e.path,
			Revision: commit,
			SHA256:   hex.EncodeToString(sum[:]),
		})
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].Path < refs[j].Path
	})
	sort.Slice(gaps, func(i, j int) bool {
		return gaps[i].Loc < gaps[j].Loc
	})
	s.mu.Lock()
	if len(gaps) == 0 {
		s.skipped = nil
	} else {
		s.skipped = make([]model.Gap, len(gaps))
		copy(s.skipped, gaps)
	}
	s.mu.Unlock()
	return refs, gaps, nil
}

func (s *GitSource) readBlob(ctx context.Context, objectID, path string) ([]byte, error) {
	if s.maxBytes > 0 {
		sizeOut, err := s.runGit(ctx, "cat-file", "-s", objectID)
		if err != nil {
			return nil, err
		}
		var size int64
		if _, err := fmt.Sscanf(strings.TrimSpace(string(sizeOut)), "%d", &size); err != nil {
			return nil, fmt.Errorf("git cat-file -s: invalid size %q", string(sizeOut))
		}
		if size > s.maxBytes {
			return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, path, size)
		}
	}
	data, err := s.runGit(ctx, "cat-file", "blob", objectID)
	if err != nil {
		return nil, err
	}
	if s.maxBytes > 0 && int64(len(data)) > s.maxBytes {
		return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, path, len(data))
	}
	return data, nil
}

// Open은 지정 커밋(ref.Revision이 비어 있으면 기본 리비전)의 일반 파일 본문을 읽기 전용으로 연다.
func (s *GitSource) Open(ctx context.Context, ref model.SourceRef) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ref.Source != "" && ref.Source != s.name {
		return nil, fmt.Errorf("%w: source mismatch %q != %q", ErrInvalidPath, ref.Source, s.name)
	}
	if _, err := ValidateRelPath(ref.Path); err != nil {
		return nil, err
	}
	rev := ref.Revision
	if rev == "" {
		rev = s.revision
	}
	commit, err := s.resolveCommit(ctx, rev)
	if err != nil {
		return nil, err
	}
	// "--"로 옵션 인젝션을 차단하고 대상 경로의 엔트리 타입을 확인한다.
	out, err := s.runGit(ctx, "ls-tree", "-z", commit, "--", ref.Path)
	if err != nil {
		return nil, err
	}
	entries, err := parseLsTreeZ(out)
	if err != nil {
		return nil, err
	}
	var matched *gitTreeEntry
	for i := range entries {
		if entries[i].path == ref.Path {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, ref.Path, commit)
	}
	if matched.mode == "120000" {
		return nil, fmt.Errorf("%w: %s", ErrSymlink, ref.Path)
	}
	if !isRegularGitBlob(*matched) {
		return nil, fmt.Errorf("%w: %s (mode=%s type=%s)", ErrNonRegular, ref.Path, matched.mode, matched.typ)
	}
	data, err := s.readBlob(ctx, matched.object, ref.Path)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
