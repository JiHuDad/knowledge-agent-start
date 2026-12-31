package check

// 저장한 블록·누락·원본 값을 원본 줄 위치와 대조한다.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kl/internal/model"
)

type rec struct {
	start, end, col int
}

type gapKey struct{ loc, reason, detail string }

type checked struct {
	*source
	doc     model.Document
	blocks  []rec
	gaps    []rec
	values  []rec
	kinds   []string // values[i]의 종류(source의 마지막 마디)
	covered []bool   // 블록이 덮는 줄
	ignored []bool   // 누락·링크 정의가 담는 줄
	code    []bool   // 코드·frontmatter 줄

	// 긴 문서에서 줄마다 전부 훑지 않으려는 색인
	blockLocs map[string]bool
	gapSet    map[gapKey]bool
	valueSet  map[model.SourceValue]bool
	refAt     map[string]bool // 참조형 표기가 있는 loc
	gapsAt    [][]int         // 줄 → 그 줄을 덮는 누락
	valuesAt  [][]int         // 줄 → 그 줄에서 시작하는 원본 값
	flat      string          // 공백을 줄인 소문자 원본
}

func checkDocument(s *source, doc model.Document) error {
	c := &checked{source: s, doc: doc,
		covered: make([]bool, len(s.lines)+1),
		ignored: make([]bool, len(s.lines)+1),
		code:    make([]bool, len(s.lines)+1),

		blockLocs: map[string]bool{},
		gapSet:    map[gapKey]bool{},
		valueSet:  map[model.SourceValue]bool{},
		refAt:     map[string]bool{},
		gapsAt:    make([][]int, len(s.lines)+1),
		valuesAt:  make([][]int, len(s.lines)+1),
	}
	for _, b := range doc.Blocks {
		c.blockLocs[b.Loc] = true
	}
	for _, g := range doc.Gaps {
		c.gapSet[gapKey{g.Loc, g.Reason, g.Detail}] = true
	}
	for _, v := range doc.SourceValues {
		c.valueSet[v] = true
		if loc, ok := strings.CutSuffix(v.Source, "/link_ref"); ok {
			c.refAt[loc] = true
		}
		if loc, ok := strings.CutSuffix(v.Source, "/image"); ok && strings.HasSuffix(v.Value, "]") {
			c.refAt[loc] = true
		}
	}
	if err := c.locations(); err != nil {
		return err
	}
	unclosed := make([]bool, len(s.lines)+1)
	for i, g := range doc.Gaps {
		if strings.HasPrefix(g.Detail, "닫히지 않은 HTML") {
			unclosed[c.gaps[i].start] = true
		}
	}
	s.scanComments(c.code, unclosed)
	for _, step := range []func() error{
		c.sourceValues, c.gapRows, c.pairs, c.structure, c.attachments, c.text, c.required, c.counts,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// 각주 참조 표기는 원본 줄과 대조한 표시 글 안에 그대로 남는다.
func (c *checked) attachments() error {
	labels := map[string]string{}
	for _, v := range c.doc.SourceValues {
		if loc, ok := strings.CutSuffix(v.Source, "/footnote"); ok {
			labels[loc] = strings.TrimSuffix(v.Value, ":")
		}
	}
	order := map[string]int{}
	for i, b := range c.doc.Blocks {
		order[b.Loc] = i
	}
	for _, b := range c.doc.Blocks {
		label := labels[b.Loc]
		if b.Kind == "footnote" && label != "" && len(b.AttachedTo) == 0 {
			return fmt.Errorf("각주 참조 위치 누락: %s", b.Loc)
		}
		prev := -1
		for _, loc := range b.AttachedTo {
			i, ok := order[loc]
			if !ok || i <= prev || b.Kind != "footnote" || (label != "" && !strings.Contains(c.doc.Blocks[i].Text, label)) {
				return fmt.Errorf("각주 참조 위치 오류: %s", b.Loc)
			}
			prev = i
		}
	}
	return nil
}

func (c *checked) locations() error {
	d := c.doc
	for i, b := range d.Blocks {
		start, end, col, ok := c.parseLoc(b.Loc)
		if !ok || (col > 0) != (b.Kind == "table_cell") {
			return fmt.Errorf("블록 %d의 위치가 원본에 없음: %q", i, b.Loc)
		}
		if i > 0 {
			p := c.blocks[i-1]
			sameRow := col > 0 && p.col > 0 && start == p.start && col > p.col
			if !sameRow && start <= p.end {
				return fmt.Errorf("블록 순서 또는 위치 범위가 어긋남: %s", b.Loc)
			}
		}
		if strings.TrimSpace(c.lines[start-1]) == "" && b.Kind != "code" {
			return fmt.Errorf("블록이 빈 줄에서 시작함: %s", b.Loc)
		}
		c.blocks = append(c.blocks, rec{start, end, col})
		for no := start; no <= end; no++ {
			c.covered[no] = true
			if b.Kind == "code" || b.Kind == "frontmatter" {
				c.code[no] = true
			}
		}
	}
	for i, g := range d.Gaps {
		if g.After != "" || g.Sources != nil {
			return fmt.Errorf("누락 %d에 sources가 있으면 안 됨", i)
		}
		if g.Loc == "document" {
			if g.Reason != "empty" || g.Detail != "읽을 글이 없음" || len(d.Gaps) != 1 || len(d.Blocks) != 0 {
				return errors.New("document 누락이 원본과 다름")
			}
			c.gaps = append(c.gaps, rec{})
			continue
		}
		start, end, col, ok := c.parseLoc(g.Loc)
		if !ok {
			return fmt.Errorf("누락 %d의 위치가 원본에 없음: %q", i, g.Loc)
		}
		c.gaps = append(c.gaps, rec{start, end, col})
		for no := start; no <= end; no++ {
			c.gapsAt[no] = append(c.gapsAt[no], i)
		}
		if i > 0 {
			p, q := c.gaps[i-1], d.Gaps[i-1]
			if cmp.Or(cmp.Compare(p.start, start), cmp.Compare(p.end, end), cmp.Compare(p.col, col),
				cmp.Compare(q.Reason, g.Reason), cmp.Compare(q.Detail, g.Detail)) > 0 {
				return fmt.Errorf("누락 순서가 다름: %s", g.Loc)
			}
		}
	}
	return nil
}

func external(url string) bool {
	u := strings.ToLower(strings.TrimPrefix(url, "<"))
	for _, p := range []string{"http://", "https://", "//", "www."} {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func (c *checked) hasGap(loc, reason, detail string) bool {
	return c.gapSet[gapKey{loc, reason, detail}]
}

func (c *checked) hasValue(loc, kind, value string) bool {
	return c.valueSet[model.SourceValue{Source: loc + "/" + kind, Value: value}]
}

// markValue는 원본 값 때문에 블록 글에 없어도 되는 자리를 표시한다.
// 그림과 참조형 표기는 표시 글(alt·링크 글) 뒤만 해당한다.
func markValue(m mask, kind, value string) {
	switch kind {
	case "html", "link_markup": // 태그와 링크의 표시 글은 블록 글에 남아야 한다.
	case "image", "link_ref":
		if k := max(strings.LastIndex(value, "]("), strings.LastIndex(value, "][")); k >= 0 {
			m.every(value, k)
		}
	default:
		m.every(value, 0)
	}
}

// flatten은 공백을 줄인 소문자 원본이다. 이름을 찾을 때 쓴다.
func (c *checked) flatten() string {
	if c.flat == "" && len(c.lines) > 0 {
		c.flat = strings.ToLower(strings.Join(strings.Fields(c.join(1, len(c.lines))), " "))
	}
	return c.flat
}

// referenced는 label이 정의 자리 말고 다른 곳에도 있는지 본다.
func (c *checked) referenced(label string) bool {
	all := c.flatten()
	label = strings.ToLower(strings.Join(strings.Fields(label), " "))
	if strings.Count(all, label) > strings.Count(all, label+":") {
		return true
	}
	return slices.ContainsFunc(c.doc.SourceValues, func(v model.SourceValue) bool {
		kind := v.Source[strings.LastIndex(v.Source, "/")+1:]
		return (kind == "link_ref" || kind == "image") && strings.Contains(strings.ToLower(v.Value), label)
	})
}

func (c *checked) sourceValues() error {
	var prev model.SourceValue
	for i, v := range c.doc.SourceValues {
		cut := strings.LastIndex(v.Source, "/")
		if cut < 0 {
			return fmt.Errorf("원본 값 %d의 출처가 잘못됨", i)
		}
		loc, kind := v.Source[:cut], v.Source[cut+1:]
		start, end, col, ok := c.parseLoc(loc)
		here := ok && strings.Contains(c.join(start, end), v.Value)
		if ok && !here && (kind == "link" || kind == "link_title" || kind == "image_url") {
			// 참조형 링크의 주소와 제목은 정의 줄에 있다.
			here = c.refAt[loc] && strings.Contains(c.flatten(), strings.ToLower(strings.Join(strings.Fields(v.Value), " ")))
		}
		if !here || v.Value == "" {
			return fmt.Errorf("원본 값이 해당 위치에 없음: %s", v.Source)
		}
		if i > 0 {
			p := c.values[i-1]
			if cmp.Or(cmp.Compare(p.start, start), cmp.Compare(prev.Source, v.Source), cmp.Compare(prev.Value, v.Value)) > 0 {
				return fmt.Errorf("원본 값 순서가 다름: %s", v.Source)
			}
		}
		prev = v
		c.values = append(c.values, rec{start, end, col})
		c.valuesAt[start] = append(c.valuesAt[start], len(c.values)-1)
		c.kinds = append(c.kinds, kind)

		// 링크·그림·각주는 글 블록 안에서만 나온다. 글이 비어도 블록은 있어야 한다.
		if !c.blockLocs[loc] && kind != "html" && kind != "link_def" {
			return fmt.Errorf("원본 값이 나온 블록이 없음: %s", v.Source)
		}

		valid := true
		switch kind {
		case "image":
			valid = strings.HasPrefix(v.Value, "![") && (strings.HasSuffix(v.Value, ")") || strings.HasSuffix(v.Value, "]")) &&
				c.hasGap(loc, "image", "이미지: "+v.Value)
		case "link":
			valid = !external(v.Value) || c.hasGap(loc, "external_ref", "외부 링크: "+v.Value)
		case "link_markup":
			valid = !c.code[start] && strings.HasPrefix(v.Value, "[") && strings.HasSuffix(v.Value, ")")
		case "html":
			valid = strings.HasPrefix(strings.TrimLeft(v.Value, " \t>"), "<") && c.hasGap(loc, "unsupported", "Raw HTML: "+v.Value)
		case "link_ref":
			valid = strings.HasPrefix(v.Value, "[") && (strings.HasSuffix(v.Value, "]") || strings.HasSuffix(v.Value, ")"))
		case "link_title", "image_url":
		case "link_def":
			i, j := strings.Index(v.Value, "["), strings.Index(v.Value, "]:")
			valid = v.Value == c.join(start, end) && i >= 0 && j > i && c.referenced(v.Value[i:j+1])
			for no := start; valid && no <= end; no++ {
				c.ignored[no] = true
			}
		case "footnote":
			valid = strings.HasPrefix(v.Value, "[^") && strings.HasSuffix(v.Value, "]:") &&
				noteRE.MatchString(c.lines[start-1]) && c.referenced(strings.TrimSuffix(v.Value, ":"))
		default:
			valid = false
		}
		if !valid {
			return fmt.Errorf("원본 값과 누락이 맞지 않음: %s", v.Source)
		}
	}
	return nil
}

func (c *checked) gapRows() error {
	for i, g := range c.doc.Gaps {
		r := c.gaps[i]
		if g.Loc == "document" {
			continue
		}
		raw := c.join(r.start, r.end)
		is := func(prefix, value string) bool { return g.Detail == prefix+value }
		valid := false
		switch {
		case g.Reason == "image":
			v, ok := strings.CutPrefix(g.Detail, "이미지: ")
			valid = ok && c.hasValue(g.Loc, "image", v)
		case g.Reason == "corrupt" && is("닫히지 않은 코드 펜스", ""):
			valid = c.blockLocs[g.Loc] && slices.ContainsFunc(c.doc.Blocks, func(b model.Block) bool { return b.Kind == "code" && b.Loc == g.Loc })
		case g.Reason == "corrupt":
			k := strings.LastIndex(raw, "<!--")
			valid = r.start == r.end && is("닫히지 않은 HTML 주석: ", raw) && k >= 0 && !strings.Contains(raw[k+2:], "-->")
		case g.Reason == "external_ref" && strings.HasPrefix(g.Detail, "외부 링크: "):
			valid = c.hasValue(g.Loc, "link", strings.TrimPrefix(g.Detail, "외부 링크: "))
		case is("쓰이지 않은 링크 참조 정의: ", raw):
			_, dest, ok := strings.Cut(raw, "]:")
			want := "unsupported"
			if f := strings.Fields(dest); len(f) > 0 && external(f[0]) {
				want = "external_ref"
			}
			valid = ok && g.Reason == want
		case g.Reason != "unsupported":
		case is("Raw HTML: ", raw) && c.hasValue(g.Loc, "html", raw):
			valid = true
		case strings.HasPrefix(g.Detail, "Raw HTML: <"):
			v := strings.TrimPrefix(g.Detail, "Raw HTML: ")
			valid = strings.HasSuffix(v, ">") && c.hasValue(g.Loc, "html", v)
		case is("쓰이지 않은 각주 정의: ", raw):
			valid = noteRE.MatchString(c.lines[r.start-1])
		case is("해석하지 못한 줄: ", raw):
			valid = r.start == r.end
		case is("표 안 코드의 | 뒤쪽: ", raw):
			valid = r.col > 0 && codeCrossesPipe(raw)
		case strings.HasPrefix(g.Detail, "표의 열 수를 넘는 칸: "):
			row := cells(raw)
			valid = r.col > 0 && r.col <= len(row) && is("표의 열 수를 넘는 칸: ", row[r.col-1]) &&
				!c.blockLocs[g.Loc]
		}
		if !valid {
			return fmt.Errorf("누락 설명이 원본과 다름: %s %s %q", g.Loc, g.Reason, g.Detail)
		}
		wholeLines := is("Raw HTML: ", raw) || strings.HasSuffix(g.Detail, ": "+raw) && !strings.HasPrefix(g.Detail, "닫히지") &&
			!strings.HasPrefix(g.Detail, "표 ")
		if wholeLines {
			for no := r.start; no <= r.end; no++ {
				c.ignored[no] = true
			}
		}
	}
	return nil
}

// pairs는 누락의 수가 그 근거인 원본 값의 수와, 그림 값의 수가 원본의 표기 수와 같은지 본다.
func (c *checked) pairs() error {
	type row struct{ loc, reason, detail string }
	want := map[row]int{}
	images := map[row]int{}
	for i, v := range c.doc.SourceValues {
		loc := strings.TrimSuffix(v.Source, "/"+c.kinds[i])
		switch {
		case c.kinds[i] == "image":
			want[row{loc, "image", "이미지: " + v.Value}]++
			images[row{loc, "", v.Value}]++
		case c.kinds[i] == "link" && external(v.Value):
			want[row{loc, "external_ref", "외부 링크: " + v.Value}]++
		case c.kinds[i] == "html" && c.blockLocs[loc]:
			want[row{loc, "unsupported", "Raw HTML: " + v.Value}]++
		}
	}
	got := map[row]int{}
	for _, g := range c.doc.Gaps {
		got[row{g.Loc, g.Reason, g.Detail}]++
	}
	for k, n := range got {
		if w, paired := want[k]; paired && n != w || !paired && n != 1 {
			return fmt.Errorf("누락 수가 원본 값과 다름: %s %s", k.loc, k.reason)
		}
	}
	for k, w := range want {
		if got[k] != w {
			return fmt.Errorf("누락 수가 원본 값과 다름: %s %s", k.loc, k.reason)
		}
	}
	for k, n := range images {
		start, end, col, _ := c.parseLoc(k.loc)
		raw := c.join(start, end)
		if col == 0 && !strings.ContainsAny(raw, "`<") && strings.Count(raw, k.detail) != n {
			return fmt.Errorf("그림 수가 원본과 다름: %s", k.loc)
		}
	}
	return nil
}

// listColumn은 목록 안 내용이 시작하는 열의 더미다.
type listColumn struct{ quote, column int }

// structure는 종류·제목 경로·목록 깊이·언어를 줄의 첫 글자와 대조한다.
func (c *checked) structure() error {
	byStart := map[int]model.Block{}
	underline := map[int]bool{} // Setext 제목의 밑줄
	for i, b := range c.doc.Blocks {
		if r := c.blocks[i]; b.Kind == "heading" && r.end > r.start {
			underline[r.end] = true
		}
		byStart[c.blocks[i].start] = b
	}
	depths := map[int]int{}
	bases := map[int][]int{} // 코드 줄마다 들여쓰기 코드가 시작할 수 있는 열
	var stack []listColumn
	footnote := false // 각주 정의의 들여쓴 내용 안인지
	blank := true
	pending := 0 // 표시만 있는 목록 줄의 깊이. 그 항목의 글은 다음 줄에서 시작한다.
	follows := map[int]bool{}
	for i, line := range c.lines {
		if pending > len(stack) { // 바깥 인용이 끝나 그 항목도 닫혔다.
			pending = 0
		}
		no := i + 1
		quote := quoteRE.FindString(line)
		level := strings.Count(quote, ">")
		width, rest := columns(line[len(quote):])
		if outer, _ := columns(line); level > 0 {
			for len(stack) > 0 && stack[len(stack)-1].quote == 0 && outer < stack[len(stack)-1].column {
				stack = stack[:len(stack)-1]
			}
		}
		for len(stack) > 0 && stack[len(stack)-1].quote > level {
			stack = stack[:len(stack)-1]
		}
		if pending > len(stack) {
			pending = 0
		}
		base := []int{0}
		for _, s := range stack {
			if s.quote == level {
				base = append(base, s.column)
			}
		}
		if rest != "" && width < 4 {
			footnote = noteRE.MatchString(line)
		}
		if footnote {
			base = append(base, 4)
		}
		bases[no] = base
		b, starts := byStart[no]
		marker := markerRE.FindString(rest)
		if rest != "" && !(pending > 0 && marker == "" && width < stack[len(stack)-1].column) {
			if pending > 0 && marker == "" && starts && width >= stack[len(stack)-1].column {
				depths[no], follows[no] = pending, true
			}
			pending = 0
		}
		inCode := c.code[no] && !(starts && marker != "")
		// 빈 항목은 빈 줄이나 덜 들여쓴 줄에서 끝난다.
		if pending > 0 && (rest == "" || marker == "" && width < stack[len(stack)-1].column) {
			stack, pending = stack[:len(stack)-1], 0
		}
		// 수평선, 제목, 각주 정의, HTML 주석은 덜 들여쓰면 목록을 끝낸다.
		ends := hrRE.MatchString(line) && !underline[no] || strings.HasPrefix(rest, "#") ||
			strings.HasPrefix(rest, "<!--") && strings.TrimSpace(commentRE.ReplaceAllString(rest, "")) == "" ||
			strings.HasPrefix(rest, "[^") && noteRE.MatchString(rest)
		if ends && !inCode {
			for len(stack) > 0 && stack[len(stack)-1].quote == level && width < stack[len(stack)-1].column {
				stack = stack[:len(stack)-1]
			}
		}
		if rest == "" || inCode || hrRE.MatchString(line) {
			blank = rest == ""
			continue
		}
		bare := strings.TrimSpace(commentRE.ReplaceAllString(rest, "")) == strings.TrimSpace(marker) && !underline[no]
		item := marker != "" && (starts && b.Kind != "paragraph" || bare)
		if marker == "" && blank || item {
			for len(stack) > 0 && stack[len(stack)-1].quote == level && width < stack[len(stack)-1].column {
				stack = stack[:len(stack)-1]
			}
		}
		for item && marker != "" {
			width += len(marker)
			if !strings.HasSuffix(marker, " ") && !strings.HasSuffix(marker, "\t") {
				width++ // 빈 항목의 내용 열은 표시 다음 칸이다.
			}
			stack = append(stack, listColumn{level, width})
			depths[no]++
			rest = rest[len(marker):]
			marker = markerRE.FindString(rest)
		}
		if depths[no] > 0 && !follows[no] {
			depths[no] = len(stack)
		}
		if item && strings.TrimSpace(rest) == "" {
			pending = len(stack)
		}
		blank = false
	}

	var tableStart int
	var levels []int
	var path []string
	for i, b := range c.doc.Blocks {
		r := c.blocks[i]
		first := c.lines[r.start-1]
		body := first[len(quoteRE.FindString(first)):]
		quoted := quotedRE.MatchString(first) // 목록 표시 뒤의 인용도 인용이다.
		trimmed := strings.TrimLeft(body, " \t")
		marked := markerRE.MatchString(trimmed)
		asItem := marked || follows[r.start]
		valid := (b.Kind == "table_cell" || b.Table == "" && b.Header == "") && b.RowSpan == 0 && b.ColSpan == 0 && !b.Hidden && b.ParagraphDepths == nil &&
			(b.Kind == "code" || b.Language == "") && (b.Kind == "list_item" || b.ListDepth == 0)
		heading := 0
		switch b.Kind {
		case "heading":
			if m := strings.Fields(prefixRE.ReplaceAllString(trimmed, "#")); strings.HasPrefix(strings.TrimLeft(trimmed, "-+* "), "#") && len(m) > 0 {
				h := strings.TrimLeft(trimmed, "-+* ")
				heading = len(h) - len(strings.TrimLeft(h, "#"))
			} else if r.end > r.start && setextRE.MatchString(c.lines[r.end-1]) {
				heading = 2
				if strings.Contains(c.lines[r.end-1], "=") {
					heading = 1
				}
			}
			valid = valid && heading > 0 && !quoted
		case "list_item":
			valid = valid && asItem && b.ListDepth == depths[r.start]
		case "quote":
			valid = valid && quoted
		case "paragraph", "footnote":
			// 링크 정의에 이어진 줄은 목록처럼 보여도 문단이다.
			valid = valid && !quoted && (!marked || r.start > 1 && c.ignored[r.start-1])
		case "frontmatter":
			valid = valid && r.start == 1 && r.end > 2 && i == 0 && strings.TrimRight(first, " \t") == "---" &&
				slices.Contains([]string{"---", "..."}, strings.TrimRight(c.lines[r.end-1], " \t")) &&
				b.Text == c.join(2, r.end-1)
		case "code":
			valid = valid && c.codeBlock(b, r, bases[r.start])
		case "table_cell":
			header := ""
			if r.start < len(c.lines) && delimRE.MatchString(c.lines[r.start]) && !c.covered[r.start+1] {
				tableStart = r.start
				header = "col"
			}
			valid = valid && tableStart > 0 && b.Header == header && b.Table == fmt.Sprintf("L%d", tableStart)
		default:
			valid = false
		}
		if !valid {
			return fmt.Errorf("블록의 종류·깊이·글이 원본 줄과 다름: %s %s", b.Loc, b.Kind)
		}
		for heading > 0 && len(levels) > 0 && levels[len(levels)-1] >= heading {
			levels, path = levels[:len(levels)-1], path[:len(path)-1]
		}
		if !slices.Equal(b.Headings, path) {
			return fmt.Errorf("제목 경로가 다름: %s", b.Loc)
		}
		if heading > 0 {
			levels, path = append(levels, heading), append(path, b.Text)
		}
	}
	return nil
}

// codeBlock은 코드의 모든 줄이 원본 줄에서 같은 폭의 들여쓰기만 뺀 것인지 본다.
func (c *checked) codeBlock(b model.Block, r rec, bases []int) bool {
	first := c.lines[r.start-1]
	head := prefixRE.FindString(first)
	quotes := len(quoteRE.FindString(first))
	opening := first[len(head):]
	text := strings.Split(b.Text, "\n")
	dedent := func(line string, cols int) (int, string) {
		for range strings.Count(first[:quotes], ">") {
			if rest, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), ">"); ok {
				line = strings.TrimPrefix(rest, " ")
			}
		}
		width, rest := columns(line)
		return max(width-cols, 0), rest
	}
	match := func(from, count, cols int) bool {
		if count == 0 {
			return b.Text == ""
		}
		if len(text) != count {
			return false
		}
		for k, t := range text {
			wantWidth, want := dedent(c.lines[from+k-1], cols)
			width, got := columns(t)
			if got != want || want != "" && width != wantWidth {
				return false
			}
		}
		return true
	}

	fenced := func(m []string) bool {
		if b.Language != strings.Trim(m[2], " \t") {
			return false
		}
		cols, _ := columns(strings.Repeat(" ", len(head)-quotes) + "x")
		last := c.lines[r.end-1]
		tail := strings.TrimSpace(last[len(quoteRE.FindString(last)):])
		closed := r.end > r.start && strings.HasPrefix(tail, m[1]) && strings.Trim(tail, m[1][:1]) == "" &&
			strings.Count(quoteRE.FindString(last), ">") == strings.Count(quoteRE.FindString(first), ">")
		outer := 0
		for _, base := range bases {
			if base <= cols {
				outer = max(outer, base)
			}
		}
		if strings.TrimSpace(head[quotes:]) != "" { // 목록 표시 줄에서 연 펜스
			outer = cols
		}
		if width, _ := columns(last[len(quoteRE.FindString(last)):]); width >= outer+4 {
			closed = false
		}
		unclosed := c.hasGap(b.Loc, "corrupt", "닫히지 않은 코드 펜스")
		if closed == unclosed {
			return false
		}
		if closed {
			return match(r.start+1, r.end-r.start-1, cols)
		}
		return match(r.start+1, r.end-r.start, cols)
	}
	if m := fenceRE.FindStringSubmatch(opening); m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`")) && fenced(m) {
		return true
	}
	if b.Language != "" {
		return false
	}
	// 들여쓰기 코드: 바깥 목록(또는 각주)의 내용 열에서 4칸을 더 들인 곳부터다.
	for _, base := range bases {
		if width, _ := columns(first[quotes:]); width >= base+4 && match(r.start, r.end-r.start+1, base+4) {
			return true
		}
	}
	return false
}

// textValues는 블록 본문에 대응하는 원본 값과 주석 위치만 모은다.
func (c *checked) textValues(r rec, m mask) (linkValues, bool) {
	var links linkValues
	comment := false
	done := map[[2]string]bool{}
	for no := r.start; no <= r.end; no++ {
		comment = comment || len(c.comments[no-1]) > 0
		for _, j := range c.valuesAt[no] {
			if c.values[j].col != r.col {
				continue
			}
			// 같은 링크가 여러 번 나올 수 있으므로 주소·표기는 중복도 센다.
			switch c.kinds[j] {
			case "link":
				links.urls = append(links.urls, c.doc.SourceValues[j].Value)
				continue
			case "link_markup":
				if links.markup == nil {
					links.markup = make(map[string]int)
				}
				links.markup[c.doc.SourceValues[j].Value]++
				continue
			}
			if key := [2]string{c.kinds[j], c.doc.SourceValues[j].Value}; !done[key] {
				done[key] = true
				switch key[0] {
				case "image", "link_ref":
					links.raw = append(links.raw, key[1])
				case "link_title":
					links.titles = append(links.titles, key[1])
				case "footnote":
					markValue(m, key[0], key[1])
				}
			}
		}
		for _, j := range c.gapsAt[no] {
			if c.gaps[j].start == no && strings.HasPrefix(c.doc.Gaps[j].Detail, "닫히지 않은 HTML") {
				comment = true
				// 블록 맨 앞의 여는 표시만 제거된다. 인라인·코드의 표시는 글이다.
				line := c.lines[no-1]
				pos := len(prefixRE.FindString(line))
				for _, s := range c.comments[no-1] {
					if s.from != pos {
						break
					}
					pos = len(line) - len(strings.TrimLeft(line[s.to:], " \t"))
				}
				if r.col == 0 && strings.HasPrefix(line[pos:], "<!--") {
					start := c.starts[no-1] - c.starts[r.start-1] + pos
					m.bytes(start, start+4)
				}
			}
		}
	}
	return links, comment
}

// text는 블록 글이 그 줄들에서 문법 기호와 기록된 원본 값만 빼고 만들어지는지 본다.
func (c *checked) text() error {
	for i, b := range c.doc.Blocks {
		if b.Kind == "code" || b.Kind == "frontmatter" {
			continue
		}
		r := c.blocks[i]
		want := b.Text
		raw := c.join(r.start, r.end)
		if b.Kind == "table_cell" {
			line := c.lines[r.start-1]
			row := cells(line)
			// 문단에 이어진 줄이 표 머리가 되면 목록 표시처럼 보이는 것도 글이다.
			if plain := rowCells(line[len(quoteRE.FindString(line)):]); r.col <= len(plain) && strings.HasSuffix(plain[0], want) && r.col == 1 {
				row = plain
			}
			if r.col > len(row) {
				return fmt.Errorf("표에 없는 열: %s", b.Loc)
			}
			raw = row[r.col-1]
		}
		m := newMask(raw)
		links, comment := c.textValues(r, m)
		marked := len(links.urls)+len(links.raw)+len(links.markup) > 0
		if b.Kind == "table_cell" {
			if r.col == 1 {
				m.bytes(0, len(containerRE.FindString(raw)))
			}
			for _, s := range c.comments[r.start-1] {
				m.every(c.lines[r.start-1][s.from:s.to], 0)
			}
		} else {
			at := 0
			for no := r.start; no <= r.end; no++ {
				line := c.lines[no-1]
				m.bytes(at, at+len(prefixRE.FindString(line)))
				m.bytes(at+len(strings.TrimRight(line, " \t")), at+len(line)+1)
				m.bytes(at, at+len(line)-len(strings.TrimLeft(line, " \t")))
				for _, s := range c.comments[no-1] {
					m.bytes(at+s.from, at+s.to)
				}
				// 한 줄 ATX 제목에서 공백으로 구분한 마지막 # 묶음만 닫는 표시다.
				if b.Kind == "heading" && r.start == r.end {
					if tail := closingHashesRE.FindStringIndex(line); tail != nil {
						m.bytes(at+tail[0], at+tail[1])
					}
				}
				if b.Kind == "heading" && no == r.end && no > r.start {
					m.bytes(at, at+len(line))
				}
				at += len(line) + 1
			}
		}
		if marked && !links.mark(m) {
			return fmt.Errorf("링크 표기와 주소가 원본과 다름: %s", b.Loc)
		}
		if marked || comment {
			m.trimEdges()
		}
		src, skip := m.runes()
		// 원본에 링크·주석이 없으면 줄마다 글이 그대로 이어져 있어야 한다.
		if !marked && b.Kind != "table_cell" && !strings.Contains(raw, "<!--") {
			rest := raw
			for _, line := range strings.Split(want, "\n") {
				k := strings.Index(rest, line)
				if k < 0 {
					return fmt.Errorf("블록 글이 원본과 다름: %s", b.Loc)
				}
				rest = rest[k+len(line):]
			}
		}
		if !align(src, []rune(want), skip) {
			// 표 칸 양끝은 rowCells에서 이미 다듬었다. 남은 공백은 본문이다.
			if marked || comment || b.Kind == "table_cell" {
				return fmt.Errorf("블록 글이 원본과 다름: %s", b.Loc)
			}
			for k, ch := range src {
				skip[k] = skip[k] || ch == ' ' || ch == '\t' || ch == '\n'
			}
			if !align(src, []rune(want), skip) {
				return fmt.Errorf("블록 글이 원본과 다름: %s", b.Loc)
			}
			if !sameWords(src, skip, want) {
				return fmt.Errorf("블록 글의 공백이 원본과 다름: %s", b.Loc)
			}
		}
		if want != "" {
			lines := strings.Split(want, "\n")
			last := r.end
			if b.Kind == "heading" && r.end > r.start {
				last--
			}
			if !shares(c.lines[r.start-1], lines[0]) || !shares(c.lines[last-1], lines[len(lines)-1]) {
				return fmt.Errorf("위치 범위의 처음이나 끝 줄에 글이 없음: %s", b.Loc)
			}
		}
	}
	return nil
}

func shares(line, text string) bool {
	return strings.TrimSpace(text) == "" || strings.ContainsFunc(text, func(r rune) bool { return strings.ContainsRune(line, r) })
}

// sameWords는 text의 낱말이 원본에도 낱말 경계를 지켜 있는지 본다.
func sameWords(src []rune, skip []bool, text string) bool {
	joined := " " + strings.Join(strings.Fields(string(src)), " ") + " "
	words := strings.Fields(text)
	for i, w := range words {
		if i == 0 || i == len(words)-1 {
			continue
		}
		if !strings.Contains(joined, " "+w+" ") {
			return false
		}
	}
	return true
}

// required는 원본의 글자가 빠짐없이 블록·누락·원본 값에 있는지 위치로 확인한다.
func (c *checked) required() error {
	// 같은 줄에서 시작하는 블록(표 칸)의 글을 이어, 여러 줄 블록은 순서대로 찾아 간다.
	type held struct {
		text []rune
		at   int
	}
	starts := map[int]int{} // 줄 → 그 줄을 덮는 블록의 시작 줄
	texts := map[int]*strings.Builder{}
	for i, b := range c.doc.Blocks {
		r := c.blocks[i]
		if texts[r.start] == nil {
			texts[r.start] = &strings.Builder{}
		}
		texts[r.start].WriteString(b.Text + "\n")
		for no := r.start; no <= r.end; no++ {
			starts[no] = r.start
		}
	}
	groups := map[int]*held{}
	// 원본 값은 블록 시작 줄마다 한 번만 모은다. 블록 밖의 값은 그 줄에 둔다.
	marks := map[int][][2]string{}
	seen := map[int]map[[2]string]bool{}
	for j, r := range c.values {
		at := r.start
		if start, ok := starts[at]; ok {
			at = start
		}
		key := [2]string{c.kinds[j], c.doc.SourceValues[j].Value}
		if seen[at] == nil {
			seen[at] = map[[2]string]bool{}
		}
		if !seen[at][key] {
			seen[at][key] = true
			marks[at] = append(marks[at], key)
		}
	}
	for i, line := range c.lines {
		no := i + 1
		if c.code[no] || c.ignored[no] {
			continue // 코드는 codeBlock이, 통째로 보고한 줄은 gapRows가 글자까지 봤다.
		}
		m := newMask(line)
		m.bytes(0, len(prefixRE.FindString(line)))
		for _, s := range c.comments[i] {
			m.bytes(s.from, s.to)
		}
		for _, j := range c.gapsAt[no] {
			detail := c.doc.Gaps[j].Detail
			switch {
			case strings.HasPrefix(detail, "닫히지 않은 HTML"):
				m.every("<!--", 0)
			case strings.HasPrefix(detail, "표의 열 수를 넘는 칸: "):
				m.every(strings.TrimPrefix(detail, "표의 열 수를 넘는 칸: "), 0)
			}
		}
		at := no
		if start, ok := starts[no]; ok {
			at = start
		}
		for _, key := range marks[at] {
			markValue(m, key[0], key[1])
		}
		h := &held{}
		if start, ok := starts[no]; ok {
			if groups[start] == nil {
				groups[start] = &held{text: []rune(texts[start].String())}
			}
			h = groups[start]
		}
		// 표시되지 않은 글자를 순서대로 블록 글에서 찾는다.
		for k, ch := range line {
			if m.skip[k] || !significant(ch) {
				continue
			}
			for h.at < len(h.text) && h.text[h.at] != ch {
				h.at++
			}
			if h.at == len(h.text) {
				return fmt.Errorf("원본 %d번 줄의 글이 결과에 없음", no)
			}
			h.at++
		}
	}
	return nil
}

// counts는 있어야 하는 누락, 제외 수, 상태를 확인한다.
func (c *checked) counts() error {
	d := c.doc
	want := map[string]int{}
	for i, line := range c.lines {
		no := i + 1
		covered := c.covered[no] || c.ignored[no]
		covered = covered || len(c.gapsAt[no]) > 0
		switch {
		case covered:
		case strings.TrimSpace(line) == "":
			want["blank_line"]++
		case delimRE.MatchString(line) && strings.ContainsAny(line, "|:"):
			want["table_separator"]++
		case hrRE.MatchString(line):
			want["hr"]++
		}
	}
	// 닫힌 주석은 글로 남았거나 제외로 세어야 한다.
	kept := 0
	for _, b := range d.Blocks {
		if b.Kind != "code" && b.Kind != "frontmatter" {
			kept += len(commentRE.FindAllString(hideTicks(b.Text), -1))
		}
	}
	for _, g := range d.Gaps {
		if strings.HasPrefix(g.Detail, "Raw HTML: ") || strings.HasPrefix(g.Detail, "쓰이지 않은") {
			kept += len(commentRE.FindAllString(g.Detail, -1))
		}
	}
	if n := len(c.opened) - kept; n > 0 {
		want["#comment"] = n
	}
	if len(want) != len(d.Ignored) {
		return fmt.Errorf("제외 항목이 다름: 원본 %v, 결과 %v", want, d.Ignored)
	}
	for k, n := range want {
		if d.Ignored[k] != n {
			return fmt.Errorf("제외 항목이 다름: 원본 %v, 결과 %v", want, d.Ignored)
		}
	}
	for i, b := range d.Blocks {
		r := c.blocks[i]
		if r.col > 0 && codeCrossesPipe(c.lines[r.start-1]) && !slices.ContainsFunc(d.Gaps, func(g model.Gap) bool {
			return strings.HasPrefix(g.Detail, "표 안 코드의") && strings.HasPrefix(g.Loc, fmt.Sprintf("L%d-", r.start))
		}) {
			return fmt.Errorf("표 안 코드의 | 누락이 없음: %s", b.Loc)
		}
	}
	// 닫히지 않은 주석은 보고해야 한다.
	for i, line := range c.lines {
		if c.code[i+1] {
			continue
		}
		rest := commentRE.ReplaceAllString(line, "")
		k := strings.Index(rest, "<!--")
		if k < 0 {
			continue
		}
		from := i
		for from > 0 && strings.TrimSpace(c.lines[from-1]) != "" {
			from--
		}
		if (strings.Count(c.join(from+1, i+1), "`")-strings.Count(rest[k:], "`"))%2 == 0 &&
			!strings.Contains(c.join(i+1, len(c.lines)), "-->") &&
			!c.hasGap(fmt.Sprintf("L%d-L%d", i+1, i+1), "corrupt", "닫히지 않은 HTML 주석: "+line) {
			return fmt.Errorf("원본 %d번 줄의 닫히지 않은 주석 누락이 없음", i+1)
		}
	}
	status := "ok"
	if len(d.Gaps) > 0 {
		status = "partial"
	}
	if d.Status != status || len(d.Blocks) == 0 && len(d.Gaps) == 0 {
		return fmt.Errorf("상태가 다름: %q", d.Status)
	}
	return nil
}
