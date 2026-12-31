package code

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// CtagsSplitter runs Universal Ctags on a private UTF-8 copy. The zero value
// selects C++ for callers without a source extension.
type CtagsSplitter struct {
	Extension    string
	TempDir      string // optional parent owned by the isolated worker
	IgnoreMacros []string
}

var (
	macroIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	errCtags        = errors.New("Universal Ctags(JSON) 사용 불가")
	errIndexLimit   = errors.New("ctags JSON 출력 상한(64 MiB) 초과")
)

type tag struct {
	Type                         string `json:"_type"`
	Name, Kind, Scope, Signature string
	TypeRef                      string `json:"typeref"`
	Line, End                    int
}

func (s CtagsSplitter) Split(ctx context.Context, lines []string) ([]Span, error) {
	ext := s.Extension
	if ext == "" {
		ext = ".cpp"
	}
	if !Supports("src"+ext) || filepath.Ext(ext) != ext {
		return nil, fmt.Errorf("code: 잘못된 확장자 %q", ext)
	}
	// Ctags' extension maps vary by platform and build (notably .CC and .HPP).
	language := "C++"
	if strings.EqualFold(ext, ".c") {
		language = "C"
	}
	args := []string{"--options=NONE", "--output-format=json", "--fields=+neKSZ", "--language-force=" + language}
	// Request prototypes only for headers whose sole conditional is a guard.
	// Declarations in alternative branches must remain gaps.
	guarded := strings.HasPrefix(strings.ToLower(ext), ".h") && onlyIncludeGuard(lines)
	if guarded {
		args = append(args, "--kinds-C++=+p")
	}
	if len(s.IgnoreMacros) > 0 {
		// -I also accepts file references and replacements. Validate even
		// when the splitter is called without a kl.yaml.
		for _, name := range s.IgnoreMacros {
			if !macroIdentifier.MatchString(name) {
				return nil, errors.New("code: ignore_macros에는 C 식별자만 허용됨")
			}
		}
		args = append(args, "-I", strings.Join(s.IgnoreMacros, ","))
	}
	dir, err := os.MkdirTemp(s.TempDir, "kl-ctags-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path, err := filepath.Abs(filepath.Join(dir, "src"+ext))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, "ctags", append(args, path)...)
	cmd.Env = []string{}
	cmd.Dir = dir
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", errCtags, err)
	}
	tags, parseErr := readTags(out, len(lines))
	if parseErr != nil {
		// Do not wait for an invalid producer to fill the pipe.
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if parseErr != nil {
		return nil, parseErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errCtags, err)
	}
	return splitTags(lines, tags, guarded), nil
}

// A successful empty stream means no symbols. Never use a partial index
// after malformed JSON, truncated output, or a nonzero exit.
func readTags(r io.Reader, n int) ([]tag, error) {
	input := &io.LimitedReader{R: r, N: (64 << 20) + 1}
	dec := json.NewDecoder(input)
	var tags []tag
	for {
		var t tag
		err := dec.Decode(&t)
		if input.N == 0 {
			return nil, errIndexLimit
		}
		if err == io.EOF {
			return tags, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%w: JSON 형식 오류", errCtags)
		}
		if t.Type == "ptag" {
			continue
		}
		if t.Type != "tag" || t.Name == "" || t.Kind == "" || t.Line < 1 || t.Line > n ||
			t.End != 0 && (t.End < t.Line || t.End > n) {
			return nil, fmt.Errorf("%w: 태그 형식 또는 줄 범위 오류", errCtags)
		}
		tags = append(tags, t)
	}
}

// Older JSON producers can omit end or emit zero. In either case use the
// source terminator, never a semicolon in a comment or a default argument.
func prototypeSpan(lines []string, t tag) Span {
	var lex lineLexer
	limit := t.End
	if limit == 0 {
		limit = len(lines)
	}
	depth := 0
	closed := false
	for n := t.Line; n <= limit; n++ {
		code := lex.code(lines[n-1])
		// Without end, don't borrow a semicolon from a later declaration.
		if strings.HasPrefix(code, "#") || t.End == 0 && closed && code != "" && !strings.HasPrefix(code, ";") {
			break
		}
		for i, c := range code {
			switch c {
			case '(':
				depth++
				closed = false
			case ')':
				depth--
				closed = depth == 0
			case ';':
				if depth > 0 {
					continue
				}
				if closed && i == len(code)-1 && lex.until == "" && (t.End == 0 || t.End == n) {
					return Span{Start: t.Line, End: n, Kind: "code_other",
						Headings: []string{t.Name + comma.ReplaceAllString(t.Signature, ", ")}}
				}
				return Span{Start: t.Line, End: n, Reason: "unknown_element", Detail: "원형 선언 뒤의 구문을 구분할 수 없음"}
			}
		}
	}
	return Span{Start: t.Line, End: max(t.Line, t.End), Reason: "unknown_element", Detail: "원형 선언의 끝을 확인할 수 없음"}
}
