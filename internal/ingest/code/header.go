package code

import (
	"regexp"
	"strings"
	"text/scanner"
)

var leadingCall = regexp.MustCompile(`^([A-Za-z_][A-Za-z_0-9]*)\s*\(`)

// Ctags points at the symbol name. Only consider the unclaimed interval
// since the preceding span. Reader attaches any remaining leading comments.
func extendDeclaration(before []string, s *Span) {
	if boundary(*s) || s.Kind == "code_macro" {
		return
	}
	start := s.Start
	isConst := false
	kinds := classifyLines(before)
	for i := len(before) - 1; i >= 0; i-- {
		if kinds[i] == "comment" {
			continue
		}
		line := strings.TrimSpace(before[i])
		line, _, _ = strings.Cut(line, "//")
		line, _, _ = strings.Cut(line, "/*")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.ContainsAny(line, ";{}") ||
			strings.HasSuffix(line, "*/") || strings.HasPrefix(line, "namespace ") || line == "namespace" {
			break
		}
		// In particular, -I can leave an entire macro invocation here.
		// Keep it visible as a gap, separate from the recovered function.
		if match := leadingCall.FindStringSubmatch(line); match != nil && !attributeOrType(match[1]) {
			break
		}
		isConst = isConst || constant.MatchString(line)
		start = s.Start - (len(before) - i)
	}
	if s.Kind == "code_other" {
		if !isConst {
			return
		}
		s.Kind = "code_const"
	}
	s.Start = start
}

// Inspect only the indexed header. Calls inside parameters, comments,
// attributes and literals do not introduce another function candidate.
func ambiguousHeader(lines []string) bool {
	if len(lines) < 2 {
		return false
	}
	var lex scanner.Scanner
	lex.Init(strings.NewReader(strings.Join(lines, "\n")))
	lex.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
	// C++ tokens need not be valid Go literals. Never print scanner diagnostics.
	lex.Error = func(*scanner.Scanner, string) {}
	var depth, first, nameLine int
	var name string
	for tok := lex.Scan(); tok != scanner.EOF; tok = lex.Scan() {
		switch tok {
		case scanner.Ident:
			name, nameLine = lex.TokenText(), lex.Line
			continue
		case '{':
			if depth == 0 {
				return false
			}
		case ':':
			if lex.Peek() == ':' {
				lex.Next() // qualified name, not an initializer list
			} else if depth == 0 && first != 0 {
				return false
			}
		case '(':
			if depth == 0 && name != "" && !attributeOrType(name) {
				if first != 0 && first != nameLine {
					return true
				}
				first = nameLine
			}
			depth++
		case '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		}
		name = ""
	}
	return false
}

func attributeOrType(name string) bool {
	switch name {
	case "alignas", "__declspec", "__attribute__", "decltype", "noexcept", "requires", "throw", "sizeof", "alignof":
		return true
	}
	return false
}
