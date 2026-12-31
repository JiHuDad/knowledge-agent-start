package markdown

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"kl/internal/model"
)

// Markdown 문법 해석은 goldmark가 한다. 이 파일은 AST를 블록·누락으로 옮기고,
// goldmark가 AST에 남기지 않는 것(표의 초과 칸, 쓰이지 않은 각주)을 챙긴다.

var (
	commentRE = regexp.MustCompile(`(?s)<!--(>|->|.*?-->)`) // <!--> 도 CommonMark의 주석이다.
	markerRE  = regexp.MustCompile(`^[ \t>]*(([-+*]|[0-9]{1,9}[.)])([ \t]+|$))+`)
	yamlKeyRE = regexp.MustCompile(`^[^\s\-#!\[>*|<` + "`" + `][^:]*:(\s|$)`)
)

var (
	linkEndKey   = []byte("kl-link-end")
	linkLabelKey = []byte("kl-link-label-end")
	unusedKey    = parser.NewContextKey()
)

// linkRecorder는 goldmark 링크 해석기가 만든 링크에 닫는 위치를 적어 둔다.
type linkRecorder struct{ parser.InlineParser }

func (r linkRecorder) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	_, before := block.Position()
	n := r.InlineParser.Parse(parent, block, pc)
	switch n.(type) {
	case *ast.Link, *ast.Image:
		_, after := block.Position()
		n.SetAttribute(linkLabelKey, before.Start)
		n.SetAttribute(linkEndKey, after.Start)
	}
	return n
}

func (r linkRecorder) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if c, ok := r.InlineParser.(parser.CloseBlocker); ok {
		c.CloseBlock(parent, block, pc)
	}
}

// unusedFootnotes는 각주 확장이 참조 없는 정의를 지우기 전에 떼어 둔다.
type unusedFootnotes struct{}

func (unusedFootnotes) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	var unused []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if f, ok := n.(*east.Footnote); ok && entering && f.Index < 0 {
			unused = append(unused, f)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range unused {
		n.Parent().RemoveChild(n.Parent(), n)
	}
	pc.Set(unusedKey, unused)
}

func newParser() parser.Parser {
	inline := parser.DefaultInlineParsers()
	link := parser.NewLinkParser()
	for i := range inline {
		if inline[i].Value == link {
			inline[i].Value = linkRecorder{link}
		}
	}
	p := parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(inline...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
		parser.WithASTTransformers(util.Prioritized(unusedFootnotes{}, 0)),
	)
	return goldmark.New(
		goldmark.WithParser(p),
		goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.Linkify,
			extension.TaskList, extension.Footnote),
	).Parser()
}

type blockRec struct {
	start, end, col int
	noteIndex       int
	level           int // 제목 단계. 제목이 아니면 0
	block           model.Block
}

type gapRec struct {
	start, end, col int
	gap             model.Gap
}

type valueRec struct {
	start int
	value model.SourceValue
}

type converter struct {
	lines    []string // 원본 줄(BOM·줄바꿈 정규화 뒤)
	src      []byte   // 해석한 글. 줄 앞의 주석만 지웠고 줄 수는 원본과 같다.
	starts   []int    // src의 줄 시작 위치
	blocks   []blockRec
	gaps     []gapRec
	values   []valueRec
	comments int              // 글에서 걷어낸 주석 수
	stripped []int            // 줄 앞에서 지운 주석의 줄 번호
	used     map[string]bool  // 쓰인 링크 참조 이름
	parents  map[int][]string // Goldmark 각주 번호 → 참조한 블록
	defs     []*ast.LinkReferenceDefinition
}

func locRange(start, end int) string { return fmt.Sprintf("L%d-L%d", start, end) }

func (c *converter) line(offset int) int {
	i, found := slices.BinarySearch(c.starts, offset)
	if !found {
		i--
	}
	return i + 1
}

func (c *converter) raw(start, end int) string { return strings.Join(c.lines[start-1:end], "\n") }

func (c *converter) gap(start, end int, loc, reason, detail string) {
	col := 0
	if _, after, ok := strings.Cut(loc, "/c["); ok {
		col, _ = strconv.Atoi(strings.TrimSuffix(after, "]"))
	}
	c.gaps = append(c.gaps, gapRec{start, end, col, model.Gap{Loc: loc, Reason: reason, Detail: detail}})
}

func (c *converter) value(start int, loc, kind, value string) {
	c.values = append(c.values, valueRec{start, model.SourceValue{Source: loc + "/" + kind, Value: value}})
}

func lineStarts(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// frontmatterEnd는 frontmatter의 닫는 줄 번호(0부터)를 낸다. 없으면 0이다.
// 첫 줄이 단독 수평선인 문서와 가르려고 바로 다음 줄부터 YAML 키가 있어야 한다.
func frontmatterEnd(lines []string) int {
	if len(lines) < 3 || strings.TrimRight(lines[0], " \t") != "---" || strings.TrimSpace(lines[1]) == "" {
		return 0
	}
	key := false
	for i := 1; i < len(lines); i++ {
		t := strings.TrimRight(lines[i], " \t")
		if t == "---" || t == "..." {
			if key {
				return i
			}
			return 0
		}
		if !key && t != "" && !strings.HasPrefix(t, "#") {
			if !yamlKeyRE.MatchString(t) {
				return 0
			}
			key = true
		}
	}
	return 0
}

type edit struct{ start, end int }

// 인용·목록이 끝나면 닫는 표시가 없어도 HTML 블록이 끝난다.
func commentEnd(h *ast.HTMLBlock) int {
	end := h.Lines().At(h.Lines().Len() - 1).Stop
	if h.HasClosure() {
		end = max(end, h.ClosureLine.Stop)
	}
	return end
}

// stripComments는 주석 뒤 같은 줄에 글이 있는 HTML 블록에서 주석만 지울 구간을 낸다.
// 그래야 그 글이 Markdown으로 해석된다. 주석만 있는 줄은 빈 줄로 바꾸면 앞의 코드나
// 각주에 붙을 수 있으므로 건드리지 않는다.
func (c *converter) stripComments(doc ast.Node) (edits []edit) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		h, ok := n.(*ast.HTMLBlock)
		if !ok || !entering || !c.commentBlock(h) {
			return ast.WalkContinue, nil
		}
		var found []edit
		var lines []int
		at, end := h.Pos(), commentEnd(h)
		for bytes.HasPrefix(c.src[at:end], []byte("<!--")) {
			stop := at + 4 // 닫히지 않은 주석: 여는 기호만 지우고 뒤 글은 살린다.
			i := bytes.Index(c.src[at+2:end], []byte("-->"))
			if i < 0 && len(found) > 0 {
				// 앞 주석으로 블록이 끝났다. 다음 주석의 범위는 재파싱 후 확인한다.
				break
			}
			if i >= 0 {
				stop = at + 2 + i + 3
				lines = append(lines, c.line(at))
			} else {
				no := c.line(at)
				c.gap(no, no, locRange(no, no), "corrupt", "닫히지 않은 HTML 주석: "+c.lines[no-1])
			}
			for stop < end && (c.src[stop] == ' ' || c.src[stop] == '\t') {
				stop++
			}
			found = append(found, edit{at, stop})
			at = stop
			if i < 0 {
				edits = append(edits, found...)
				return ast.WalkContinue, nil
			}
		}
		if at < end && c.src[at] != '\n' {
			edits = append(edits, found...)
			c.stripped = append(c.stripped, lines...)
		}
		return ast.WalkContinue, nil
	})
	// 각주 등은 AST 순서와 원본 순서가 다를 수 있다.
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.start, b.start) })
	return edits
}

func (c *converter) commentBlock(h *ast.HTMLBlock) bool {
	at := h.Pos()
	return h.HTMLBlockType == ast.HTMLBlockType2 && h.Lines().Len() > 0 && at >= 0 && bytes.HasPrefix(c.src[at:], []byte("<!--"))
}

// cut은 edits 구간을 지우되 줄바꿈은 남긴다.
func cut(src []byte, edits []edit) []byte {
	out := make([]byte, 0, len(src))
	at := 0
	for _, e := range edits {
		out = append(out, src[at:e.start]...)
		out = append(out, bytes.Repeat([]byte{'\n'}, bytes.Count(src[e.start:e.end], []byte{'\n'}))...)
		at = e.end
	}
	return append(out, src[at:]...)
}

func parse(ctx context.Context, src string, doc *model.Document) error {
	src = strings.TrimPrefix(src, "\ufeff")
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	if src == "" {
		return nil
	}
	c := &converter{parents: map[int][]string{}, lines: strings.Split(strings.TrimSuffix(src, "\n"), "\n"), used: map[string]bool{}}
	parsed := slices.Clone(c.lines)
	if end := frontmatterEnd(c.lines); end > 0 {
		c.blocks = append(c.blocks, blockRec{start: 1, end: end + 1, block: model.Block{
			Loc: locRange(1, end+1), Kind: "frontmatter", Text: strings.Join(c.lines[1:end], "\n"),
		}})
		clear(parsed[:end+1])
	}
	c.src = []byte(strings.Join(parsed, "\n") + "\n")

	md := newParser()
	var tree ast.Node
	var pc parser.Context
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.starts = lineStarts(c.src)
		pc = parser.NewContext()
		tree = md.Parse(text.NewReader(c.src), parser.WithContext(pc))
		edits := c.stripComments(tree)
		if len(edits) == 0 {
			break
		}
		c.src = cut(c.src, edits)
	}

	if err := c.walk(ctx, tree, scope{}); err != nil {
		return err
	}
	unused, _ := pc.Get(unusedKey).([]ast.Node)
	for _, n := range unused {
		start := c.line(n.Pos())
		end := max(start, c.lastLine(n))
		c.gap(start, end, locRange(start, end), "unsupported", "쓰이지 않은 각주 정의: "+c.raw(start, end))
	}
	c.definitions()
	c.unclosedComments()
	for _, no := range c.stripped {
		if !slices.ContainsFunc(c.gaps, func(g gapRec) bool { return c.holdsLines(g) && g.start <= no && no <= g.end }) {
			c.comments++
		}
	}
	c.leftovers()
	c.finish(doc)
	return nil
}

func (c *converter) lastLine(n ast.Node) (last int) {
	_ = ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && n.Type() == ast.TypeBlock && n.Lines().Len() > 0 {
			last = max(last, c.line(n.Lines().At(n.Lines().Len()-1).Start))
		}
		return ast.WalkContinue, nil
	})
	return last
}

type scope struct {
	quote, list int
	item        bool   // 목록 항목의 첫 글 자리
	footnote    string // 아직 기록하지 않은 각주 이름
	noteIndex   int
	indent      int // 바깥 목록·각주의 내용이 시작하는 열
}

func (c *converter) walk(ctx context.Context, n ast.Node, s scope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch v := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		kind, depth := "paragraph", 0
		switch {
		case s.item:
			kind, depth = "list_item", s.list
		case s.quote > 0:
			kind = "quote"
		case s.noteIndex > 0:
			kind = "footnote"
		}
		c.textBlock(n, s, kind, depth, 0)
	case *ast.Heading:
		if s.quote > 0 {
			c.textBlock(n, s, "quote", 0, 0)
		} else {
			c.textBlock(n, s, "heading", 0, v.Level)
		}
	case *ast.FencedCodeBlock:
		c.fence(v, s.indent)
	case *ast.CodeBlock:
		if v.Lines().Len() > 0 {
			start := c.line(v.Lines().At(0).Start)
			end := c.line(v.Lines().At(v.Lines().Len() - 1).Start)
			c.code(start, end, c.codeText(v), "")
		}
	case *ast.HTMLBlock:
		c.htmlBlock(v)
	case *east.Table:
		c.table(v)
	case *ast.LinkReferenceDefinition:
		c.defs = append(c.defs, v)
	default:
		switch n := n.(type) {
		case *ast.Blockquote:
			s.quote++
		case *ast.ListItem:
			s.list++
			s.indent += n.Offset
		case *east.Footnote:
			s.noteIndex, s.footnote = n.Index, string(n.Ref)
			s.indent += 4
		}
		_, isItem := n.(*ast.ListItem)
		first := true
		for child := n.FirstChild(); child != nil; child = child.NextSibling() {
			next := s
			next.item = isItem && first
			if _, def := child.(*ast.LinkReferenceDefinition); !def {
				first = false
			}
			if err := c.walk(ctx, child, next); err != nil {
				return err
			}
			if s.footnote != "" && c.footnoteMark(n, s.footnote) {
				s.footnote = ""
			}
		}
	}
	return nil
}

// footnoteMark는 각주 정의의 첫 줄에서 만든 블록에 각주 이름을 원본 값으로 남긴다.
func (c *converter) footnoteMark(n ast.Node, name string) bool {
	start := c.line(n.Pos())
	for _, b := range c.blocks {
		if b.start == start {
			c.value(start, b.block.Loc, "footnote", "[^"+name+"]:")
			return true
		}
	}
	return false
}

func (c *converter) textBlock(n ast.Node, s scope, kind string, depth, level int) {
	lines := n.Lines()
	if lines.Len() == 0 {
		return
	}
	start := c.line(lines.At(0).Start)
	end := c.line(lines.At(lines.Len() - 1).Start)
	if level > 0 && !strings.Contains(string(c.src[c.starts[start-1]:lines.At(0).Start]), "#") {
		end++ // Setext 제목의 밑줄
	}
	loc := locRange(start, end)
	before := len(c.values)
	body := c.inline(n, start, end, loc)
	if body == "" && len(c.values) == before { // 주석뿐인 문단
		return
	}
	c.blocks = append(c.blocks, blockRec{start: start, end: end, level: level, noteIndex: s.noteIndex,
		block: model.Block{Loc: loc, Kind: kind, Text: body, ListDepth: depth}})
}

func external(url string) bool {
	u := strings.ToLower(url)
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//")
}

// inline은 블록의 원문에서 링크·그림 표기와 주석만 걷어낸 글을 낸다.
// 강조 표시, 코드 구간, 이스케이프는 원문 그대로 둔다.
func (c *converter) inline(n ast.Node, start, end int, loc string) string {
	var edits []edit
	_ = ast.Walk(n, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := child.(type) {
		case *east.FootnoteLink:
			refs := c.parents[v.Index]
			if len(refs) == 0 || refs[len(refs)-1] != loc {
				c.parents[v.Index] = append(refs, loc)
			}
		case *ast.Link:
			edits = append(edits, c.link(v, v.Destination, v.Title, v.Reference != nil, false, start, end, loc)...)
			if v.Reference != nil {
				c.used[util.ToLinkReference(v.Reference.Value)] = true
			}
		case *ast.Image:
			edits = append(edits, c.link(v, v.Destination, v.Title, v.Reference != nil, true, start, end, loc)...)
			if v.Reference != nil {
				c.used[util.ToLinkReference(v.Reference.Value)] = true
			}
		case *ast.AutoLink:
			label := string(v.Label(c.src))
			if at := v.Pos(); at >= 0 && at < len(c.src) && c.src[at] == '<' {
				edits = append(edits, edit{at, at + 1}, edit{at + 1 + len(label), at + 2 + len(label)})
			}
			if external(string(v.URL(c.src))) || strings.HasPrefix(label, "www.") {
				c.value(start, loc, "link", label)
				c.gap(start, end, loc, "external_ref", "외부 링크: "+label)
			}
		case *ast.RawHTML:
			var raw []byte
			for i := range v.Segments.Len() {
				seg := v.Segments.At(i)
				raw = append(raw, seg.Value(c.src)...)
			}
			if bytes.HasPrefix(raw, []byte("<!--")) && bytes.HasSuffix(raw, []byte("-->")) {
				c.comments++
				for i := range v.Segments.Len() {
					seg := v.Segments.At(i)
					edits = append(edits, edit{seg.Start, seg.Stop})
				}
			} else {
				c.value(start, loc, "html", string(raw))
				c.gap(start, end, loc, "unsupported", "Raw HTML: "+string(raw))
			}
		}
		return ast.WalkContinue, nil
	})
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.start, b.start) })

	var out []string
	next := 0 // 아직 지나지 않은 첫 edit
	lines := n.Lines()
	for i := range lines.Len() {
		seg := lines.At(i)
		var b strings.Builder
		at := seg.Start
		for next < len(edits) && edits[next].end <= at {
			next++
		}
		for j := next; j < len(edits) && edits[j].start < seg.Stop; j++ {
			if edits[j].start > at {
				b.Write(c.src[at:edits[j].start])
			}
			at = max(at, edits[j].end)
		}
		if at < seg.Stop {
			b.Write(c.src[at:seg.Stop])
		}
		if t := strings.Trim(b.String(), " \t\n"); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

// link는 링크·그림의 원본 값과 누락을 적고 표시 글에서 지울 표기 구간을 낸다.
func (c *converter) link(n ast.Node, dest, title []byte, reference, image bool, start, end int, loc string) []edit {
	labelEnd, ok1 := n.AttributeString(string(linkLabelKey))
	stop, ok2 := n.AttributeString(string(linkEndKey))
	if !ok1 || !ok2 {
		return nil // 표기를 그대로 둔다.
	}
	from, mid, to := n.Pos(), labelEnd.(int), stop.(int)
	open := 1
	if image {
		open = 2
	}
	raw := string(c.src[from:to])
	if len(title) > 0 {
		c.value(start, loc, "link_title", string(title))
	}
	if image {
		c.value(start, loc, "image", raw)
		if reference {
			c.value(start, loc, "image_url", string(dest))
		}
		c.gap(start, end, loc, "image", "이미지: "+raw)
	} else {
		if len(dest) > 0 {
			c.value(start, loc, "link", string(dest))
		}
		if reference || len(dest) == 0 { // 주소가 비어 있으면 표기 전체를 남긴다.
			c.value(start, loc, "link_ref", raw)
		} else {
			// 같은 블록에 여러 링크가 있어도 정렬 후 표시 글과 주소의 짝이 남는다.
			c.value(start, loc, "link_markup", raw)
		}
		if external(string(dest)) {
			c.gap(start, end, loc, "external_ref", "외부 링크: "+string(dest))
		}
	}
	return []edit{{from, from + open}, {mid, to}}
}

func (c *converter) codeText(n ast.Node) string {
	var b strings.Builder
	lines := n.Lines()
	for i := range lines.Len() {
		seg := lines.At(i)
		b.Write(seg.Value(c.src))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (c *converter) code(start, end int, body, language string) {
	c.blocks = append(c.blocks, blockRec{start: start, end: end,
		block: model.Block{Loc: locRange(start, end), Kind: "code", Text: body, Language: language}})
}

var fenceRE = regexp.MustCompile("^([ \t>]*)(`{3,}|~{3,})[ \t]*$")

func (c *converter) fence(n *ast.FencedCodeBlock, indent int) {
	start := c.line(n.Pos())
	open := string(c.src[n.Pos() : c.starts[start]-1]) // 여는 줄의 펜스부터
	mark := open[:len(open)-len(strings.TrimLeft(open, open[:1]))]
	last := start
	if k := n.Lines().Len(); k > 0 {
		last = c.line(n.Lines().At(k - 1).Start)
	}
	closed := false
	if last < len(c.lines) {
		m := fenceRE.FindStringSubmatch(c.lines[last])
		head := string(c.src[c.starts[start-1]:n.Pos()])
		// 바깥 목록보다 덜 들여쓴 줄은 닫는 펜스가 아니라 다음 블록이다.
		closed = m != nil && strings.HasPrefix(m[2], mark) && strings.Count(m[1], ">") == strings.Count(head, ">") &&
			(strings.Contains(head, ">") || len(m[1]) >= indent && len(m[1]) < indent+4 && !strings.HasPrefix(m[1], "\t"))
	}
	end := last
	if closed {
		end++
	}
	info := ""
	if n.Info != nil {
		info = string(n.Info.Segment.Value(c.src))
	}
	c.code(start, end, c.codeText(n), info)
	if !closed {
		c.gap(start, end, locRange(start, end), "corrupt", "닫히지 않은 코드 펜스")
	}
}

func (c *converter) htmlBlock(n *ast.HTMLBlock) {
	if n.Lines().Len() == 0 {
		return
	}
	if c.commentBlock(n) { // 주석뿐인 블록
		for _, m := range commentRE.FindAllIndex(c.src[n.Pos():commentEnd(n)], -1) {
			c.stripped = append(c.stripped, c.line(n.Pos()+m[0]))
		}
		return
	}
	start := c.line(n.Lines().At(0).Start)
	end := c.line(n.Lines().At(n.Lines().Len() - 1).Start)
	if n.HasClosure() {
		end = max(end, c.line(n.ClosureLine.Start))
	}
	loc := locRange(start, end)
	c.value(start, loc, "html", c.raw(start, end))
	c.gap(start, end, loc, "unsupported", "Raw HTML: "+c.raw(start, end))
}

// pieces는 표 한 줄을 GFM 규칙(이스케이프하지 않은 모든 |)으로 나눈다.
func pieces(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	row = strings.TrimSuffix(row, "|")
	var out []string
	from := 0
	for i := 0; i < len(row); i++ {
		if row[i] == '|' && (i == 0 || row[i-1] != '\\') {
			out = append(out, strings.TrimSpace(row[from:i]))
			from = i + 1
		}
	}
	if from < len(row) {
		out = append(out, strings.TrimSpace(row[from:]))
	}
	return out
}

// openTicks는 칸 안에서 닫히지 않은 백틱 묶음의 길이를 낸다. 없으면 0이다.
func openTicks(cell string) (open int) {
	for i := 0; i < len(cell); {
		if cell[i] != '`' {
			if cell[i] == '\\' && open == 0 {
				i++
			}
			i++
			continue
		}
		n := len(cell[i:]) - len(strings.TrimLeft(cell[i:], "`"))
		if open == 0 {
			open = n
		} else if open == n {
			open = 0
		}
		i += n
	}
	return open
}

func (c *converter) table(t *east.Table) {
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		at := row.Pos()
		header := ""
		if row.Kind() == east.KindTableHeader {
			at = t.Pos()
			header = "col"
		}
		no := c.line(at)
		eol := c.starts[no] - 1
		cells := pieces(string(c.src[at:eol]))
		cell := row.FirstChild()
		broken := false
		for i, piece := range cells {
			loc := fmt.Sprintf("%s/c[%d]", locRange(no, no), i+1)
			if !broken && openTicks(piece) > 0 && i+1 < len(cells) &&
				strings.Contains(strings.Join(cells[i+1:], "|"), strings.Repeat("`", openTicks(piece))) {
				broken = true
				c.gap(no, no, loc, "unsupported", "표 안 코드의 | 뒤쪽: "+c.lines[no-1])
			}
			if cell == nil {
				if piece != "" {
					c.gap(no, no, loc, "unsupported", "표의 열 수를 넘는 칸: "+piece)
				}
				continue
			}
			body := ""
			if cell.Lines().Len() > 0 {
				body = c.inline(cell, no, no, loc)
			}
			c.blocks = append(c.blocks, blockRec{start: no, end: no, col: i + 1,
				block: model.Block{Loc: loc, Kind: "table_cell", Text: body, Header: header, Table: fmt.Sprintf("L%d", c.line(t.Pos()))}})
			cell = cell.NextSibling()
		}
	}
}

func (c *converter) definitions() {
	seen := map[string]bool{}
	for _, d := range c.defs {
		if d.Lines().Len() == 0 {
			continue
		}
		start := c.line(d.Lines().At(0).Start)
		end := c.line(d.Lines().At(d.Lines().Len() - 1).Start)
		loc := locRange(start, end)
		name := util.ToLinkReference(d.Label)
		if c.used[name] && !seen[name] {
			c.value(start, loc, "link_def", c.raw(start, end))
		} else {
			reason := "unsupported"
			if external(strings.Trim(string(d.Destination), "<>")) {
				reason = "external_ref"
			}
			c.gap(start, end, loc, reason, "쓰이지 않은 링크 참조 정의: "+c.raw(start, end))
		}
		seen[name] = true
	}
}

// codeSpanRE는 한 줄 안의 백틱 코드 구간이다.
var codeSpanRE = regexp.MustCompile("``([^`]|`[^`])*``|`[^`]*`")

func (c *converter) unclosedComments() {
	seen := map[int]bool{}
	for _, g := range c.gaps {
		if g.gap.Reason == "corrupt" {
			seen[g.start] = true
		}
	}
	blankOut := func(m string) string { return strings.Repeat("\n", strings.Count(m, "\n")) }
	mark := func(start, end int, markdown bool) {
		rest := c.raw(start, end)
		if markdown {
			rest = codeSpanRE.ReplaceAllStringFunc(rest, blankOut)
		}
		rest = commentRE.ReplaceAllStringFunc(rest, blankOut)
		for i, line := range strings.Split(rest, "\n") {
			if no := start + i; strings.Contains(line, "<!--") && !seen[no] {
				seen[no] = true
				c.gap(no, no, locRange(no, no), "corrupt", "닫히지 않은 HTML 주석: "+c.lines[no-1])
			}
		}
	}
	for _, b := range c.blocks {
		if b.block.Kind != "code" && b.block.Kind != "frontmatter" {
			mark(b.start, b.end, true)
		}
	}
	for _, g := range c.gaps {
		if strings.HasPrefix(g.gap.Detail, "Raw HTML: <") && g.gap.Detail == "Raw HTML: "+c.raw(g.start, g.end) {
			mark(g.start, g.end, false)
		}
	}
}

// holdsLines는 누락 설명에 원문 줄이 통째로 들어 있는지 본다.
func (c *converter) holdsLines(g gapRec) bool {
	return g.col == 0 && !strings.HasPrefix(g.gap.Detail, "닫히지") && strings.HasSuffix(g.gap.Detail, ": "+c.raw(g.start, g.end))
}

// covered는 블록·누락·원본 값이 덮는 줄을 낸다.
func (c *converter) covered() []bool {
	out := make([]bool, len(c.lines)+1)
	mark := func(start, end int) {
		for i := start; i <= end && i <= len(c.lines); i++ {
			out[i] = true
		}
	}
	for _, b := range c.blocks {
		mark(b.start, b.end)
	}
	for _, g := range c.gaps {
		mark(g.start, g.end)
	}
	return out
}

// leftovers는 어디에도 담기지 않은 글을 누락으로 남긴다.
func (c *converter) leftovers() {
	covered := c.covered()
	for _, v := range c.values {
		if strings.HasSuffix(v.value.Source, "/link_def") {
			for i := range strings.Count(v.value.Value, "\n") + 1 {
				covered[v.start+i] = true
			}
		}
	}
	// 주석을 지운 줄(src)에 글자가 남아 있는데 담기지 않았으면 알린다.
	rest := strings.Split(commentRE.ReplaceAllStringFunc(string(c.src), func(m string) string {
		return strings.Repeat("\n", strings.Count(m, "\n"))
	}), "\n")
	for i := range c.lines {
		if !covered[i+1] && i < len(rest) && strings.IndexFunc(markerRE.ReplaceAllString(rest[i], ""), func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsNumber(r)
		}) >= 0 {
			c.gap(i+1, i+1, locRange(i+1, i+1), "unsupported", "해석하지 못한 줄: "+c.lines[i])
		}
	}
}

var (
	hrRE        = regexp.MustCompile(`^[ \t>]*((-[ \t]*){3,}|(\*[ \t]*){3,}|(_[ \t]*){3,})$`)
	separatorRE = regexp.MustCompile(`^[ \t>]*[|:\- \t]*-[|:\- \t]*$`)
)

// finish는 위치 순서로 정렬해 doc에 옮기고 제목 경로와 제외 항목 수를 채운다.
func (c *converter) finish(doc *model.Document) {
	slices.SortStableFunc(c.blocks, func(a, b blockRec) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.col, b.col))
	})
	var levels []int
	var path []string
	for _, b := range c.blocks {
		if b.level > 0 {
			for len(levels) > 0 && levels[len(levels)-1] >= b.level {
				levels, path = levels[:len(levels)-1], path[:len(path)-1]
			}
		}
		if len(path) > 0 {
			b.block.Headings = slices.Clone(path)
		}
		if b.level > 0 {
			levels, path = append(levels, b.level), append(path, b.block.Text)
		}
		if b.block.Kind == "footnote" {
			b.block.AttachedTo = c.parents[b.noteIndex]
		}
		doc.Blocks = append(doc.Blocks, b.block)
	}
	slices.SortStableFunc(c.gaps, func(a, b gapRec) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end), cmp.Compare(a.col, b.col),
			cmp.Compare(a.gap.Reason, b.gap.Reason), cmp.Compare(a.gap.Detail, b.gap.Detail))
	})
	for _, g := range c.gaps {
		doc.Gaps = append(doc.Gaps, g.gap)
	}
	slices.SortStableFunc(c.values, func(a, b valueRec) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.value.Source, b.value.Source),
			cmp.Compare(a.value.Value, b.value.Value))
	})
	for _, v := range c.values {
		doc.SourceValues = append(doc.SourceValues, v.value)
	}

	covered := c.covered()
	for _, v := range c.values {
		if strings.HasSuffix(v.value.Source, "/link_def") {
			for i := range strings.Count(v.value.Value, "\n") + 1 {
				covered[v.start+i] = true
			}
		}
	}
	for i, line := range c.lines {
		switch {
		case covered[i+1]:
		case strings.TrimSpace(line) == "":
			doc.Ignored["blank_line"]++
		case separatorRE.MatchString(line) && strings.ContainsAny(line, "|:"):
			doc.Ignored["table_separator"]++
		case hrRE.MatchString(line):
			doc.Ignored["hr"]++
		}
	}
	if c.comments > 0 {
		doc.Ignored["#comment"] = c.comments
	}
}
