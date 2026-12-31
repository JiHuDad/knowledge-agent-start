// Package code reads C/C++ source without executing a preprocessor or compiler.
package code

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/korean"

	"kl/internal/ingest"
	"kl/internal/model"
)

// Span identifies whole lines (1-based, inclusive). A splitter supplies either
// Kind and Headings, or a gap Reason and Detail. Only Reader copies source text.
type Span struct {
	Start, End     int
	Kind           string
	Headings       []string
	Reason, Detail string
}

// Splitter receives decoded, LF-normalized lines in source order. An adapter
// for an external symbol index can return ranges without rewriting source text.
type Splitter interface {
	Split(ctx context.Context, lines []string) ([]Span, error)
}

type Reader struct {
	MaxBytes     int64
	Splitter     Splitter // nil uses CtagsSplitter
	TempDir      string   // for the default CtagsSplitter
	IgnoreMacros []string
}

func Supports(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp":
		return true
	}
	return false
}

func (r Reader) Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc := model.Document{Ref: ref, Status: "ok", Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
	stop := func(status, reason, detail string) (model.Document, error) {
		doc.Status = status
		doc.Gaps = []model.Gap{{Loc: "document", Reason: reason, Detail: detail}}
		return doc, nil
	}
	if err := ctx.Err(); err != nil {
		return doc, err
	}
	ext := filepath.Ext(ref.Path)
	if ext == "" {
		ext = filepath.Ext(path)
	}
	if ext != "" && !Supports("src"+ext) {
		return stop("unsupported", "unsupported", "지원하지 않는 코드 확장자")
	}
	limit := r.MaxBytes
	if limit <= 0 {
		limit = 30 << 20
	}
	data, err := ingest.ReadFile(path, limit)
	switch {
	case errors.Is(err, ingest.ErrTooLarge):
		return stop("rejected", "limit", err.Error())
	case errors.Is(err, ingest.ErrNotPlain):
		return stop("rejected", "unsupported", err.Error())
	case err != nil:
		return doc, err
	}
	src, ok := decode(data)
	if !ok {
		return stop("failed", "corrupt", "NUL 또는 잘못된 UTF-8/CP949 바이트")
	}
	if strings.TrimSpace(src) == "" {
		return stop("partial", "empty", "읽을 코드가 없음")
	}
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	splitter := r.Splitter
	if splitter == nil {
		splitter = CtagsSplitter{Extension: ext, TempDir: r.TempDir, IgnoreMacros: r.IgnoreMacros}
	}
	spans, err := splitter.Split(ctx, lines)
	switch {
	case errors.Is(err, errCtags):
		return stop("unsupported", "unsupported", err.Error())
	case errors.Is(err, errIndexLimit):
		return stop("rejected", "limit", err.Error())
	case err != nil:
		return doc, err
	}
	if err := assemble(&doc, lines, spans); err != nil {
		return model.Document{Ref: ref}, err
	}
	return doc, ctx.Err()
}

func decode(data []byte) (string, bool) {
	if bytes.IndexByte(data, 0) >= 0 {
		return "", false
	}
	// Strip exactly one leading BOM, only on the valid UTF-8 path.
	if utf8.Valid(data) {
		return strings.TrimPrefix(string(data), "\uFEFF"), true
	}
	// The CP949 decoder substitutes U+FFFD even on a successful return.
	decoded, err := korean.EUCKR.NewDecoder().Bytes(data)
	return string(decoded), err == nil && !bytes.ContainsRune(decoded, utf8.RuneError)
}

func loc(start, end int) string { return fmt.Sprintf("L%d-L%d", start, end) }

var (
	include     = regexp.MustCompile(`^#\s*include\b`)
	macroLine   = regexp.MustCompile(`^(#|[A-Z_][A-Z_0-9]*\s*(\(|$))`)
	conditional = regexp.MustCompile(`^#\s*(if|ifdef|ifndef|elif|else|endif)\b`)
	guardStart  = regexp.MustCompile(`^#\s*ifndef\s+([A-Za-z_][A-Za-z_0-9]*)$`)
	guardDefine = regexp.MustCompile(`^#\s*define\s+([A-Za-z_][A-Za-z_0-9]*)\b`)
	guardEnd    = regexp.MustCompile(`^#\s*endif$`)
)

func onlyIncludeGuard(lines []string) bool {
	var name string
	defined, closed := false, false
	var lex lineLexer
	for _, line := range lines {
		text := lex.code(line)
		if text == "" {
			continue
		}
		switch {
		case closed:
			return false
		case name == "":
			m := guardStart.FindStringSubmatch(text)
			if m == nil {
				return false
			}
			name = m[1]
		case !defined:
			m := guardDefine.FindStringSubmatch(text)
			if m == nil || m[1] != name {
				return false
			}
			defined = true
		case conditional.MatchString(text):
			if !guardEnd.MatchString(text) {
				return false
			}
			closed = true
		}
	}
	return closed
}

// Only inspect lines outside indexed bodies. A comment or blank line inside
// a type or function already belongs to that block, verbatim.
func classifyLines(lines []string) []string {
	reasons := make([]string, len(lines))
	for i := 0; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		switch {
		case text == "":
			reasons[i] = "blank_line"
		case include.MatchString(text):
			reasons[i] = "include"
		case strings.HasPrefix(text, "//"):
			reasons[i] = "comment"
		case strings.HasPrefix(text, "/*"):
			for strings.HasPrefix(text, "/*") {
				text = text[2:]
				start := i
				for {
					_, rest, closed := strings.Cut(text, "*/")
					if closed {
						text = strings.TrimSpace(rest)
						break
					}
					i++
					if i == len(lines) {
						// An unterminated comment remains a gap.
						return reasons
					}
					text = lines[i]
				}
				for j := start; j < i; j++ {
					if strings.TrimSpace(lines[j]) == "" {
						reasons[j] = "blank_line"
					} else {
						reasons[j] = "comment"
					}
				}
			}
			if text == "" || strings.HasPrefix(text, "//") {
				reasons[i] = "comment"
			}
		}
	}
	return reasons
}

// Every directive in a group shares its final validity and extent. Pair
// across the entire file, including lines claimed by the symbol index.
type branchGroup struct {
	first, last     int
	valid, seenElse bool
}

type branches map[int]*branchGroup

func indexBranches(lines []string) branches {
	groups := make(branches)
	var stack []*branchGroup
	var lex lineLexer
	for i, line := range lines {
		code := lex.code(line)
		if !strings.HasPrefix(code, "#") {
			continue
		}
		m := conditional.FindStringSubmatch(code)
		if m == nil {
			continue
		}
		n := i + 1
		arg := strings.TrimSpace(code[len(m[0]):])
		var group *branchGroup
		switch m[1] {
		case "if", "ifdef", "ifndef":
			valid := arg != ""
			if m[1] != "if" {
				valid = macroIdentifier.MatchString(arg)
			}
			group = &branchGroup{first: n, valid: valid}
			stack = append(stack, group)
		default:
			if len(stack) == 0 {
				groups[n] = &branchGroup{first: n, last: n}
				continue
			}
			group = stack[len(stack)-1]
			switch m[1] {
			case "elif":
				group.valid = group.valid && !group.seenElse && arg != ""
			case "else":
				group.valid = group.valid && !group.seenElse && arg == ""
				group.seenElse = true
			case "endif":
				group.valid = group.valid && arg == ""
				stack = stack[:len(stack)-1]
			}
		}
		group.valid = group.valid && lex.until == ""
		group.last = n
		groups[n] = group
	}
	for _, group := range stack {
		group.valid = false
	}
	return groups
}

func (groups branches) appendDirective(doc *model.Document, line int, text string) {
	if !groups[line].valid {
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: loc(line, line), Reason: "macro", Detail: "조건부 지시문의 문법 또는 짝이 올바르지 않음"})
		return
	}
	doc.Blocks = append(doc.Blocks, model.Block{Loc: loc(line, line), Kind: "code_other", Text: text})
}

// An ambiguous macro span can cross branch boundaries. Keep the splitter's
// explanation for each remaining range without claiming the directives.
func (groups branches) appendSplitGap(doc *model.Document, lines []string, s Span) {
	if s.Reason == "macro" || len(groups) == 0 {
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: loc(s.Start, s.End), Reason: s.Reason, Detail: s.Detail})
		return
	}
	start := s.Start
	for line := s.Start; line <= s.End; line++ {
		if groups[line] == nil {
			continue
		}
		if start < line {
			doc.Gaps = append(doc.Gaps, model.Gap{Loc: loc(start, line-1), Reason: s.Reason, Detail: s.Detail})
		}
		groups.appendDirective(doc, line, lines[line-1])
		start = line + 1
	}
	if start <= s.End {
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: loc(start, s.End), Reason: s.Reason, Detail: s.Detail})
	}
}

// Account for the interval before the next span. Return the number of
// contiguous leading comment lines to include in that span.
func (groups branches) uncovered(doc *model.Document, lines []string, first int, nextKind string) int {
	kinds := classifyLines(lines)
	for i := range kinds {
		if groups[first+i] != nil {
			kinds[i] = "conditional"
		}
	}
	end := len(lines)
	switch nextKind {
	case "code_function", "code_type", "code_const", "code_macro":
		for end > 0 && kinds[end-1] == "comment" {
			end--
		}
	}
	for i := 0; i < end; {
		switch kinds[i] {
		case "conditional":
			groups.appendDirective(doc, first+i, lines[i])
			i++
			continue
		case "comment":
			start := i
			for i < end && kinds[i] == "comment" {
				i++
			}
			doc.Blocks = append(doc.Blocks, model.Block{Loc: loc(first+start, first+i-1),
				Kind: "code_comment", Text: strings.Join(lines[start:i], "\n")})
			continue
		case "blank_line", "include":
			doc.Ignored[kinds[i]]++
			i++
			continue
		}
		start := i
		reason := "unknown_element"
		for i < end && kinds[i] == "" {
			if macroLine.MatchString(strings.TrimSpace(lines[i])) {
				reason = "macro"
			}
			i++
		}
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: loc(first+start, first+i-1), Reason: reason, Detail: "분할기가 분류하지 않은 줄"})
	}
	return len(lines) - end
}

func assemble(doc *model.Document, lines []string, spans []Span) error {
	next := 1
	for _, s := range spans {
		if s.Start < next || s.End < s.Start || s.End > len(lines) || (s.Kind == "") == (s.Reason == "") {
			return fmt.Errorf("code: 잘못된 분할 결과 %s", loc(s.Start, s.End))
		}
		next = s.End + 1
	}
	groups := indexBranches(lines)
	next = 1
	for _, s := range groups.resolve(spans) {
		s.Start -= groups.uncovered(doc, lines[next-1:s.Start-1], next, s.Kind)
		if s.Reason != "" {
			groups.appendSplitGap(doc, lines, s)
		} else {
			doc.Blocks = append(doc.Blocks, model.Block{Loc: loc(s.Start, s.End), Kind: s.Kind, Headings: s.Headings, Text: strings.Join(lines[s.Start-1:s.End], "\n")})
		}
		next = s.End + 1
	}
	groups.uncovered(doc, lines[next-1:], next, "")
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	return nil
}
