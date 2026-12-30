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
	conditional = regexp.MustCompile(`^#\s*(if|ifdef|ifndef|endif)\b`)
)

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

// Comments between paired directives in an unindexed interval belong
// to the macro gap. Blank lines and includes retain their own accounting.
func keepConditionalComments(lines, kinds []string) {
	depth, start := 0, 0
	for i, kind := range kinds {
		if kind != "" {
			continue
		}
		match := conditional.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if match == nil {
			continue
		}
		if match[1] != "endif" {
			if depth == 0 {
				start = i
			}
			depth++
		} else if depth > 0 {
			depth--
			if depth == 0 {
				for j := start; j < i; j++ {
					if kinds[j] == "comment" {
						kinds[j] = "macro"
					}
				}
			}
		}
	}
}

// Account for the interval before the next span. Return the number of
// contiguous leading comment lines to include in that span.
func uncovered(doc *model.Document, lines []string, first int, nextKind string) int {
	kinds := classifyLines(lines)
	keepConditionalComments(lines, kinds)
	end := len(lines)
	switch nextKind {
	case "code_function", "code_type", "code_const", "code_macro":
		for end > 0 && kinds[end-1] == "comment" {
			end--
		}
	}
	for i := 0; i < end; {
		switch kinds[i] {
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
		for i < end && (kinds[i] == "" || kinds[i] == "macro") {
			if kinds[i] == "macro" || macroLine.MatchString(strings.TrimSpace(lines[i])) {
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
		s.Start -= uncovered(doc, lines[next-1:s.Start-1], next, s.Kind)
		where := loc(s.Start, s.End)
		if s.Reason != "" {
			doc.Gaps = append(doc.Gaps, model.Gap{Loc: where, Reason: s.Reason, Detail: s.Detail})
		} else {
			doc.Blocks = append(doc.Blocks, model.Block{Loc: where, Kind: s.Kind, Headings: s.Headings, Text: strings.Join(lines[s.Start-1:s.End], "\n")})
		}
		next = s.End + 1
	}
	uncovered(doc, lines[next-1:], next, "")
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	return nil
}
