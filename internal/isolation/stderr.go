package isolation

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Strip terminal sequences before looking for lines. In particular, a newline
// inside an OSC title or a control string is not a safe truncation boundary.
func plainStderr(s string) string {
	const (
		plain = iota
		escape
		intermediate
		csi
		osc
		controlString
	)
	state := plain
	var out strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if size == 1 && s[0] >= 0x80 && s[0] <= 0x9f {
			r = rune(s[0]) // Also accept single-byte C1 controls.
		}
		s = s[size:]
		if state == osc || state == controlString {
			switch {
			case r == '\u009c', r == '\a' && state == osc:
				state = plain
			case r == '\x1b' && strings.HasPrefix(s, "\\"):
				s = s[1:]
				state = plain
			}
			continue
		}
		switch {
		case r == '\x1b':
			state = escape
		case r == '\u009b' || state == escape && r == '[':
			state = csi
		case r == '\u009d' || state == escape && r == ']':
			state = osc
		case strings.ContainsRune("\u0090\u0098\u009e\u009f", r) || state == escape && strings.ContainsRune("PX^_", r):
			state = controlString // DCS, SOS, PM, APC
		case r == '\r' || r == '\n':
			state = plain
			out.WriteByte('\n')
		case state == csi && r >= ' ' && r <= '?':
			continue // CSI parameters and intermediate bytes
		case (state == escape || state == intermediate) && r >= ' ' && r <= '/':
			state = intermediate
		case state == csi && r >= '@' && r <= '~',
			(state == escape || state == intermediate) && r >= '0' && r <= '~':
			state = plain
		case r == '\t' || !unicode.IsControl(r):
			state = plain
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (c *capped) redactedLines(redact func(string) string) string {
	rest := plainStderr(c.buf.String())
	var lines []string
	truncated := false
	for len(lines) < 3 {
		line, tail, complete := strings.Cut(rest, "\n")
		if !complete && c.exceeded {
			// A partial credential may no longer match any redaction rule.
			truncated = true
			break
		}
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
		if !complete {
			break
		}
		rest = tail
	}
	// Mask together so multiline secrets (e.g. a PEM block) stay covered.
	var text string
	if len(lines) > 0 {
		text = redact(strings.Join(lines, "\n"))
	}
	if truncated {
		text += "\n[가림:stderr 상한 초과]"
	}
	return strings.TrimSpace(text)
}
