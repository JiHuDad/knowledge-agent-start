package confluence

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"kl/internal/ingest/track"
	"kl/internal/model"
)

const (
	maxColSpan   = 1000
	maxRowSpan   = 10000
	maxGridCells = 200000
)

// 누락 행에 연결하는 원본 단위의 종류.
const (
	unitElement     = track.Element
	unitText        = track.Text
	unitAttribute   = track.Attribute
	unitInstruction = track.Processing
)

type (
	node  = track.Node
	claim = track.Claim
)

// skipAttr는 읽을 내용이 아닌 표시·편집기용 속성이다. 여기 없는 속성은 모두 보고하거나 반영한다.
func skipAttr(element, key string) bool {
	switch key {
	case "style", "class", "id", "local-id", "ac:local-id", "ri:local-id", "ac:macro-id",
		"ac:schema-version", "ri:version-at-save", "data-highlight-colour":
		return true
	case "ac:type":
		return element == "ac:layout-section"
	case "ac:ref":
		return element == "ac:inline-comment-marker"
	}
	return key == "xmlns" || strings.HasPrefix(key, "xmlns:")
}

type walker struct {
	ctx         context.Context
	doc         *model.Document
	attachments string
	headings    [6]string
	gridCells   int
	listDepth   int
	err         error
	debug       bool
}

// scope는 번호를 세는 부모 하나(본문, 매크로, 표 칸)다.
type scope struct {
	loc              string
	p, tbl, macro    int
	cell             bool     // 참이면 문단을 블록으로 내지 않고 lines에 모은다
	lines            []string // 칸의 문단들
	depths           []int
	labels           []string // 일반 문단 공백 정리에서 제외할 링크 대상
	open             bool     // 문단이 열려 있음
	text             strings.Builder
	kind             string
	ploc             string
	list             bool
	gapsAtParagraph  int
	blocksOrGapsSeen bool // 칸에 글 말고 다른 내용(누락·하위 블록)이 있었음
	language         string
}

var transparent = map[string]bool{
	"html": true, "body": true, "div": true, "ul": true, "ol": true, "blockquote": true,
	"ac:layout": true, "ac:layout-section": true, "ac:layout-cell": true,
}

var inline = map[string]bool{
	"strong": true, "em": true, "b": true, "i": true, "u": true, "s": true, "strike": true,
	"span": true, "sub": true, "sup": true, "code": true, "small": true, "big": true,
	"mark": true, "abbr": true, "cite": true, "font": true, "q": true, "kbd": true,
	"tt": true, "var": true, "samp": true, "ins": true, "ac:inline-comment-marker": true,
}

func (w *walker) body(root *node, instructions []track.Instruction) {
	s := &scope{loc: "body"}
	w.children(s, root)
	w.flush(s)
	if w.err == nil {
		w.sweep(root, "body")
		for _, i := range instructions {
			w.gap(i.Owner.Loc, "unsupported", "처리 지시문: "+i.Value, claim{ID: i.ID, Kind: unitInstruction})
		}
		w.doc.Trace = track.Tally(track.Claims(root, skipAttr), w.doc.Gaps, w.debug)
	}
}

// gap은 누락 행 하나를 적고 그 행이 보고하는 원본 단위를 연결한다.
func (w *walker) gap(loc, reason, detail string, claims ...claim) {
	track.AddGap(w.doc, loc, reason, detail, claims...)
}

// self는 요소와 그 속성, 직접 쓴 글자를 낸다.
func self(n *node) []claim { return track.Self(n, skipAttr) }

// deep은 하위 트리의 모든 원본 단위를 문서 순서로 낸다.
func deep(n *node) []claim { return track.Deep(n, skipAttr) }

var (
	isText    = track.IsText
	textClaim = track.TextClaim
	attrClaim = track.AttrClaim
)

// at은 here와 같지만 칸의 상태를 바꾸지 않는다.
func (w *walker) at(s *scope) string {
	if !s.cell && s.open {
		return s.ploc
	}
	return s.loc
}

// sweep은 블록에도 누락에도 가지 못한 속성을 요소마다 한 행으로 보고한다.
func (w *walker) sweep(root *node, loc string) {
	track.Sweep(root, loc, skipAttr, w.doc.Gaps, func(n *node, loc, shown string, left []claim) {
		reason := "unsupported"
		switch {
		case strings.HasPrefix(n.Name, "ri:"), n.Name == "a", n.Name == "ac:link":
			reason = "external_ref"
		case n.Name == "ac:parameter", n.Name == "ac:structured-macro", n.Name == "ac:macro":
			reason = "macro"
		}
		w.gap(loc, reason, n.Name+" "+shown, left...)
	})
}

// here는 지금 만난 내용의 위치다. 문단 밖의 누락은 부모 위치를 쓰며 p 번호를 차지하지 않는다.
func (w *walker) here(s *scope) string {
	if s.cell {
		s.blocksOrGapsSeen = true
		return s.loc
	}
	if s.open {
		return s.ploc
	}
	return s.loc
}

func (w *walker) open(s *scope, kind string) {
	if s.open {
		return
	}
	s.open = true
	if kind == "" {
		kind = "paragraph"
		if s.list {
			kind = "list_item"
		}
	}
	s.kind = kind
	s.gapsAtParagraph = len(w.doc.Gaps)
	if !s.cell {
		s.p++
		s.ploc = fmt.Sprintf("%s/p[%d]", s.loc, s.p)
	}
}

func (w *walker) flush(s *scope) {
	if !s.open {
		return
	}
	s.open = false
	raw := s.text.String()
	s.text.Reset()
	text := raw
	if s.kind != "code" {
		text = collapse(raw)
	}
	blank := strings.TrimSpace(text) == ""
	if len(s.labels) > 0 {
		// XML 1.0 글자에 없는 U+0001 자리에 대상 값을 그대로 복원한다.
		var b strings.Builder
		for _, label := range s.labels {
			before, after, _ := strings.Cut(text, "\x01")
			b.WriteString(before)
			b.WriteString(label)
			text = after
		}
		b.WriteString(text)
		text = b.String()
		s.labels = nil
	}
	switch {
	case blank:
		if len(w.doc.Gaps) == s.gapsAtParagraph {
			w.doc.Ignored["p"]++
		}
	case s.cell:
		s.lines = append(s.lines, text)
		s.depths = append(s.depths, w.listDepth)
	default:
		b := model.Block{Loc: s.ploc, Kind: s.kind, Text: text, ListDepth: w.listDepth}
		if s.kind == "code" {
			b.Language = s.language
		}
		level := 6
		if n, ok := headingLevel(s.kind); ok {
			level = n - 1
		}
		for _, h := range w.headings[:level] {
			if h != "" {
				b.Headings = append(b.Headings, h)
			}
		}
		if n, ok := headingLevel(s.kind); ok {
			w.headings[n-1] = text
			clear(w.headings[n:])
		}
		w.doc.Blocks = append(w.doc.Blocks, b)
	}
}

func headingLevel(kind string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(kind, "heading"))
	return n, err == nil && strings.HasPrefix(kind, "heading") && n >= 1 && n <= 6
}

// collapse는 XHTML의 공백 규칙대로 줄이되 <br>이 만든 줄바꿈(\x00)은 남긴다.
func collapse(s string) string {
	parts := strings.Split(s, "\x00")
	for i, p := range parts {
		parts[i] = strings.Join(strings.FieldsFunc(p, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '\r' || r == '\n'
		}), " ")
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func (w *walker) write(s *scope, text string) {
	if !s.open && strings.TrimSpace(text) == "" {
		return // 요소 사이의 들여쓰기
	}
	w.open(s, "")
	s.text.WriteString(text)
}

func (w *walker) children(s *scope, n *node) {
	for _, k := range n.Kids {
		w.visit(s, k)
	}
}

// block은 앞뒤 문단을 끊고 안쪽을 읽는다.
func (w *walker) block(s *scope, n *node) {
	w.flush(s)
	w.children(s, n)
	w.flush(s)
}

func (w *walker) visit(s *scope, n *node) {
	if w.err != nil {
		return
	}
	if err := w.ctx.Err(); err != nil {
		w.err = err
		return
	}
	switch name := n.Name; {
	case name == "":
		w.write(s, n.Text)
	case inline[name]:
		w.children(s, n)
	case transparent[name]:
		w.block(s, n)
	case name == "p":
		w.flush(s)
		w.open(s, "")
		n.Loc = w.at(s)
		w.finish(s, n)
	case isHeading(name):
		w.flush(s)
		w.open(s, "heading"+name[1:])
		n.Loc = w.at(s)
		w.finish(s, n)
	case name == "pre":
		w.flush(s)
		w.open(s, "code")
		n.Loc = w.at(s)
		s.text.WriteString(w.plain(s, n))
		w.flush(s)
	case name == "li":
		w.listItem(s, n)
	case name == "br" && isVoid(n):
		w.open(s, "")
		if s.kind == "code" {
			s.text.WriteByte('\n')
		} else {
			s.text.WriteByte(0)
		}
	case (name == "hr" || name == "col") && isVoid(n), name == "colgroup" && onlyCols(n):
		w.ignore(n)
	case name == "table":
		w.table(s, n)
	case name == "a":
		w.children(s, n)
		href := n.Attrs["href"]
		if isExternal(href) {
			w.gap(w.here(s), "external_ref", href, attrClaim(n, "href"))
		}
	case name == "ac:link":
		w.link(s, n)
	case name == "ac:image" || name == "img":
		w.image(s, n)
	case name == "ac:structured-macro" || name == "ac:macro":
		w.macroNode(s, n)
	case name == "del":
		w.reportTree(w.here(s), "deleted_text", n)
	case name == "math":
		w.reportTree(w.here(s), "equation", n)
	case name == "ac:emoticon":
		w.reportTree(w.here(s), "image", n)
	default:
		w.reportTree(w.here(s), "unknown_element", n)
	}
	if n.Name != "" && n.Loc == "" {
		n.Loc = w.at(s)
	}
}

// finish는 이미 연 문단의 안쪽을 읽고 닫는다.
func (w *walker) finish(s *scope, n *node) {
	w.children(s, n)
	w.flush(s)
}

func (w *walker) listItem(s *scope, n *node) {
	w.flush(s)
	outer := s.list
	s.list = true
	w.listDepth++
	before := [4]int{s.p, s.tbl, s.macro, len(w.doc.Gaps)}
	// 하위 블록이 없거나 그 앞에 내용이 있으면 항목 자체가 문단이다.
	// 글자보다 그림·첨부가 먼저 나와도 누락이 같은 문단 번호를 가리킨다.
	if opensItem(n) {
		w.open(s, "")
	}
	w.children(s, n)
	w.flush(s)
	if !s.cell && before == [4]int{s.p, s.tbl, s.macro, len(w.doc.Gaps)} {
		s.p++
		w.doc.Ignored["p"]++
	}
	s.list = outer
	w.listDepth--
}

// opensItem은 li의 첫 하위 블록 앞에 문단을 차지할 내용이 있는지 본다.
func opensItem(li *node) bool {
	for _, k := range li.Kids {
		if isBlock(k.Name) {
			return false
		}
		if contentful(k) {
			return true
		}
	}
	return true // 하위 블록이 없는 빈 항목도 문단 하나다.
}

func isHeading(name string) bool {
	return len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
}

func isBlock(name string) bool {
	if isHeading(name) {
		return true
	}
	switch name {
	case "p", "pre", "table", "li", "ac:structured-macro", "ac:macro":
		return true
	}
	return transparent[name]
}

func contentful(n *node) bool {
	switch {
	case n.Name == "":
		return strings.TrimSpace(n.Text) != ""
	case inline[n.Name]:
		return slices.ContainsFunc(n.Kids, contentful)
	case n.Name == "br" || n.Name == "hr" || n.Name == "col" || n.Name == "colgroup":
		return !isVoid(n)
	}
	return true
}

func onlyCols(n *node) bool {
	return !slices.ContainsFunc(n.Kids, func(k *node) bool {
		if k.Name == "" {
			return strings.TrimSpace(k.Text) != ""
		}
		return k.Name != "col" || !isVoid(k)
	})
}

// isVoid는 비어 있어야 하는 요소에 글자나 자식 요소가 없는지 본다.
func isVoid(n *node) bool {
	return !slices.ContainsFunc(n.Kids, func(k *node) bool {
		return k.Name != "" || strings.TrimSpace(k.Text) != ""
	})
}

func (w *walker) ignore(n *node) {
	if n.Name == "" {
		return
	}
	w.doc.Ignored[n.Name]++
	for _, k := range n.Kids {
		w.ignore(k)
	}
}

// reportTree는 안을 해석하지 않는 하위 트리를 누락 하나로 보고한다.
func (w *walker) reportTree(loc, reason string, n *node, also ...claim) {
	var names []string
	var visit func(*node)
	visit = func(k *node) {
		if k.Name == "" {
			return
		}
		if k != n {
			names = append(names, k.Name)
		}
		for _, c := range k.Kids {
			visit(c)
		}
	}
	visit(n)
	detail := n.Name
	if len(names) > 0 {
		detail += " [하위: " + strings.Join(names, " ") + "]"
	}
	var text []string
	allText(n, &text)
	if len(text) > 0 {
		detail += ": " + strings.Join(text, " ")
	}
	w.gap(loc, reason, detail, append(deep(n), also...)...)
}

func allText(n *node, out *[]string) {
	if n.Name == "" {
		if t := strings.TrimSpace(n.Text); t != "" {
			*out = append(*out, t)
		}
		return
	}
	for _, k := range n.Kids {
		allText(k, out)
	}
}

func hasText(n *node) bool {
	var t []string
	allText(n, &t)
	return len(t) > 0
}

// describe는 누락 Detail용으로 요소 이름과 안의 모든 글자를 자르지 않고 적는다.
func describe(n *node) string {
	var t []string
	allText(n, &t)
	if len(t) == 0 {
		return n.Name
	}
	return n.Name + ": " + strings.Join(t, " ")
}

// plain은 공백을 보존해 글자를 모은다. 글자가 아닌 요소는 누락으로 적는다.
func (w *walker) plain(s *scope, n *node) string {
	var b strings.Builder
	var walk func(*node)
	walk = func(n *node) {
		for _, k := range n.Kids {
			switch {
			case k.Name == "":
				b.WriteString(k.Text)
			case k.Name == "br":
				b.WriteByte('\n')
				if !isVoid(k) {
					w.reportTree(w.here(s), "unknown_element", k)
				}
			case inline[k.Name]:
				walk(k)
			default:
				w.reportTree(w.here(s), "unknown_element", k)
			}
		}
	}
	walk(n)
	return b.String()
}

func child(n *node, names ...string) *node {
	for _, k := range n.Kids {
		for _, name := range names {
			if k.Name == name {
				return k
			}
		}
	}
	return nil
}

func isExternal(href string) bool {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "//") || strings.HasPrefix(href, `\\`) {
		return true
	}
	colon := strings.IndexByte(href, ':')
	return colon > 0 && !strings.ContainsAny(href[:colon], "/?#")
}

func (w *walker) link(s *scope, n *node) {
	defer func() {
		n.Loc = w.at(s)
		for _, k := range n.Kids {
			if k.Name != "" {
				k.Loc = n.Loc
			}
		}
	}()
	body := child(n, "ac:plain-text-link-body", "ac:link-body")
	hasBody := body != nil && (hasText(body) || len(body.Kids) > 0)
	label := ""
	var labelAt *node
	labelKey := ""
	targeted := false
	if linkHasText(n) {
		w.open(s, "")
	}
	for _, k := range n.Kids {
		// 링크의 대상은 하나다. 뒤에 온 대상은 앞 대상을 덮어쓰지 않고 보고한다.
		if isTarget(k.Name) {
			if targeted {
				w.reportTree(w.here(s), "unknown_element", k)
				continue
			}
			targeted = true
		}
		switch k.Name {
		case "":
			w.write(s, k.Text)
		case "ac:plain-text-link-body", "ac:link-body":
			w.children(s, k)
		case "ri:page", "ri:blog-post":
			w.strayText(w.here(s), k)
			label, labelAt, labelKey = k.Attrs["ri:content-title"], k, "ri:content-title"
			if label == "" && !hasBody {
				w.gap(w.here(s), "external_ref", describe(k), self(k)...)
			}
			w.refChildren(w.here(s), k, true)
		case "ri:attachment":
			label, labelAt, labelKey = k.Attrs["ri:filename"], k, "ri:filename"
			w.attachment(s, k, true)
		case "ri:url":
			w.strayText(w.here(s), k)
			label, labelAt, labelKey = k.Attrs["ri:value"], k, "ri:value"
			w.gap(w.here(s), "external_ref", label, self(k)...)
			w.refChildren(w.here(s), k, true)
		case "ri:user", "ri:space", "ri:content-entity", "ri:shortcut":
			w.strayText(w.here(s), k)
			w.gap(w.here(s), "external_ref", describe(k), self(k)...)
			w.refChildren(w.here(s), k, true)
		default:
			w.reportTree(w.here(s), "unknown_element", k)
		}
	}
	if !hasBody {
		// 본문 없는 링크는 대상 이름이 화면의 글자다.
		if label == "" {
			label, labelAt, labelKey = n.Attrs["ac:anchor"], n, "ac:anchor"
		}
		if label != "" {
			s.labels = append(s.labels, label)
			w.write(s, "\x01")
			labelAt.Use(labelKey)
		}
	}
}

func isTarget(name string) bool {
	return pageRef(name) || name == "ri:attachment" || name == "ri:url" ||
		name == "ri:user" || name == "ri:space" || name == "ri:shortcut"
}

// linkHasText는 link가 블록에 글자를 쓰게 되는지 미리 본다.
func linkHasText(n *node) bool {
	body := child(n, "ac:plain-text-link-body", "ac:link-body")
	if body != nil && len(body.Kids) > 0 {
		return hasText(body)
	}
	for _, k := range n.Kids {
		switch {
		case k.Name == "" && strings.TrimSpace(k.Text) != "":
			return true
		case (k.Name == "ri:page" || k.Name == "ri:blog-post") && k.Attrs["ri:content-title"] != "",
			k.Name == "ri:attachment" && k.Attrs["ri:filename"] != "",
			k.Name == "ri:url" && k.Attrs["ri:value"] != "":
			return true
		}
	}
	return n.Attrs["ac:anchor"] != ""
}

func (w *walker) image(s *scope, n *node) {
	detail := describe(n)
	var sources []*node
	for _, k := range n.Kids {
		switch k.Name {
		case "ri:attachment":
			detail = k.Attrs["ri:filename"]
			sources = append(sources, k)
		case "ri:url":
			detail = k.Attrs["ri:value"]
			sources = append(sources, k)
		}
	}
	if src := n.Attrs["src"]; src != "" {
		detail = src
	}
	// 캡션 등 이미지 안의 글자는 Detail에 남긴다.
	var text []string
	allText(n, &text)
	if len(text) > 0 {
		detail += ": " + strings.Join(text, " ")
	}
	w.gap(w.here(s), "image", detail, deep(n)...)
	if !s.cell && !s.open {
		w.doc.Gaps[len(w.doc.Gaps)-1].After = fmt.Sprintf("%s/p[%d]", s.loc, s.p)
	}
	for _, k := range n.Kids {
		switch {
		case k.Name == "", k.Name == "ri:attachment", k.Name == "ri:url": // 원본 참조는 아래에서 본다.
		case k.Name == "ac:caption" && n.Name == "ac:image":
			w.caption(w.here(s), k)
		default:
			w.reportTree(w.here(s), "unknown_element", k)
		}
	}
	if isExternal(n.Attrs["src"]) {
		w.gap(w.here(s), "external_ref", n.Attrs["src"], attrClaim(n, "src"))
	}
	for _, k := range sources {
		if k.Name == "ri:url" {
			w.gap(w.here(s), "external_ref", k.Attrs["ri:value"], self(k)...)
			w.refChildren(w.here(s), k, false)
		} else {
			w.attachment(s, k, false)
		}
	}
}

// pageRef는 ri:attachment 안에서 첨부가 속한 대상을 가리키는 요소인지 본다.
func pageRef(name string) bool {
	return name == "ri:page" || name == "ri:blog-post" || name == "ri:content-entity"
}

// refChildren은 참조 요소의 자식을 본다. ri:attachment만 첨부가 속한 대상을 자식으로
// 가질 수 있고, 그 밖의 자식 요소는 모두 모르는 요소다. inLink면 직접 쓴 글자도 보고한다.
// 그림·매크로 안의 글자는 그 누락의 Detail에 이미 남는다.
func (w *walker) refChildren(loc string, n *node, inLink bool) {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
		case n.Name == "ri:attachment" && pageRef(k.Name):
			if inLink {
				w.strayText(loc, k)
			}
			w.refChildren(loc, k, inLink)
		default:
			w.reportTree(loc, "unknown_element", k)
		}
	}
}

// caption은 그림 설명을 본다. 문단·글자 꾸밈·줄바꿈의 글자는 image 누락의 Detail에
// 남으며, 그 밖의 요소는 따로 보고한다.
func (w *walker) caption(loc string, n *node) {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
		case k.Name == "p" || inline[k.Name] || k.Name == "br" && isVoid(k):
			w.caption(loc, k)
		default:
			w.reportTree(loc, "unknown_element", k)
		}
	}
}

// strayText는 링크의 참조 요소에 직접 쓴 글자를 보고한다. 자손의 글자는 그 자손의 몫이다.
func (w *walker) strayText(loc string, n *node) {
	var text []string
	var claims []claim
	for _, k := range n.Kids {
		if isText(k) {
			text = append(text, strings.TrimSpace(k.Text))
			claims = append(claims, textClaim(k))
		}
	}
	if len(text) == 0 {
		return
	}
	claims = append(claims, claim{ID: n.ID, Kind: unitElement})
	w.gap(loc, "unknown_element", n.Name+": "+strings.Join(text, " "), claims...)
}

// attachment는 첨부가 로컬에 있는지만 본다. 폴더 밖 이름과 링크는 따라가지 않는다.
func (w *walker) attachment(s *scope, n *node, inLink bool) {
	name := n.Attrs["ri:filename"]
	if inLink {
		w.strayText(w.here(s), n)
	}
	w.refChildren(w.here(s), n, inLink)
	reason, detail := w.checkAttachment(n, name)
	if reason == "" {
		return
	}
	claims := self(n)
	for _, k := range n.Kids {
		if pageRef(k.Name) {
			claims = append(claims, self(k)...)
		}
	}
	w.gap(w.here(s), reason, detail, claims...)
}

// checkAttachment는 첨부를 읽을 수 없으면 누락 이유와 Detail을 낸다.
func (w *walker) checkAttachment(n *node, name string) (reason, detail string) {
	var targets []string
	for _, k := range n.Kids {
		if pageRef(k.Name) {
			targets = append(targets, refDetail(k))
		}
	}
	if len(targets) > 0 {
		return "external_ref", "다른 페이지의 첨부: " + name + " (" + strings.Join(targets, ", ") + ")"
	}
	if !safeName(name) {
		return "attachment_missing", "허용하지 않는 첨부 이름: " + name
	}
	dir, err := os.Lstat(w.attachments)
	if err == nil && dir.IsDir() {
		info, ferr := os.Lstat(filepath.Join(w.attachments, name))
		if ferr == nil && info.Mode().IsRegular() {
			return "", ""
		}
	}
	return "attachment_missing", name
}

func safeName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	return !(len(name) >= 2 && name[1] == ':') // Windows 드라이브
}

func (w *walker) macroNode(s *scope, n *node) {
	s.macro++
	loc := fmt.Sprintf("%s/macro[%d]", s.loc, s.macro)
	name := n.Attrs["ac:name"]
	n.Loc = loc
	if s.cell {
		s.blocksOrGapsSeen = true
	}

	language, languageAt := codeLanguage(n)
	var params []string
	var resources, refs, bodies, others []*node
	var paramClaims, emptyParams []claim
	// named는 값 없는 인자의 이름을, 그 인자 안을 보고하는 행에 함께 연결하기 위한 것이다.
	named := map[*node][]claim{}
	for _, k := range n.Kids {
		switch k.Name {
		case "":
			if strings.TrimSpace(k.Text) != "" {
				others = append(others, k)
			}
		case "ac:parameter":
			k.Loc = loc
			if k == languageAt { // 블록 속성으로 저장하므로 누락이 아니다.
				k.Use("ac:name")
				continue
			}
			from := [3]int{len(others), len(refs), len(resources)}
			var text []string
			allText(k, &text)
			var walk func(*node)
			walk = func(p *node) {
				switch {
				case p.Name == "":
					return
				case p.Name == "ri:attachment":
					resources = append(resources, p)
					text = append(text, p.Attrs["ri:filename"])
					return
				case p.Name == "ri:url":
					resources = append(resources, p)
					return
				case pageRef(p.Name) || p.Name == "ri:space" || p.Name == "ri:user" || p.Name == "ri:shortcut":
					refs = append(refs, p)
					return
				case p.Name == "ac:link" || inline[p.Name]:
				case (p.Name == "br" || p.Name == "hr") && isVoid(p):
				default:
					others = append(others, p) // 안쪽은 reportTree가 함께 보고한다.
					return
				}
				for _, c := range p.Kids {
					walk(c)
				}
			}
			for _, c := range k.Kids {
				walk(c)
			}
			if len(text) > 0 { // 값이 있는 인자는 macro 누락의 Detail에 남는다.
				params = append(params, k.Attrs["ac:name"]+"="+strings.Join(text, " "))
				paramClaims = append(paramClaims, deep(k)...)
			} else if _, ok := k.Attrs["ac:name"]; ok {
				c := attrClaim(k, "ac:name")
				emptyParams = append(emptyParams, c)
				for _, list := range [][]*node{others[from[0]:], refs[from[1]:], resources[from[2]:]} {
					if len(list) > 0 {
						named[list[0]] = []claim{c}
						break
					}
				}
			}
		case "ac:plain-text-body", "ac:rich-text-body":
			bodies = append(bodies, k)
		default:
			others = append(others, k)
		}
	}

	reason := "macro"
	switch name {
	case "chart":
		reason = "chart"
	case "drawio", "gliffy":
		reason = "diagram"
	case "multimedia", "widget":
		reason = "embedded_object"
	}
	detail := strings.Join(append([]string{name}, params...), "; ")
	known := false
	switch name {
	case "code", "noformat", "info", "note", "warning", "tip", "panel", "expand", "excerpt", "section", "column", "details":
		known = true
	}
	// 본문이 없거나, 뜻을 모르거나, 블록에 못 담는 매개변수가 있으면 보고한다.
	unread := len(bodies) == 0 || !known || len(params) > 0
	if unread {
		claims := []claim{{ID: n.ID, Kind: unitElement}}
		if _, ok := n.Attrs["ac:name"]; ok {
			claims = append(claims, attrClaim(n, "ac:name"))
		}
		claims = append(claims, paramClaims...)
		w.gap(loc, reason, detail, append(claims, emptyParams...)...)
	} else {
		n.Use("ac:name") // 아는 매크로의 이름은 본문 블록의 macro 위치로 처리했다.
	}
	for _, o := range others {
		if o.Name == "" {
			w.gap(loc, "unknown_element", describe(o), textClaim(o))
		} else {
			w.reportTree(loc, "unknown_element", o, named[o]...)
		}
	}
	for _, r := range refs {
		w.gap(loc, "external_ref", refDetail(r), append(self(r), named[r]...)...)
		w.refChildren(loc, r, false)
	}
	for _, r := range resources {
		ms := &scope{loc: loc, cell: true}
		if r.Name == "ri:url" {
			w.gap(loc, "external_ref", r.Attrs["ri:value"], append(self(r), named[r]...)...)
			w.refChildren(loc, r, false)
		} else {
			w.attachment(ms, r, false)
		}
	}
	if len(bodies) == 0 {
		return
	}

	w.flush(s)
	saved := w.headings
	ms := &scope{loc: loc}
	for _, b := range bodies {
		b.Loc = loc
		if b.Name == "ac:plain-text-body" {
			ms.language = language
			w.open(ms, "code")
			ms.text.WriteString(w.plain(ms, b))
			w.flush(ms)
		} else {
			w.block(ms, b)
		}
	}
	w.headings = saved
}

// codeLanguage는 블록 속성으로 옮길 수 있는 언어 설정을 낸다. 설정이 하나뿐이고
// 글자로만 되어 있으며 실제 코드 블록이 생길 때만 옮긴다. 아니면 누락으로 남긴다.
func codeLanguage(n *node) (string, *node) {
	if n.Attrs["ac:name"] != "code" {
		return "", nil
	}
	var param *node
	hasCode := false
	for _, k := range n.Kids {
		switch {
		case k.Name == "ac:parameter" && k.Attrs["ac:name"] == "language":
			if param != nil {
				return "", nil
			}
			param = k
		case k.Name == "ac:plain-text-body":
			hasCode = hasCode || hasCodeText(k)
		}
	}
	if param == nil || !hasCode || slices.ContainsFunc(param.Kids, func(k *node) bool { return k.Name != "" }) {
		return "", nil
	}
	var b strings.Builder
	for _, k := range param.Kids {
		b.WriteString(k.Text)
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", nil
	}
	return b.String(), param
}

// hasCodeText는 plain이 빈 코드가 아닌 글자를 모으는지 본다.
func hasCodeText(n *node) bool {
	return slices.ContainsFunc(n.Kids, func(k *node) bool {
		return isText(k) || inline[k.Name] && hasCodeText(k)
	})
}

// refDetail은 참조 요소 이름과 대상 속성을 적는다.
func refDetail(n *node) string {
	var attrs []string
	for _, k := range slices.Sorted(maps.Keys(n.Attrs)) {
		attrs = append(attrs, k+"="+n.Attrs[k])
	}
	return strings.Join(append([]string{n.Name}, attrs...), " ")
}

func (w *walker) table(s *scope, n *node) {
	w.flush(s)
	s.tbl++
	loc := fmt.Sprintf("%s/tbl[%d]", s.loc, s.tbl)
	n.Loc = loc
	if s.cell {
		s.blocksOrGapsSeen = true
	}

	var rows []*node
	var collect func(*node, bool)
	collect = func(n *node, top bool) {
		for _, k := range n.Kids {
			switch {
			case k.Name == "tr":
				rows = append(rows, k)
			case top && (k.Name == "thead" || k.Name == "tbody" || k.Name == "tfoot"):
				k.Loc = loc
				collect(k, false)
			case k.Name == "col" && isVoid(k), k.Name == "colgroup" && onlyCols(k):
				w.ignore(k)
			case k.Name == "" && strings.TrimSpace(k.Text) == "":
			case k.Name == "":
				w.gap(loc, "unknown_element", strings.TrimSpace(k.Text), textClaim(k))
			default:
				w.reportTree(loc, "unknown_element", k)
			}
		}
	}
	collect(n, true)
	if len(rows) == 0 {
		w.doc.Ignored["table"]++
	}

	// Later data cells can change the direction of an unscoped th.
	type headingCell struct {
		row, col, height, width, index int
		empty                          bool
		scope                          string
	}
	var headers []headingCell
	dataRows, dataCols := map[int]bool{}, map[int]bool{}
	used := map[[2]int]bool{}
	for r, tr := range rows {
		tr.Loc = fmt.Sprintf("%s/r[%d]", loc, r+1)
		col := 1
		for _, cell := range tr.Kids {
			if cell.Name != "td" && cell.Name != "th" {
				at := fmt.Sprintf("%s/r[%d]", loc, r+1)
				if cell.Name != "" {
					w.reportTree(at, "unknown_element", cell)
				} else if t := strings.TrimSpace(cell.Text); t != "" {
					w.gap(at, "unknown_element", t, textClaim(cell))
				}
				continue
			}
			for used[[2]int{r, col}] {
				col++
			}
			rs, ok1 := span(cell.Attrs["rowspan"], maxRowSpan)
			cs, ok2 := span(cell.Attrs["colspan"], maxColSpan)
			if !ok1 || !ok2 {
				w.err = fmt.Errorf("%s/r[%d]: 잘못된 병합 값", loc, r+1)
				return
			}
			w.gridCells += rs * cs
			if w.gridCells > maxGridCells {
				w.err = fmt.Errorf("표 칸 수: %w", errTooLarge)
				return
			}
			for i := 0; i < rs; i++ {
				for j := 0; j < cs; j++ {
					used[[2]int{r + i, col + j}] = true
				}
			}
			cell.Loc = fmt.Sprintf("%s/r[%d]/c[%d]", loc, r+1, col)
			cell.Use("rowspan")
			cell.Use("colspan")
			at := cell.Loc
			if cell.Name == "th" {
				cell.Use("scope")
			}
			index := len(w.doc.Blocks)
			w.cell(cell, cell.Loc, rs, cs)
			if cell.Name == "td" {
				for i := range rs {
					dataRows[r+i] = true
				}
				for j := range cs {
					dataCols[col+j] = true
				}
			} else {
				empty := index == len(w.doc.Blocks) || w.doc.Blocks[index].Loc != at
				if empty {
					index = len(w.doc.Cells) - 1
				}
				headers = append(headers, headingCell{r, col, rs, cs, index, empty, cell.Attrs["scope"]})
			}
			col += cs
		}
	}
	for _, h := range headers {
		direction := "unknown"
		switch strings.ToLower(strings.TrimSpace(h.scope)) {
		case "col", "colgroup":
			direction = "col"
		case "row", "rowgroup":
			direction = "row"
		case "":
			hasRow, hasCol := false, false
			for i := range h.height {
				hasRow = hasRow || dataRows[h.row+i]
			}
			for j := range h.width {
				hasCol = hasCol || dataCols[h.col+j]
			}
			if !hasRow {
				direction = "col"
			} else if !hasCol {
				direction = "row"
			}
		}
		if h.empty {
			w.doc.Cells[h.index].Header = direction
		} else {
			w.doc.Blocks[h.index].Header = direction
		}
	}
}

func span(v string, limit int) (int, bool) {
	if v == "" {
		return 1, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return n, err == nil && n >= 1 && n <= limit
}

func (w *walker) cell(n *node, loc string, rs, cs int) {
	// 칸 블록이 안쪽 표·매크로 블록보다 앞서도록 자리를 먼저 잡는다.
	at := len(w.doc.Blocks)
	gaps := len(w.doc.Gaps)
	b := model.Block{Loc: loc, Kind: "table_cell", ListDepth: w.listDepth}
	for _, h := range w.headings {
		if h != "" {
			b.Headings = append(b.Headings, h)
		}
	}
	if rs > 1 || cs > 1 {
		b.RowSpan, b.ColSpan = rs, cs
	}
	saved := w.headings
	s := &scope{loc: loc, cell: true}
	w.block(s, n)
	w.headings = saved
	b.Text = strings.Join(s.lines, "\n")
	if slices.ContainsFunc(s.depths, func(depth int) bool { return depth != b.ListDepth }) {
		b.ParagraphDepths = s.depths
	}
	if b.Text == "" {
		w.doc.Cells = append(w.doc.Cells, model.Cell{Loc: loc, RowSpan: rs, ColSpan: cs})
		if !s.blocksOrGapsSeen && len(w.doc.Gaps) == gaps {
			w.doc.Ignored[n.Name]++
		}
		return
	}
	w.doc.Blocks = append(w.doc.Blocks[:at], append([]model.Block{b}, w.doc.Blocks[at:]...)...)
}
