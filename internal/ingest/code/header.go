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

// Keep comments and literal contents out of directive and terminator checks.
// A literal still counts as a token (e.g. after #endif or a semicolon).
type lineLexer struct {
	until string // block comment or C++ raw string terminator
}

func (l *lineLexer) code(line string) string {
	var out strings.Builder
	for len(line) > 0 {
		if l.until != "" {
			if l.until != "*/" {
				out.WriteByte('"')
			}
			_, rest, ok := strings.Cut(line, l.until)
			if !ok {
				break
			}
			l.until = ""
			line = rest
			continue
		}
		i := strings.IndexAny(line, "/\"'")
		if i < 0 {
			if out.Len() == 0 {
				return strings.TrimSpace(line)
			}
			out.WriteString(line)
			break
		}
		out.WriteString(line[:i])
		switch {
		case strings.HasPrefix(line[i:], "//"):
			return strings.TrimSpace(out.String())
		case strings.HasPrefix(line[i:], "/*"):
			out.WriteByte(' ')
			l.until = "*/"
			line = line[i+2:]
		case line[i] == '/':
			out.WriteByte('/')
			line = line[i+1:]
		case line[i] == '\'' && i > 0 && line[i-1] >= '0' && line[i-1] <= '9':
			// A digit separator in a C++ numeric literal isn't a quote.
			line = line[i+1:]
		default:
			quote := line[i]
			out.WriteByte(quote)
			raw := quote == '"' && i > 0 && line[i-1] == 'R'
			line = line[i+1:]
			if raw {
				// A raw string delimiter has at most 16 characters.
				if j := strings.IndexByte(line[:min(17, len(line))], '('); j >= 0 && !strings.ContainsAny(line[:j], " \t)\\") {
					l.until = ")" + line[:j] + "\""
					line = line[j+1:]
					continue
				}
			}
			for len(line) > 0 {
				c := line[0]
				line = line[1:]
				if c == quote {
					break
				}
				if c == '\\' && len(line) > 0 {
					line = line[1:]
				}
			}
		}
	}
	return strings.TrimSpace(out.String())
}
