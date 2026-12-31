package check

// 원본 순서대로 문단·표·매크로·링크가 어떤 블록과 누락이 되어야 하는지 계산한다.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

type deriver struct {
	ctx         context.Context
	doc         *model.Document
	attachments string
	trail       [6]string // 현재 제목 경로
	depth       int       // 목록 깊이
	cells       int
	used        map[string]bool // 블록에 반영한 속성의 단위 ID
	locs        map[*xmlverify.Node]string
	err         error
}

// stream은 문단 번호를 함께 세는 범위(본문, 매크로, 표 칸)다.
type stream struct {
	base                         string
	paragraphs, tables, macros   int
	inCell, inList, sawStructure bool
	lines                        []string
	depths                       []int
	language                     string
	current                      *paragraph
}

type paragraph struct {
	kind, loc string
	raw       strings.Builder // 줄바꿈은 U+0000, 링크 대상 자리는 U+0001
	labels    []string
	gapsAt    int
}

// report는 누락 행 하나를 적는다. 설명에 없는 원본 값은 뒤에 붙인다.
func (d *deriver) report(loc, reason, detail string, units ...unit) {
	g := model.Gap{Loc: loc, Reason: reason}
	full, unmatched := detail, detail
	seen := map[string]bool{}
	attributes := 0
	for _, u := range units {
		if seen[u.id] {
			continue
		}
		seen[u.id] = true
		g.Sources = append(g.Sources, u.id)
		switch u.kind {
		case xmlverify.Text:
			i := strings.Index(unmatched, strings.TrimSpace(u.value))
			if i < 0 {
				full, unmatched = full+" {"+u.value+"}", ""
				continue
			}
			unmatched = unmatched[i+len(strings.TrimSpace(u.value)):]
		case xmlverify.Attribute:
			// 속성이 아주 많으면 64번째 뒤로는 찾지 않고 붙인다.
			if attributes++; attributes > 64 || !strings.Contains(detail, u.value) {
				full += " {" + u.name + "=" + u.value + "}"
			}
		}
	}
	g.Detail = full
	d.doc.Gaps = append(d.doc.Gaps, g)
}

// opaque는 해석하지 않는 하위 트리를 누락 하나로 적는다.
func (d *deriver) opaque(loc, reason string, n *xmlverify.Node, extra ...unit) {
	var names []string
	var walk func(*xmlverify.Node)
	walk = func(k *xmlverify.Node) {
		for _, c := range k.Kids {
			if c.Name != "" {
				names = append(names, c.Name)
				walk(c)
			}
		}
	}
	walk(n)
	detail := n.Name
	if len(names) > 0 {
		detail += " [하위: " + strings.Join(names, " ") + "]"
	}
	if w := words(n); len(w) > 0 {
		detail += ": " + strings.Join(w, " ")
	}
	d.report(loc, reason, detail, append(subtree(n), extra...)...)
}

// position은 지금 위치다. 칸 안에서는 문단 번호를 쓰지 않는다.
func (s *stream) position() string {
	if !s.inCell && s.current != nil {
		return s.current.loc
	}
	return s.base
}

// mark는 position을 쓰면서 칸에 글 아닌 내용이 있었음을 적는다.
func (s *stream) mark() string {
	s.sawStructure = s.sawStructure || s.inCell
	return s.position()
}

func (d *deriver) start(s *stream, kind string) *paragraph {
	if s.current != nil {
		return s.current
	}
	if kind == "" {
		kind = "paragraph"
		if s.inList {
			kind = "list_item"
		}
	}
	p := &paragraph{kind: kind, gapsAt: len(d.doc.Gaps)}
	if !s.inCell {
		s.paragraphs++
		p.loc = fmt.Sprintf("%s/p[%d]", s.base, s.paragraphs)
	}
	s.current = p
	return p
}

var xmlSpace = regexp.MustCompile(`[ \t\r\n]+`)

func (p *paragraph) render() (string, bool) {
	text := p.raw.String()
	if p.kind != "code" {
		lines := strings.Split(text, "\x00")
		for i := range lines {
			lines[i] = strings.Trim(xmlSpace.ReplaceAllLiteralString(lines[i], " "), " ")
		}
		text = strings.TrimSpace(strings.Join(lines, "\n"))
	}
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	pieces := strings.Split(text, "\x01")
	var b strings.Builder
	b.WriteString(pieces[0])
	for i, label := range p.labels {
		b.WriteString(label)
		if i+1 < len(pieces) {
			b.WriteString(pieces[i+1])
		}
	}
	return b.String(), true
}

func (d *deriver) headingPath(levels int) (out []string) {
	for _, h := range d.trail[:levels] {
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func (d *deriver) close(s *stream) {
	p := s.current
	if p == nil {
		return
	}
	s.current = nil
	text, visible := p.render()
	switch {
	case !visible:
		if len(d.doc.Gaps) == p.gapsAt {
			d.doc.Ignored["p"]++
		}
	case s.inCell:
		s.lines = append(s.lines, text)
		s.depths = append(s.depths, d.depth)
	default:
		b := model.Block{Loc: p.loc, Kind: p.kind, Text: text, ListDepth: d.depth}
		if p.kind == "code" {
			b.Language = s.language
		}
		level := 0
		if n, ok := strings.CutPrefix(p.kind, "heading"); ok {
			level, _ = strconv.Atoi(n)
		}
		if level == 0 {
			b.Headings = d.headingPath(len(d.trail))
		} else {
			b.Headings = d.headingPath(level - 1)
			d.trail[level-1] = text
			clear(d.trail[level:])
		}
		d.doc.Blocks = append(d.doc.Blocks, b)
	}
}

func (d *deriver) text(s *stream, t string) {
	if s.current == nil && strings.TrimSpace(t) == "" {
		return
	}
	d.start(s, "").raw.WriteString(t)
}

func (d *deriver) children(s *stream, n *xmlverify.Node) {
	for _, k := range n.Flow {
		d.node(s, k)
	}
}

func (d *deriver) section(s *stream, n *xmlverify.Node) {
	d.close(s)
	d.children(s, n)
	d.close(s)
}

func (d *deriver) node(s *stream, n *xmlverify.Node) {
	if d.err != nil {
		return
	}
	if d.err = d.ctx.Err(); d.err != nil {
		return
	}
	switch name := n.Name; {
	case name == "":
		d.text(s, n.Text)
		return
	case inline[name]:
		d.children(s, n)
	case transparent[name]:
		d.section(s, n)
	case name == "p" || isHeading(name):
		d.close(s)
		kind := ""
		if name != "p" {
			kind = "heading" + name[1:]
		}
		d.start(s, kind)
		d.locs[n] = s.position()
		d.children(s, n)
		d.close(s)
	case name == "pre":
		d.close(s)
		p := d.start(s, "code")
		d.locs[n] = s.position()
		p.raw.WriteString(d.verbatim(s, n))
		d.close(s)
	case name == "li":
		d.item(s, n)
	case name == "br" && blank(n):
		if p := d.start(s, ""); p.kind == "code" {
			p.raw.WriteByte('\n')
		} else {
			p.raw.WriteByte(0)
		}
	case (name == "hr" || name == "col") && blank(n), name == "colgroup" && colsBlank(n):
		d.skip(n)
	case name == "table":
		d.table(s, n)
	case name == "a":
		d.children(s, n)
		if external(n.Attrs["href"]) {
			d.report(s.mark(), "external_ref", n.Attrs["href"], attrUnit(n, "href"))
		}
	case name == "ac:link":
		d.link(s, n)
	case name == "ac:image" || name == "img":
		d.image(s, n)
	case name == "ac:structured-macro" || name == "ac:macro":
		d.macro(s, n)
	default:
		reason := map[string]string{"del": "deleted_text", "math": "equation", "ac:emoticon": "image"}[name]
		if reason == "" {
			reason = "unknown_element"
		}
		d.opaque(s.mark(), reason, n)
	}
	if d.locs[n] == "" {
		d.locs[n] = s.position()
	}
}

// blank는 요소 자식과 보이는 글자가 없는지 본다.
func blank(n *xmlverify.Node) bool { return len(n.Kids) == 0 }

func colsBlank(n *xmlverify.Node) bool {
	return !slices.ContainsFunc(n.Kids, func(k *xmlverify.Node) bool { return k.Name != "col" || !blank(k) })
}

// skip은 의도적으로 제외한 빈 표시 요소의 수를 센다.
func (d *deriver) skip(n *xmlverify.Node) {
	d.doc.Ignored[n.Name]++
	for _, k := range n.Kids {
		d.skip(k)
	}
}

// startsWithText는 목록 항목의 첫 하위 블록 앞에 문단이 될 내용이 있는지 본다.
func startsWithText(li *xmlverify.Node) bool {
	var visible func(*xmlverify.Node) bool
	visible = func(n *xmlverify.Node) bool {
		switch {
		case n.Name == "":
			return strings.TrimSpace(n.Text) != ""
		case inline[n.Name]:
			return slices.ContainsFunc(n.Flow, visible)
		case n.Name == "br" || n.Name == "hr" || n.Name == "col" || n.Name == "colgroup":
			return !blank(n)
		}
		return true
	}
	for _, k := range li.Flow {
		switch name := k.Name; {
		case isHeading(name), transparent[name], name == "p", name == "pre", name == "table",
			name == "li", name == "ac:structured-macro", name == "ac:macro":
			return false
		case visible(k):
			return true
		}
	}
	return true
}

func (d *deriver) item(s *stream, n *xmlverify.Node) {
	d.close(s)
	outer := s.inList
	s.inList = true
	d.depth++
	before := [4]int{s.paragraphs, s.tables, s.macros, len(d.doc.Gaps)}
	if startsWithText(n) {
		d.start(s, "")
	}
	d.children(s, n)
	d.close(s)
	// 아무것도 만들지 않은 항목도 문단 번호 하나를 차지한다.
	if !s.inCell && before == [4]int{s.paragraphs, s.tables, s.macros, len(d.doc.Gaps)} {
		s.paragraphs++
		d.doc.Ignored["p"]++
	}
	s.inList = outer
	d.depth--
}

// verbatim은 코드의 글자를 공백 그대로 모은다.
func (d *deriver) verbatim(s *stream, n *xmlverify.Node) string {
	var b strings.Builder
	var walk func(*xmlverify.Node)
	walk = func(n *xmlverify.Node) {
		for _, k := range n.Flow {
			switch {
			case k.Name == "":
				b.WriteString(k.Text)
			case k.Name == "br":
				b.WriteByte('\n')
				if !blank(k) {
					d.opaque(s.mark(), "unknown_element", k)
				}
			case inline[k.Name]:
				walk(k)
			default:
				d.opaque(s.mark(), "unknown_element", k)
			}
		}
	}
	walk(n)
	return b.String()
}

func external(href string) bool {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "//") || strings.HasPrefix(href, `\\`) {
		return true
	}
	scheme, _, found := strings.Cut(href, ":")
	return found && scheme != "" && !strings.ContainsAny(scheme, "/?#")
}

func linkBody(k *xmlverify.Node) bool {
	return k.Name == "ac:plain-text-link-body" || k.Name == "ac:link-body"
}

// targetKey는 링크 글자가 될 수 있는 대상 속성 이름이다.
func targetKey(name string) string {
	switch name {
	case "ri:page", "ri:blog-post":
		return "ri:content-title"
	case "ri:attachment":
		return "ri:filename"
	case "ri:url":
		return "ri:value"
	}
	return ""
}

func (d *deriver) link(s *stream, n *xmlverify.Node) {
	var body *xmlverify.Node
	if i := slices.IndexFunc(n.Flow, linkBody); i >= 0 {
		body = n.Flow[i]
	}
	filled := body != nil && len(body.Flow) > 0
	hasBody := filled || body != nil && len(words(body)) > 0
	writes := n.Attrs["ac:anchor"] != "" || slices.ContainsFunc(n.Flow, func(k *xmlverify.Node) bool {
		if k.Name == "" {
			return strings.TrimSpace(k.Text) != ""
		}
		key := targetKey(k.Name)
		return key != "" && k.Attrs[key] != ""
	})
	if filled {
		writes = len(words(body)) > 0
	}
	if writes {
		d.start(s, "")
	}
	var label, labelID string
	targeted := false
	for _, k := range n.Flow {
		if isTarget(k.Name) {
			if targeted { // 대상은 하나만 인정한다.
				d.opaque(s.mark(), "unknown_element", k)
				continue
			}
			targeted = true
		}
		switch {
		case k.Name == "":
			d.text(s, k.Text)
			continue
		case linkBody(k):
			d.children(s, k)
			continue
		}
		if key := targetKey(k.Name); key != "" {
			label, labelID = k.Attrs[key], k.ID+"/@"+key
		}
		switch k.Name {
		case "ri:attachment":
			d.attachment(s, k, true)
		case "ri:page", "ri:blog-post":
			d.stray(s.mark(), k)
			if label == "" && !hasBody {
				d.report(s.mark(), "external_ref", labelled(k), own(k)...)
			}
			d.nested(s.position(), k, true)
		case "ri:url", "ri:user", "ri:space", "ri:content-entity", "ri:shortcut":
			d.stray(s.mark(), k)
			detail := labelled(k)
			if k.Name == "ri:url" {
				detail = k.Attrs["ri:value"]
			}
			d.report(s.mark(), "external_ref", detail, own(k)...)
			d.nested(s.position(), k, true)
		default:
			d.opaque(s.mark(), "unknown_element", k)
		}
	}
	if !hasBody {
		if label == "" {
			label, labelID = n.Attrs["ac:anchor"], n.ID+"/@ac:anchor"
		}
		if label != "" {
			p := d.start(s, "")
			p.labels = append(p.labels, label)
			p.raw.WriteByte(1)
			d.used[labelID] = true
		}
	}
	d.locs[n] = s.position()
	for _, k := range n.Kids {
		if k.Name != "" {
			d.locs[k] = d.locs[n]
		}
	}
}

// stray는 참조 요소에 직접 쓴 글자를 보고한다.
func (d *deriver) stray(loc string, n *xmlverify.Node) {
	var text []string
	var units []unit
	for _, k := range n.Kids {
		if k.Name == "" {
			text = append(text, strings.TrimSpace(k.Text))
			units = append(units, textUnit(k))
		}
	}
	if len(units) > 0 {
		d.report(loc, "unknown_element", n.Name+": "+strings.Join(text, " "), append(units, elementUnit(n))...)
	}
}

func pageReference(name string) bool {
	return name == "ri:page" || name == "ri:blog-post" || name == "ri:content-entity"
}

// nested는 참조 요소의 자식을 본다. 첨부만 소속 대상을 자식으로 가질 수 있다.
func (d *deriver) nested(loc string, n *xmlverify.Node, inLink bool) {
	for _, k := range n.Kids {
		switch {
		case k.Name == "":
		case n.Name == "ri:attachment" && pageReference(k.Name):
			if inLink {
				d.stray(loc, k)
			}
			d.nested(loc, k, inLink)
		default:
			d.opaque(loc, "unknown_element", k)
		}
	}
}

func (d *deriver) attachment(s *stream, n *xmlverify.Node, inLink bool) {
	if inLink {
		d.stray(s.mark(), n)
	}
	d.nested(s.mark(), n, inLink)
	name := n.Attrs["ri:filename"]
	units := own(n)
	var owners []string
	for _, k := range n.Kids {
		if pageReference(k.Name) {
			owners = append(owners, attributeList(k))
			units = append(units, own(k)...)
		}
	}
	switch {
	case len(owners) > 0:
		d.report(s.mark(), "external_ref", "다른 페이지의 첨부: "+name+" ("+strings.Join(owners, ", ")+")", units...)
	case name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || len(name) >= 2 && name[1] == ':':
		d.report(s.mark(), "attachment_missing", "허용하지 않는 첨부 이름: "+name, units...)
	case !d.present(name):
		d.report(s.mark(), "attachment_missing", name, units...)
	}
}

// present는 첨부 폴더와 파일이 링크가 아닌 실물인지 본다.
func (d *deriver) present(name string) bool {
	dir, err := os.Lstat(d.attachments)
	if err != nil || !dir.IsDir() {
		return false
	}
	info, err := os.Lstat(filepath.Join(d.attachments, name))
	return err == nil && info.Mode().IsRegular()
}

func (d *deriver) image(s *stream, n *xmlverify.Node) {
	detail := labelled(n)
	var targets []*xmlverify.Node
	for _, k := range n.Kids {
		if k.Name == "ri:attachment" || k.Name == "ri:url" {
			targets = append(targets, k)
			detail = k.Attrs[targetKey(k.Name)]
		}
	}
	src := n.Attrs["src"]
	if src != "" {
		detail = src
	}
	if w := words(n); len(w) > 0 {
		detail += ": " + strings.Join(w, " ")
	}
	d.report(s.mark(), "image", detail, subtree(n)...)
	if !s.inCell && s.current == nil {
		d.doc.Gaps[len(d.doc.Gaps)-1].After = fmt.Sprintf("%s/p[%d]", s.base, s.paragraphs)
	}
	var caption func(string, *xmlverify.Node)
	caption = func(loc string, c *xmlverify.Node) {
		for _, k := range c.Kids {
			switch {
			case k.Name == "":
			case k.Name == "p" || inline[k.Name] || k.Name == "br" && blank(k):
				caption(loc, k)
			default:
				d.opaque(loc, "unknown_element", k)
			}
		}
	}
	for _, k := range n.Kids {
		switch {
		case k.Name == "", k.Name == "ri:attachment", k.Name == "ri:url":
		case k.Name == "ac:caption" && n.Name == "ac:image":
			caption(s.mark(), k)
		default:
			d.opaque(s.mark(), "unknown_element", k)
		}
	}
	if external(src) {
		d.report(s.mark(), "external_ref", src, attrUnit(n, "src"))
	}
	for _, k := range targets {
		if k.Name == "ri:attachment" {
			d.attachment(s, k, false)
			continue
		}
		d.report(s.mark(), "external_ref", k.Attrs["ri:value"], own(k)...)
		d.nested(s.mark(), k, false)
	}
}

// arguments는 매크로 인자를 분류한 결과다.
type arguments struct {
	shown                   []string // 누락 설명에 적을 "이름=값"
	claimed, empty          []unit
	others, refs, resources []*xmlverify.Node
	named                   map[*xmlverify.Node]unit // 값 없는 인자의 이름을 함께 보고할 노드
}

func (a *arguments) add(param *xmlverify.Node) {
	before := [3]int{len(a.others), len(a.refs), len(a.resources)}
	values := words(param)
	var walk func(*xmlverify.Node)
	walk = func(n *xmlverify.Node) {
		switch {
		case n.Name == "":
		case n.Name == "ri:attachment":
			a.resources = append(a.resources, n)
			values = append(values, n.Attrs["ri:filename"])
		case n.Name == "ri:url":
			a.resources = append(a.resources, n)
		case pageReference(n.Name) || n.Name == "ri:space" || n.Name == "ri:user" || n.Name == "ri:shortcut":
			a.refs = append(a.refs, n)
		case n.Name == "ac:link" || inline[n.Name] || (n.Name == "br" || n.Name == "hr") && blank(n):
			for _, k := range n.Kids {
				walk(k)
			}
		default:
			a.others = append(a.others, n)
		}
	}
	for _, k := range param.Kids {
		walk(k)
	}
	name, ok := param.Attrs["ac:name"]
	switch {
	case len(values) > 0:
		a.shown = append(a.shown, name+"="+strings.Join(values, " "))
		a.claimed = append(a.claimed, subtree(param)...)
	case ok:
		u := attrUnit(param, "ac:name")
		a.empty = append(a.empty, u)
		for i, list := range [][]*xmlverify.Node{a.others, a.refs, a.resources} {
			if len(list) > before[i] {
				a.named[list[before[i]]] = u
				break
			}
		}
	}
}

func (d *deriver) macro(s *stream, n *xmlverify.Node) {
	s.macros++
	loc := fmt.Sprintf("%s/macro[%d]", s.base, s.macros)
	d.locs[n] = loc
	s.sawStructure = s.sawStructure || s.inCell
	name, hasName := n.Attrs["ac:name"]
	lang := languageParameter(n)
	args := arguments{named: map[*xmlverify.Node]unit{}}
	var bodies []*xmlverify.Node
	for _, k := range n.Kids {
		switch k.Name {
		case "":
			args.others = append(args.others, k)
		case "ac:parameter":
			d.locs[k] = loc
			if k == lang {
				d.used[k.ID+"/@ac:name"] = true
				continue
			}
			args.add(k)
		case "ac:plain-text-body", "ac:rich-text-body":
			bodies = append(bodies, k)
		default:
			args.others = append(args.others, k)
		}
	}
	if len(bodies) == 0 || !knownMacros[name] || len(args.shown) > 0 {
		reason := map[string]string{"chart": "chart", "drawio": "diagram", "gliffy": "diagram",
			"multimedia": "embedded_object", "widget": "embedded_object"}[name]
		if reason == "" {
			reason = "macro"
		}
		units := []unit{elementUnit(n)}
		if hasName {
			units = append(units, attrUnit(n, "ac:name"))
		}
		units = append(append(units, args.claimed...), args.empty...)
		d.report(loc, reason, strings.Join(append([]string{name}, args.shown...), "; "), units...)
	} else {
		d.used[n.ID+"/@ac:name"] = true
	}
	named := func(k *xmlverify.Node) []unit {
		if u, ok := args.named[k]; ok {
			return []unit{u}
		}
		return nil
	}
	for _, k := range args.others {
		if k.Name == "" {
			d.report(loc, "unknown_element", ": "+strings.TrimSpace(k.Text), textUnit(k))
		} else {
			d.opaque(loc, "unknown_element", k, named(k)...)
		}
	}
	for _, k := range args.refs {
		d.report(loc, "external_ref", attributeList(k), append(own(k), named(k)...)...)
		d.nested(loc, k, false)
	}
	for _, k := range args.resources {
		if k.Name == "ri:url" {
			d.report(loc, "external_ref", k.Attrs["ri:value"], append(own(k), named(k)...)...)
			d.nested(loc, k, false)
		} else {
			d.attachment(&stream{base: loc, inCell: true}, k, false)
		}
	}
	if len(bodies) == 0 {
		return
	}
	d.close(s)
	trail := d.trail
	inner := &stream{base: loc}
	for _, b := range bodies {
		d.locs[b] = loc
		if b.Name == "ac:rich-text-body" {
			d.section(inner, b)
			continue
		}
		if lang != nil {
			inner.language = lang.Content
		}
		p := d.start(inner, "code")
		p.raw.WriteString(d.verbatim(inner, b))
		d.close(inner)
	}
	d.trail = trail
}

func (d *deriver) table(s *stream, n *xmlverify.Node) {
	d.close(s)
	s.tables++
	loc := fmt.Sprintf("%s/tbl[%d]", s.base, s.tables)
	d.locs[n] = loc
	s.sawStructure = s.sawStructure || s.inCell
	var rows []*xmlverify.Node
	var gather func(*xmlverify.Node, bool)
	gather = func(part *xmlverify.Node, top bool) {
		for _, k := range part.Kids {
			switch {
			case k.Name == "tr":
				rows = append(rows, k)
			case top && (k.Name == "thead" || k.Name == "tbody" || k.Name == "tfoot"):
				d.locs[k] = loc
				gather(k, false)
			case k.Name == "col" && blank(k), k.Name == "colgroup" && colsBlank(k):
				d.skip(k)
			case k.Name == "":
				d.report(loc, "unknown_element", strings.TrimSpace(k.Text), textUnit(k))
			default:
				d.opaque(loc, "unknown_element", k)
			}
		}
	}
	gather(n, true)
	if len(rows) == 0 {
		d.doc.Ignored["table"]++
	}
	// Later data cells can change the direction of an unscoped th.
	type headingCell struct {
		row, col, height, width, index int
		empty                          bool
		scope                          string
	}
	var headers []headingCell
	dataRows, dataCols := map[int]bool{}, map[int]bool{}
	taken := map[[2]int]bool{}
	for r, tr := range rows {
		row := fmt.Sprintf("%s/r[%d]", loc, r+1)
		d.locs[tr] = row
		col := 1
		for _, c := range tr.Kids {
			if d.err != nil {
				return
			}
			switch {
			case c.Name == "":
				d.report(row, "unknown_element", strings.TrimSpace(c.Text), textUnit(c))
				continue
			case c.Name != "td" && c.Name != "th":
				d.opaque(row, "unknown_element", c)
				continue
			}
			for taken[[2]int{r, col}] {
				col++
			}
			size := [2]int{1, 1}
			for i, limit := range []int{maxRowSpan, maxColSpan} {
				v := c.Attrs[[]string{"rowspan", "colspan"}[i]]
				if v == "" {
					continue
				}
				var err error
				size[i], err = strconv.Atoi(strings.TrimSpace(v))
				if err != nil || size[i] < 1 || size[i] > limit {
					d.err = fmt.Errorf("%s: 잘못된 병합 값", row)
					return
				}
			}
			if d.cells += size[0] * size[1]; d.cells > maxGridCells {
				d.err = fmt.Errorf("표 칸 수: %w", errBig)
				return
			}
			for i := range size[0] {
				for j := range size[1] {
					taken[[2]int{r + i, col + j}] = true
				}
			}
			d.used[c.ID+"/@rowspan"], d.used[c.ID+"/@colspan"] = true, true
			rs, cs := size[0], size[1]
			at := fmt.Sprintf("%s/c[%d]", row, col)
			if c.Name == "th" {
				d.used[c.ID+"/@scope"] = true
			}
			index := len(d.doc.Blocks)
			d.cell(c, at, size)
			if c.Name == "td" {
				for i := range rs {
					dataRows[r+i] = true
				}
				for j := range cs {
					dataCols[col+j] = true
				}
			} else {
				empty := index == len(d.doc.Blocks) || d.doc.Blocks[index].Loc != at
				if empty {
					index = len(d.doc.Cells) - 1
				}
				headers = append(headers, headingCell{r, col, rs, cs, index, empty, c.Attrs["scope"]})
			}
			col += size[1]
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
			direction = "col"
			for i := h.row; i < h.row+h.height; i++ {
				if dataRows[i] {
					direction = "row"
					break
				}
			}
			if direction == "row" {
				for j := h.col; j < h.col+h.width; j++ {
					if dataCols[j] {
						direction = "unknown"
						break
					}
				}
			}
		}
		if h.empty {
			d.doc.Cells[h.index].Header = direction
		} else {
			d.doc.Blocks[h.index].Header = direction
		}
	}
}

func (d *deriver) cell(n *xmlverify.Node, loc string, size [2]int) {
	d.locs[n] = loc
	at, gaps := len(d.doc.Blocks), len(d.doc.Gaps)
	b := model.Block{Loc: loc, Kind: "table_cell", ListDepth: d.depth, Headings: d.headingPath(len(d.trail))}
	if size != [2]int{1, 1} {
		b.RowSpan, b.ColSpan = size[0], size[1]
	}
	trail := d.trail
	s := &stream{base: loc, inCell: true}
	d.section(s, n)
	d.trail = trail
	b.Text = strings.Join(s.lines, "\n")
	if slices.ContainsFunc(s.depths, func(v int) bool { return v != b.ListDepth }) {
		b.ParagraphDepths = s.depths
	}
	if b.Text != "" {
		d.doc.Blocks = slices.Insert(d.doc.Blocks, at, b) // 칸이 안쪽 블록보다 앞선다.
	} else {
		d.doc.Cells = append(d.doc.Cells, model.Cell{Loc: loc, RowSpan: size[0], ColSpan: size[1]})
		if !s.sawStructure && len(d.doc.Gaps) == gaps {
			d.doc.Ignored[n.Name]++
		}
	}
}

// leftovers는 블록에도 누락에도 가지 못한 속성을 요소마다 한 행으로 적고, 모든 요소의
// 위치를 확정한다.
func (d *deriver) leftovers(root *xmlverify.Node) {
	reported := xmlverify.Reported(d.doc.Gaps)
	var walk func(*xmlverify.Node, string)
	walk = func(n *xmlverify.Node, loc string) {
		if d.locs[n] == "" {
			d.locs[n] = loc
		}
		loc = d.locs[n]
		var units []unit
		var shown []string
		for _, k := range attrKeys(n) {
			if u := attrUnit(n, k); !d.used[u.id] && !reported[u.id] {
				units = append(units, u)
				shown = append(shown, k+"="+u.value)
			}
		}
		if len(units) > 0 {
			reason := "unsupported"
			switch {
			case strings.HasPrefix(n.Name, "ri:"), n.Name == "a", n.Name == "ac:link":
				reason = "external_ref"
			case n.Name == "ac:parameter", n.Name == "ac:structured-macro", n.Name == "ac:macro":
				reason = "macro"
			}
			d.report(loc, reason, n.Name+" "+strings.Join(shown, " "), units...)
		}
		for _, k := range n.Kids {
			if k.Name != "" {
				walk(k, loc)
			}
		}
	}
	walk(root, "body")
}

// ownerLocs는 요소 ID별 위치다. 처리 지시문의 위치를 찾는 데 쓴다.
func (d *deriver) ownerLocs() map[string]string {
	m := make(map[string]string, len(d.locs))
	for n, loc := range d.locs {
		m[n.ID] = loc
	}
	return m
}
