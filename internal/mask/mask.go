// Package mask redacts personal data and credentials before text enters an order.
package mask

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Lower kinds take precedence when several rules cover the same bytes.
type kind int

const (
	secret kind = iota
	email
	rrn
	phone
	custom
)

var names = [...]string{secret: "secret", email: "email", rrn: "rrn", phone: "phone", custom: "custom"}

type rule struct {
	kind kind
	re   *regexp.Regexp
}

const (
	// Credential families informed by Gitleaks (MIT License),
	// https://github.com/gitleaks/gitleaks/tree/master/cmd/generate/config/rules.
	// Local RE2 patterns also cover short examples and Korean labels.
	// An unterminated quoted value still needs protection through the end of the line.
	quoted   = `"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|["'][^\r\n]*`
	value    = quoted + `|(?:bearer[ \t]+)?[^\s,;]+`
	pemLabel = `(?:[A-Z0-9-]+ )*PRIVATE KEY-----`
	token    = `[a-zA-Z0-9_~+/-]+(?:\.+[a-zA-Z0-9_~+/-]+)*=*`
)

const breakPattern = `(?i:<br\b[^>]*>)`

var lineBreak = regexp.MustCompile(breakPattern)

// Only normalize comparison copies. The original bytes are used for evidence
// and for the offsets of replacements in Text.
func normalizeLabel(s string) string {
	if strings.Contains(s, "<") {
		s = lineBreak.ReplaceAllString(s, "")
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, strings.ToLower(norm.NFKC.String(s)))
}

var secretNames = func() []string {
	labels := []string{"secret", "password", "passwd", "pwd", "token", "private_key", "api_key", "비밀번호", "암호"}
	for i, label := range labels {
		labels[i] = normalizeLabel(label)
	}
	return labels
}()

// SecretLabel recognizes a sensitive field name even without an assignment.
func SecretLabel(s string) bool {
	text := normalizeLabel(s)
	for _, name := range secretNames {
		if strings.Contains(text, name) {
			return true
		}
	}
	return false
}

// Parse only assignment syntax here. Skip separators in HTML line breaks and
// use the same name check for ordinary, quoted and wrapped keys.
var (
	separator     = regexp.MustCompile(breakPattern + `|[:=：](?:=|>)?`)
	assignedValue = regexp.MustCompile(`(?i)^[ \t]*(?:` + value + `)`)
)

func assignments(s string) []span {
	var matches []span
	start := 0
	for _, sep := range separator.FindAllStringIndex(s, -1) {
		if sep[0] < start || s[sep[0]] == '<' {
			continue
		}
		key := s[start:sep[0]]
		start = sep[1]
		key = key[strings.LastIndexAny(key, ",;")+1:]
		key = strings.TrimLeftFunc(key, unicode.IsSpace)
		if !SecretLabel(key) {
			continue
		}
		v := assignedValue.FindStringIndex(s[start:])
		if v == nil {
			continue
		}
		// Preserve preceding prose when the final word is itself a key.
		word := strings.TrimRightFunc(key, unicode.IsSpace)
		if i := strings.LastIndexFunc(word, unicode.IsSpace); i >= 0 && SecretLabel(word[i:]) {
			key = strings.TrimLeftFunc(key[i:], unicode.IsSpace)
		}
		start += v[1]
		matches = append(matches, span{sep[0] - len(key), start, secret})
	}
	return matches
}

var pemBoundary = regexp.MustCompile(`-----(BEGIN|END) ` + pemLabel)

// PrivateKeyOpen tracks PEMs split across document blocks by a reader.
func PrivateKeyOpen(s string, open bool) bool {
	for _, match := range pemBoundary.FindAllStringSubmatch(s, -1) {
		open = match[1] == "BEGIN"
	}
	return open
}

var defaults = []rule{
	{secret, regexp.MustCompile(`(?s)-----BEGIN ` + pemLabel + `.*?(?:-----END ` + pemLabel + `|\z)`)},
	{secret, regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@]+:[^\s/]+@`)},
	{secret, regexp.MustCompile(`xox[a-zA-Z]-` + token)},
	{secret, regexp.MustCompile(`AIza[a-zA-Z0-9_-]{30,}`)},
	{secret, regexp.MustCompile(`eyJ[\w-]*\.eyJ[\w-]*\.[\w-]+=*`)},
	{secret, regexp.MustCompile(`\b(?:(?i:bearer)[ \t]+|sk-|gh[pousr]_|github_pat_)` + token)},
	{secret, regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16,}\b`)},
	{email, regexp.MustCompile(`[a-zA-Z0-9_%+.-]+@(?:[a-zA-Z0-9-]+\.)+[a-zA-Z]{2,}\b`)},
	{rrn, regexp.MustCompile(`\b\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])[- ]?\d{7}\b`)},
	{phone, regexp.MustCompile(`(?:\b0|\+82[ .-]?)(?:1[016789]|2|3[1-3]|4[1-4]|5[1-5]|6[1-4]|70)[ .-]?\d{3,4}[ .-]?\d{4}\b`)},
}

// Masker is safe for concurrent use. Its zero value applies the default rules.
type Masker struct {
	extra []rule
}

// New compiles additional rules without including potentially sensitive patterns in errors.
func New(extraPatterns []string) (*Masker, error) {
	m := &Masker{}
	for i, pattern := range extraPatterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("mask: invalid regular expression at index %d", i)
		}
		m.extra = append(m.extra, rule{custom, re})
	}
	return m, nil
}

type span struct {
	start, end int
	kind       kind
}

// Text returns the redacted text and the number of emitted markers per kind.
func (m *Masker) Text(s string) (string, map[string]int) {
	counts := make(map[string]int)
	matches := assignments(s)
	// Match only the original text so a replacement cannot hide part of another
	// match or itself trigger a custom rule.
	for _, rules := range [][]rule{defaults, m.extra} {
		for _, r := range rules {
			for _, pair := range r.re.FindAllStringIndex(s, -1) {
				if pair[0] < pair[1] {
					matches = append(matches, span{pair[0], pair[1], r.kind})
				}
			}
		}
	}
	if len(matches) == 0 {
		return s, counts
	}
	slices.SortFunc(matches, func(a, b span) int { return a.start - b.start })

	var out strings.Builder
	pos := 0
	for len(matches) > 0 {
		current := matches[0]
		matches = matches[1:]
		// Cover the full union of overlapping matches, counting e.g. token=ghp_… once.
		for len(matches) > 0 && matches[0].start < current.end {
			current.end = max(current.end, matches[0].end)
			current.kind = min(current.kind, matches[0].kind)
			matches = matches[1:]
		}
		name := names[current.kind]
		out.WriteString(s[pos:current.start])
		out.WriteString("[가림:" + name + "]")
		counts[name]++
		pos = current.end
	}
	out.WriteString(s[pos:])
	return out.String(), counts
}
