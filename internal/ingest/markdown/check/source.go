package check

// 여기서는 Markdown을 해석하지 않는다. 원본의 물리 줄과 글자 위치만 본다.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var (
	// 체크 표시([ ], [x], [X])는 목록 본문에 그대로 남는다.
	prefixRE        = regexp.MustCompile(`^[ \t]*(>[ \t]*)*(([-+*]|[0-9]{1,9}[.)])([ \t]+|$)(>[ \t]*)*)*(#{1,6}([ \t]+|$))?`)
	closingHashesRE = regexp.MustCompile(`[ \t]+#+[ \t]*$`)
	// 표 칸의 글은 인용 기호와 목록 표시 뒤부터다. 첫 칸의 # 이나 [ ] 는 글이다.
	containerRE = regexp.MustCompile(`^[ \t]*(>[ \t]*)*(([-+*]|[0-9]{1,9}[.)])[ \t]+)*`)
	quoteRE     = regexp.MustCompile(`^( {0,3}>[ \t]?)*`)
	markerRE    = regexp.MustCompile(`^([-+*]|[0-9]{1,9}[.)])([ \t]+|$)`)
	noteRE      = regexp.MustCompile(`^[ \t>]*\[\^[^\]]+\]:`)

	quotedRE  = regexp.MustCompile(`^[ \t>]*(([-+*]|[0-9]{1,9}[.)])[ \t]+)*>`)
	hrRE      = regexp.MustCompile(`^[ \t>]*((-[ \t]*){3,}|(\*[ \t]*){3,}|(_[ \t]*){3,})$`)
	delimRE   = regexp.MustCompile(`^[ \t>]*[|:\- \t]*-[|:\- \t]*$`)
	setextRE  = regexp.MustCompile(`^[ \t>]*(=+|-+)[ \t]*$`)
	fenceRE   = regexp.MustCompile("^(`{3,}|~{3,})(.*)$")
	commentRE = regexp.MustCompile(`(?s)<!--(>|->|.*?-->)`)
	tickRE    = regexp.MustCompile("`+")

	codeSpanRE = regexp.MustCompile("``([^`\n]|`[^`\n])*``|`[^`\n]*`")
	autoRE     = regexp.MustCompile("^<([a-zA-Z][a-zA-Z0-9+.-]{1,31}:[^ <>\\t\\n]*|[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9.-]+)>")
)

type span struct{ from, to int }

type source struct {
	lines    []string
	full     string   // lines를 \n으로 이은 글
	starts   []int    // full에서 줄이 시작하는 자리
	comments [][]span // 줄마다 닫힌 주석이 차지한 바이트 구간
	opened   []int    // 닫힌 주석마다 시작하는 줄 번호
}

func newSource(text string) *source {
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	s := &source{}
	if text == "" {
		return s
	}
	text = strings.TrimSuffix(text, "\n")
	s.lines = strings.Split(text, "\n")
	s.full = text
	at := 0
	for _, line := range s.lines {
		s.starts = append(s.starts, at)
		at += len(line) + 1
	}
	return s
}

// hideTicks는 백틱 코드 구간을 같은 길이의 공백으로 바꾼다. 그 안의 <!--는 글이다.
func hideTicks(text string) string {
	return codeSpanRE.ReplaceAllStringFunc(text, func(m string) string {
		b := []byte(m)
		for i := range b {
			if b[i] != '\n' {
				b[i] = ' '
			}
		}
		return string(b)
	})
}

// scanComments는 코드 줄을 빼고 닫힌 주석의 자리를 찾는다. unclosed 줄의 마지막 <!--는
// 닫히지 않았다고 보고한 것이므로 뒤의 -->와 짝짓지 않는다.
func (s *source) scanComments(code, unclosed []bool) {
	lines := slices.Clone(s.lines)
	for i := range lines {
		if code[i+1] {
			lines[i] = strings.Repeat(" ", len(lines[i]))
		} else if k := strings.LastIndex(lines[i], "<!--"); unclosed[i+1] && k >= 0 {
			lines[i] = lines[i][:k] + "    " + lines[i][k+4:]
		}
	}
	text := hideTicks(strings.Join(lines, "\n"))
	s.comments = make([][]span, len(s.lines))
	line, start := 0, 0
	for _, m := range commentRE.FindAllStringIndex(text, -1) {
		for line < len(s.lines)-1 && start+len(s.lines[line]) < m[0] {
			start += len(s.lines[line]) + 1
			line++
		}
		s.opened = append(s.opened, line+1)
		for {
			from, to := max(m[0]-start, 0), min(m[1]-start, len(s.lines[line]))
			s.comments[line] = append(s.comments[line], span{from, to})
			if start+len(s.lines[line]) >= m[1] || line == len(s.lines)-1 {
				break
			}
			start += len(s.lines[line]) + 1
			line++
		}
	}
}

func (s *source) join(start, end int) string {
	return s.full[s.starts[start-1] : s.starts[end-1]+len(s.lines[end-1])]
}

var locRE = regexp.MustCompile(`^L([1-9][0-9]*)-L([1-9][0-9]*)(/c\[([1-9][0-9]*)\])?$`)

func (s *source) parseLoc(loc string) (start, end, col int, ok bool) {
	m := locRE.FindStringSubmatch(loc)
	if m == nil {
		return 0, 0, 0, false
	}
	start, err1 := strconv.Atoi(m[1])
	end, err2 := strconv.Atoi(m[2])
	if m[4] != "" {
		col, _ = strconv.Atoi(m[4])
		if start != end {
			return 0, 0, 0, false
		}
	}
	return start, end, col, err1 == nil && err2 == nil && start <= end && end <= len(s.lines)
}

// cells는 표 줄을 이스케이프하지 않은 |로 나눈 칸을 낸다.
func cells(line string) []string { return rowCells(line[len(containerRE.FindString(line)):]) }

func rowCells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	var out []string
	last := ""
	for i, part := range strings.Split(line, "|") {
		if i > 0 && strings.HasSuffix(last, `\`) {
			out[len(out)-1] += "|" + part
		} else {
			out = append(out, part)
		}
		last = part
	}
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}

// codeCrossesPipe는 백틱 코드 구간이 칸 경계를 넘는 줄인지 본다.
func codeCrossesPipe(line string) bool {
	ticks := tickRE.FindAllStringIndex(line, -1)
	for i := 0; i < len(ticks); i++ {
		for j := i + 1; j < len(ticks); j++ {
			if ticks[j][1]-ticks[j][0] != ticks[i][1]-ticks[i][0] {
				continue
			}
			inside := strings.ReplaceAll(line[ticks[i][1]:ticks[j][0]], `\|`, "")
			if strings.Contains(inside, "|") {
				return true
			}
			i = j
			break
		}
	}
	return false
}

func significant(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// align은 text가 src에서 skip 표시한 글자만 건너뛰어 만들 수 있는 글인지 본다.
// 첫 줄과 마지막 줄에서 실제로 쓴 글자가 있는지도 확인한다.
func align(src, text []rune, skip []bool) bool {
	states := []int{0}
	var next []int
	for i, r := range src {
		next = next[:0]
		for _, j := range states { // states는 오름차순이고 중복이 없다.
			if skip[i] && (len(next) == 0 || next[len(next)-1] < j) {
				next = append(next, j)
			}
			if j < len(text) && text[j] == r && (len(next) == 0 || next[len(next)-1] < j+1) {
				next = append(next, j+1)
			}
		}
		states, next = next, states
		if len(states) == 0 {
			return false
		}
	}
	return slices.Contains(states, len(text))
}

// mask는 runes 기준으로 건너뛰어도 되는 자리를 만든다.
type mask struct {
	text string
	skip []bool // 바이트 단위
}

func newMask(text string) mask { return mask{text, make([]bool, len(text))} }

func (m mask) bytes(from, to int) {
	for i := max(from, 0); i < min(to, len(m.skip)); i++ {
		m.skip[i] = true
	}
}

// every는 sub가 나오는 모든 자리에서 sub[offset:]를 건너뛰게 한다.
func (m mask) every(sub string, offset int) {
	if sub == "" || offset >= len(sub) {
		return
	}
	for at := 0; ; {
		i := strings.Index(m.text[at:], sub)
		if i < 0 {
			return
		}
		m.bytes(at+i+offset, at+i+len(sub))
		at += i + 1
	}
}

func (m mask) runes() (src []rune, skip []bool) {
	for i, r := range m.text {
		src = append(src, r)
		skip = append(skip, m.skip[i])
	}
	return src, skip
}

// 링크 표시 글은 본문이다. 같은 주소·제목이 본문에도 있을 수 있으므로
// 원본 값과 그 양쪽 구분자가 함께 맞는 자리만 표시한다.
type linkValues struct {
	raw, urls, titles []string
	markup            map[string]int // 블록 안에서 아직 대조하지 않은 인라인 링크 원문
}

// suffix는 ]부터 닫는 괄호까지의 바이트 수와 일치하는 주소의 인덱스를 낸다.
func (v linkValues) suffix(s string) (size, index int) {
	if !strings.HasPrefix(s, "](") {
		return 0, -1
	}
	const space = " \t\n"
	start := strings.TrimLeft(s[2:], space)
	start, wrapped := strings.CutPrefix(start, "<")
	for i, url := range v.urls {
		rest, ok := strings.CutPrefix(start, url)
		if ok && wrapped {
			rest, ok = strings.CutPrefix(rest, ">")
		}
		if !ok {
			continue
		}
		tail := strings.TrimLeft(rest, space)
		if strings.HasPrefix(tail, ")") {
			return len(s) - len(tail) + 1, i
		}
		if tail == rest || tail == "" || !strings.ContainsAny(tail[:1], "\"'(") {
			continue
		}
		close := tail[0]
		if close == '(' {
			close = ')'
		}
		for _, title := range v.titles {
			after, ok := strings.CutPrefix(tail[1:], title)
			if ok && len(after) > 0 && after[0] == close {
				if end := strings.TrimLeft(after[1:], space); strings.HasPrefix(end, ")") {
					return len(s) - len(end) + 1, i
				}
			}
		}
	}
	return 0, -1
}

func (v linkValues) mark(m mask) bool {
	v.titles = append(v.titles, "") // 빈 제목은 원본 값에 없다.
	visible := hideTicks(m.text)
	var opens []int
	references := 0
	for i := 0; i < len(visible); i++ {
		if m.skip[i] { // 주석 속 대괄호는 링크의 경계가 아니다.
			continue
		}
		switch visible[i] {
		case '\\':
			i++
		case '<':
			if auto := autoRE.FindString(visible[i:]); auto != "" {
				m.bytes(i, i+1)
				i += len(auto) - 1
				m.bytes(i, i+1)
			}
		case '[':
			opens = append(opens, i)
		case ']':
			if len(opens) == 0 {
				continue
			}
			from := opens[len(opens)-1]
			opens = opens[:len(opens)-1]
			size, index := v.suffix(m.text[i:])
			end := i + size
			// 그림·참조 링크는 표기 전체가 원본 값에 남는다.
			open := from
			for _, raw := range v.raw {
				at := from
				if raw[0] == '!' {
					at--
				} else if index >= 0 {
					continue // 주소가 있는 인라인 링크는 참조형 표기로 대체할 수 없다.
				}
				if at >= 0 && at+len(raw) >= end && strings.HasPrefix(m.text[at:], raw) {
					open, end, index = at, at+len(raw), -1
				}
			}
			if index >= 0 {
				// 저장한 주소로 찾은 범위가 표시 글까지 포함하여 원문과 일치해야 한다.
				raw := m.text[from:end]
				if v.markup[raw] == 0 {
					return false
				}
				v.markup[raw]--
				last := len(v.urls) - 1
				v.urls[index] = v.urls[last]
				v.urls = v.urls[:last]
			} else if open == from && end > i && m.text[end-1] == ']' {
				references++
			}
			if end > i {
				m.bytes(open, from+1)
				m.bytes(i, end)
				i = end - 1
			}
		}
	}
	for _, count := range v.markup {
		if count != 0 {
			return false
		}
	}
	// 남은 주소는 참조형 또는 자동 링크에서만 나올 수 있다.
	for _, url := range v.urls {
		if !external(url) {
			references--
		}
	}
	return references >= 0
}

// 표기를 걷어낸 뒤 각 줄 양끝의 공백과 비어 버린 줄만 빠질 수 있다.
func (m mask) trimEdges() {
	seen := false
	for start := 0; start < len(m.text); {
		line, _, _ := strings.Cut(m.text[start:], "\n")
		left, right := start, start+len(line)
		for left < right && (m.skip[left] || m.text[left] == ' ' || m.text[left] == '\t') {
			m.skip[left] = true
			left++
		}
		for right > left && (m.skip[right-1] || m.text[right-1] == ' ' || m.text[right-1] == '\t') {
			right--
			m.skip[right] = true
		}
		if left < right {
			if seen {
				m.skip[start-1] = false
			}
			seen = true
		}
		start += len(line) + 1
	}
}

// columns는 앞 공백의 폭(탭은 4칸 단위)과 나머지를 낸다.
func columns(s string) (width int, rest string) {
	for i, r := range s {
		switch r {
		case ' ':
			width++
		case '\t':
			width += 4 - width%4
		default:
			return width, s[i:]
		}
	}
	return width, ""
}
