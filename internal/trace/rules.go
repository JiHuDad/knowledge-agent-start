package trace

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

type node struct {
	end        End
	kind       string
	features   []string
	evidence   validate.Evidence
	sourceHash string
	refs       []reference
}

type reference struct {
	id, marker string
	ev         validate.Evidence
}

type coverageState struct {
	fact   bool
	hashes []string
}

type coverage struct {
	end      End
	link     string
	incoming bool
}

type engine struct {
	cfg         *validate.Config
	masker      *mask.Masker
	patterns    map[string]*regexp.Regexp
	orgPatterns []*regexp.Regexp
	tokens      *regexp.Regexp
	markers     map[string]string
	items       map[string]*node
	nodes       []*node
	decisions   map[string]Decision
	covered     map[coverage]*coverageState
	hasCode     bool
	result      Result
}

// Rules performs the same preflight and rules as the CLI without file I/O.
func Rules(cfg *validate.Config, items []*validate.Item, docs []model.Document) (Result, error) {
	return Evaluate(cfg, items, docs, nil, nil)
}

// Evaluate also accepts validation issues from the file loaders. ParseItem may
// return a partially filled item along with violations, so never discard these.
func Evaluate(cfg *validate.Config, items []*validate.Item, docs []model.Document, issues []validate.Issue, decisions []Decision) (Result, error) {
	if cfg == nil {
		return Result{}, fmt.Errorf("missing configuration")
	}
	m, err := mask.New(cfg.Task.Mask)
	if err != nil {
		return Result{}, err
	}
	if err := validateDecisions(decisions); err != nil {
		return Result{}, err
	}
	e := engine{
		cfg: cfg, masker: m, markers: map[string]string{}, patterns: map[string]*regexp.Regexp{}, items: map[string]*node{},
		decisions: map[string]Decision{}, covered: map[coverage]*coverageState{},
		result: Result{
			Mentions: []Mention{}, SimilarIDs: []SimilarID{}, AbbreviatedIDs: []AbbreviatedID{},
			TableRows: []TableRow{}, OrgRefs: []OrgRef{}, Warnings: []Warning{}, Waived: []Candidate{},
			Groups: []Candidate{}, Links: []Candidate{}, Mismatches: []Candidate{},
			Questions: []Pending{}, Skipped: []Skipped{}, Unmatched: []string{}, NotEvaluated: []string{},
			Accepted: []Decision{}, Rejected: []Decision{}, Recheck: []Decision{},
		},
	}
	for name, marker := range cfg.TraceMarkers() {
		if _, known := cfg.Links[name]; !known || strings.TrimSpace(marker) == "" || e.markers[marker] != "" {
			return Result{}, fmt.Errorf("invalid trace.link_markers")
		}
		e.markers[marker] = name
	}
	// Find the longest configured ID first. Only its immediate neighbors
	// determine whether it belongs to a larger token.
	var parts []string
	for _, kind := range slices.Sorted(maps.Keys(cfg.Kinds)) {
		pattern, err := validate.IDPattern(cfg, kind)
		if err != nil {
			return Result{}, err
		}
		e.patterns[kind] = pattern
		parts = append(parts, "(?:"+pattern.String()+")")
	}
	for _, pattern := range cfg.Trace.RefPatterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return Result{}, fmt.Errorf("invalid trace.ref_patterns")
		}
		re.Longest()
		e.orgPatterns = append(e.orgPatterns, re)
		fragment, err := orgFragment(pattern)
		if err != nil {
			return Result{}, fmt.Errorf("invalid trace.ref_patterns")
		}
		parts = append(parts, "(?:"+fragment+")")
	}
	e.tokens, err = regexp.Compile(strings.Join(parts, "|"))
	if err != nil {
		return Result{}, fmt.Errorf("invalid trace ID expression")
	}
	e.tokens.Longest()
	for _, d := range decisions {
		d.Reason = e.safe(d.Reason)
		d.By = e.safe(d.By)
		e.decisions[d.ID] = d
	}
	e.preflight(items, docs, issues)
	e.mentions()
	for _, n := range e.nodes {
		e.references(n)
	}
	e.sharedRefs()
	e.require()
	for _, d := range e.decisions {
		e.result.Recheck = append(e.result.Recheck, d)
	}
	e.result.finish()
	return e.result, nil
}

func (e *engine) safe(s string) string {
	out, _ := e.masker.Text(s)
	return out
}

type idHit struct {
	start, end int // byte range including any abbreviated numbers
	id, typ    string
}

// Search inside prose and larger tokens even for anchored patterns.
// classifyID still checks the original expression against the isolated ID.
func orgFragment(pattern string) (string, error) {
	expr, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return "", err
	}
	var relax func(*syntax.Regexp)
	relax = func(r *syntax.Regexp) {
		switch r.Op {
		case syntax.OpWordBoundary, syntax.OpBeginText, syntax.OpEndText, syntax.OpBeginLine, syntax.OpEndLine:
			r.Op = syntax.OpEmptyMatch
		}
		for _, sub := range r.Sub {
			relax(sub)
		}
	}
	relax(expr)
	return expr.String(), nil
}

// An exact kind takes precedence over an organization pattern.
func (e *engine) classifyID(id string) string {
	for _, p := range e.patterns {
		if p.FindString(id) == id {
			return "kind_id"
		}
	}
	for _, p := range e.orgPatterns {
		if p.FindString(id) == id {
			return "org_id"
		}
	}
	return ""
}

func asciiAlnum(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9'
}

// Extend in either direction only across a connector followed by an
// ASCII letter or digit. This leaves emphasis and punctuation outside.
func idBounds(text string, floor, start, end int) (int, int) {
	const connectors = "-_.~∼～〜–‐‑＿．"
	for start > floor {
		if asciiAlnum(text[start-1]) {
			start--
			continue
		}
		r, size := utf8.DecodeLastRuneInString(text[:start])
		if !strings.ContainsRune(connectors, r) || start-size <= floor || !asciiAlnum(text[start-size-1]) {
			break
		}
		start -= size + 1
	}
	for end < len(text) {
		if asciiAlnum(text[end]) {
			end++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[end:])
		if !strings.ContainsRune(connectors, r) || end+size >= len(text) || !asciiAlnum(text[end+size]) {
			break
		}
		end += size + 1
	}
	return start, end
}

var abbreviatedSuffix = regexp.MustCompile(`^(?:[/,|][0-9]+)+`)

func (e *engine) ids(text string) []idHit {
	var hits []idHit
	consumed := 0
	spans := e.tokens.FindAllStringIndex(text, -1)
	for i, span := range spans {
		if span[0] < consumed || span[0] == span[1] {
			continue
		}
		start, end := idBounds(text, consumed, span[0], span[1])
		id := text[start:end]
		typ := "similar_id"
		if start == span[0] && end == span[1] {
			typ = e.classifyID(id)
			// A complete ID can itself start with a number. Stop before
			// the next match, even in a chain like REQ-001/002/003-SPEC.
			limit := len(text)
			if i+1 < len(spans) {
				limit = spans[i+1][0]
			}
			end += len(abbreviatedSuffix.FindString(text[end:limit]))
		}
		consumed = end
		if typ != "" && e.safe(id) == id && !strings.Contains(id, "[가림:") {
			hits = append(hits, idHit{start, end, id, typ})
		}
	}
	return hits
}

// Only consume the contiguous comment prefix of a function. Stop permanently
// at the first code token, before any signature literals or body comments.
func attachedComments(lines []string) map[int]string {
	comments := map[int]string{}
	inBlock := false
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if !inBlock {
			switch {
			case s == "":
				clear(comments)
				continue
			case strings.HasPrefix(s, "//"):
				comments[i] = strings.TrimSpace(strings.TrimPrefix(s[2:], "/"))
				continue
			case strings.HasPrefix(s, "/*"):
				s = s[2:]
				inBlock = true
			default:
				return comments
			}
		}
		body, tail, closed := strings.Cut(s, "*/")
		comments[i] = strings.TrimSpace(strings.TrimPrefix(body, "*"))
		if closed {
			inBlock = false
			if strings.TrimSpace(tail) != "" {
				return comments
			}
		}
	}
	// No signature followed the comments.
	return nil
}

var (
	rowLoc   = regexp.MustCompile(`^(.*/(?:r|row|tr)\[[0-9]+\])(?:/|$)`)
	cellLoc  = regexp.MustCompile(`^(L[0-9]+-L[0-9]+)/c\[[0-9]+\]`)
	sheetLoc = regexp.MustCompile(`^(sheet\[.+\])/[A-Za-z]+([0-9]+)$`)
)

func tableRow(loc, line string, index, count int) string {
	if m := rowLoc.FindStringSubmatch(loc); m != nil {
		return m[1]
	}
	if m := cellLoc.FindStringSubmatch(loc); m != nil {
		return m[1]
	}
	if m := sheetLoc.FindStringSubmatch(loc); m != nil {
		return m[1] + "/r[" + m[2] + "]"
	}
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "|") && strings.HasSuffix(s, "|") {
		if count > 1 {
			return loc + "/line[" + strconv.Itoa(index+1) + "]"
		}
		return loc
	}
	return ""
}

// An unmarked annotation must consist solely of IDs. Prose can also
// start with an ID (for example, a note saying it is not implemented).
func (e *engine) bareIDs(content string) bool {
	pos := 0
	for _, hit := range e.ids(content) {
		if hit.typ != "kind_id" || strings.Trim(content[pos:hit.start], annotationPunctuation) != "" {
			return false
		}
		pos = hit.end
	}
	return pos > 0 && strings.Trim(content[pos:], annotationPunctuation) == ""
}

const annotationPunctuation = "_ \t,;:.!?()[]{}'\"“”‘’<>«»*`"

// In compact annotations like //Implements:REQ-... the comment syntax and
// marker are outside the ID. Keep byte offsets into the original lines.
func (e *engine) annotationText(lines []string, comments map[int]string) string {
	scan := slices.Clone(lines)
	for i, content := range comments {
		if content == "" {
			continue
		}
		line := lines[i]
		start := strings.Index(line, content)
		end := start + len(content)
		for marker := range e.markers {
			// A word-only marker must not split an ID prefix.
			if rest, ok := strings.CutPrefix(content, marker); ok && strings.HasSuffix(marker, ":") {
				start = max(start, end-len(rest))
			}
		}
		tail := line[end:]
		if strings.HasPrefix(tail, "*/") {
			tail = "  " + tail[2:]
		}
		scan[i] = strings.Repeat(" ", start) + line[start:end] + tail
	}
	return strings.Join(scan, "\n")
}

func (e *engine) scanBlock(ref model.SourceRef, b model.Block, text string, symbol *node, isCode bool) {
	lines := strings.Split(text, "\n")
	var comments map[int]string
	if symbol != nil && b.Kind == "code_function" {
		comments = attachedComments(lines)
		if len(comments) > 0 {
			text = e.annotationText(lines, comments)
		}
	}
	hits := e.ids(text)
	if len(hits) == 0 {
		return
	}
	blockHash := digest(b.Text)
	lineIndex, offset := 0, 0
	bareLine := -1
	for _, hit := range hits {
		ev := validate.Evidence{Source: ref.Source, Path: ref.Path, SHA256: ref.SHA256, Loc: b.Loc, Quote: hit.id}
		if hit.typ == "similar_id" {
			e.result.SimilarIDs = append(e.result.SimilarIDs, SimilarID{Evidence: ev, Token: hit.id})
			continue
		}
		if suffix := text[hit.start+len(hit.id) : hit.end]; suffix != "" {
			abbr := ev
			abbr.Quote = text[hit.start:hit.end]
			if e.safe(abbr.Quote) == abbr.Quote {
				for _, number := range strings.FieldsFunc(suffix, func(r rune) bool { return r < '0' || r > '9' }) {
					e.result.AbbreviatedIDs = append(e.result.AbbreviatedIDs, AbbreviatedID{Evidence: abbr, Token: number})
				}
			}
		}
		for hit.start > offset+len(lines[lineIndex]) {
			offset += len(lines[lineIndex]) + 1
			lineIndex++
		}
		line := lines[lineIndex]
		m := Mention{ID: hit.id, IDType: hit.typ, BlockKind: e.safe(b.Kind), Context: "document",
			Evidence: ev, blockHash: blockHash}
		if isCode {
			m.Context = "code"
			if symbol != nil {
				m.Symbol = symbol.end.Symbol
			}
		} else if row := tableRow(b.Loc, line, lineIndex, len(lines)); row != "" {
			m.TableRow = row
			m.Context = "table_row"
		}
		if content, ok := comments[lineIndex]; ok {
			m.Context = "attached_comment"
			m.Quote = strings.TrimSpace(line)
			// The prefix must end exactly at this occurrence, not another
			// copy of the same ID later in prose or a string.
			contentStart := offset + strings.Index(line, content)
			if hit.typ == "kind_id" && hit.start >= contentStart && hit.end <= contentStart+len(content) {
				prefix := strings.TrimSpace(content[:hit.start-contentStart])
				link := e.markers[prefix]
				if link == "" {
					prefix = strings.TrimRight(prefix, "_ \t([{<‘“«\"'*`")
					link = e.markers[prefix]
				}
				m.HasLinkMarker = link != ""
				if prefix == "" && e.bareIDs(content) {
					bareLine = lineIndex
				}
				if m.HasLinkMarker || bareLine == lineIndex {
					symbol.refs = append(symbol.refs, reference{hit.id, link, m.Evidence})
				}
			}
		}
		e.result.Mentions = append(e.result.Mentions, m)
	}
}

func (e *engine) mentions() {
	type location struct{ source, path, loc string }
	rows := map[location]int{}
	broken := map[string]bool{}
	for i := range e.result.Mentions {
		m := &e.result.Mentions[i]
		if m.TableRow != "" {
			key := location{m.Source, m.Path, m.TableRow}
			idx, ok := rows[key]
			if !ok {
				idx = len(e.result.TableRows)
				rows[key] = idx
				e.result.TableRows = append(e.result.TableRows, TableRow{m.Source, m.Path, m.SHA256, m.TableRow, nil})
			}
			row := &e.result.TableRows[idx]
			row.RowIDs = append(row.RowIDs, m.ID)
		}
		if m.IDType != "kind_id" {
			continue
		}
		m.ValidItem = e.items[m.ID] != nil
		if m.ValidItem {
			continue
		}
		// One finding per source location and missing ID, including blocks
		// without an item or a symbol. Every occurrence remains a mention.
		id := "MIS-" + digest([]string{"broken_reference", m.Source, m.Path, m.Loc, m.ID})[:12]
		if broken[id] {
			continue
		}
		broken[id] = true
		ends := []End{}
		if m.Symbol != "" {
			ends = append(ends, End{Symbol: m.Symbol})
		}
		c := candidate("MIS", "broken_reference", "rule:R3", "fact", "유효한 대상 항목이 없음 "+m.ID, ends, m.Evidence)
		c.ID = id
		c.MissingID = m.ID
		c.SourceSHA256 = m.blockHash
		e.mismatch(c)
	}
}

func (e *engine) choices(from, to *node, marker string) []string {
	var names []string
	for name, rule := range e.cfg.Links {
		if (marker == "" || name == marker) && slices.Contains(rule.From, from.kind) && slices.Contains(rule.To, to.kind) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (e *engine) references(n *node) {
	// Prefer an explicit marker over a bare reference to the same target.
	links := map[string]Candidate{}
	pending := map[string]Pending{}
	for _, ref := range n.refs {
		to := e.items[ref.id]
		if to == nil {
			continue
		}
		names := e.choices(n, to, ref.marker)
		if len(names) > 1 {
			for i := range names {
				names[i] = e.safe(names[i])
			}
			pending[ref.id] = Pending{n.end, to.end, names}
			continue
		}
		if len(names) == 0 {
			continue
		}
		basis, reason := "hypothesis", "함수 앞 주석에 대상 ID만 명시"
		if ref.marker != "" {
			basis, reason = "fact", "함수 앞 주석에 관계 표시와 대상 ID 명시"
		}
		c := candidate("LNK", e.safe(names[0]), "rule:R1", basis, reason, []End{n.end, to.end}, ref.ev, to.evidence)
		if prev, ok := links[c.ID]; !ok || prev.Basis != "fact" && c.Basis == "fact" {
			links[c.ID] = c
		}
	}
	for _, c := range links {
		delete(pending, c.Ends[1].Item)
		e.publishLink(c, n, e.items[c.Ends[1].Item])
	}
	for _, q := range pending {
		e.result.Questions = append(e.result.Questions, q)
	}
}

func (e *engine) publishLink(c Candidate, from, to *node) {
	c.SourceSHA256 = digest([]string{from.sourceHash, to.sourceHash})
	if !e.review(&c) {
		return
	}
	e.result.Links = append(e.result.Links, c)
	for _, key := range []coverage{{from.end, c.Type, false}, {to.end, c.Type, true}} {
		state := e.covered[key]
		if state == nil {
			state = &coverageState{}
			e.covered[key] = state
		}
		state.fact = state.fact || c.Basis == "fact"
		state.hashes = append(state.hashes, c.CandidateSHA256)
	}
}

// R2 joins only items citing a block with the organization ID. The table
// row, other cells and extracted body text are never part of this join.
func (e *engine) sharedRefs() {
	refs := e.result.OrgRefs
	slices.SortFunc(refs, func(a, b OrgRef) int {
		return cmp.Or(cmp.Compare(a.OrgID, b.OrgID), cmp.Compare(a.Item, b.Item), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Loc, b.Loc))
	})
	seen := map[string]bool{}
	for i, a := range refs {
		if i > 0 && refs[i-1].OrgID == a.OrgID && refs[i-1].Item == a.Item {
			continue
		}
		for j := i + 1; j < len(refs) && refs[j].OrgID == a.OrgID; j++ {
			b := refs[j]
			if refs[j-1].Item == b.Item {
				continue
			}
			from, to := e.items[a.Item], e.items[b.Item]
			reason := "같은 조직 ID 인용 " + a.OrgID
			if from.kind == to.kind {
				c := candidate("GRP", "group", "rule:R2", "hypothesis", reason, []End{from.end, to.end}, a.Evidence, b.Evidence)
				if !seen[c.ID] {
					seen[c.ID] = true
					c.SourceSHA256 = digest([]string{from.sourceHash, to.sourceHash})
					if e.review(&c) {
						e.result.Groups = append(e.result.Groups, c)
					}
				}
				continue
			}
			for _, pair := range [][2]OrgRef{{a, b}, {b, a}} {
				x, y := pair[0], pair[1]
				src, dst := e.items[x.Item], e.items[y.Item]
				for _, name := range e.choices(src, dst, "") {
					c := candidate("LNK", e.safe(name), "rule:R2", "hypothesis", reason, []End{src.end, dst.end}, x.Evidence, y.Evidence)
					if !seen[c.ID] {
						seen[c.ID] = true
						e.publishLink(c, src, dst)
					}
				}
			}
		}
	}
}

func (e *engine) mismatch(c Candidate) {
	if e.review(&c) {
		e.result.Mismatches = append(e.result.Mismatches, c)
	}
}

func (e *engine) require() {
	rules := maps.Clone(e.cfg.Trace.Require)
	if rules == nil {
		rules = map[string]validate.RequireRule{}
	}
	if _, ok := rules["unsupported_code"]; !ok {
		rules["unsupported_code"] = validate.RequireRule{Kind: "code", Link: "implements"}
	}
	for name, rule := range rules {
		incoming := strings.HasPrefix(name, "missing_")
		link := e.cfg.Links[rule.Link]
		opposite := link.To
		if incoming {
			opposite = link.From
		}
		codeOnly := len(opposite) > 0 && !slices.ContainsFunc(opposite, func(k string) bool { return k != "code" && k != "test_code" })
		if !e.hasCode && (codeOnly || rule.Kind == "code" || rule.Kind == "test_code" || name == "missing_implementation") {
			e.result.NotEvaluated = append(e.result.NotEvaluated, name)
			continue
		}
		for _, n := range e.nodes {
			state := e.covered[coverage{n.end, rule.Link, incoming}]
			if rule.Kind != n.kind || state != nil && state.fact {
				continue
			}
			if rule.Features != nil && !slices.ContainsFunc(n.features, func(f string) bool { return slices.Contains(rule.Features, f) }) {
				continue
			}
			c := candidate("MIS", name, "rule:R7", "hypothesis", e.safe(rule.Link)+" 연결 없음", []End{n.end}, n.evidence)
			c.SourceSHA256 = n.sourceHash
			if state != nil {
				slices.Sort(state.hashes)
				c.SourceSHA256 = digest(append([]string{n.sourceHash}, state.hashes...))
				c.Coverage = "candidate"
				c.Reason = e.safe(rule.Link) + " 후보 있음, 확인 필요"
			}
			e.mismatch(c)
		}
	}
}

func matches(patterns []string, filename string, matchBase bool) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, filename); ok {
			return true
		}
		if matchBase && !strings.Contains(p, "/") {
			if ok, _ := path.Match(p, path.Base(filename)); ok {
				return true
			}
		}
	}
	return false
}

func (e *engine) code(doc model.Document) map[int]*node {
	symbols := map[int]*node{}
	e.hasCode = true
	file := strings.ReplaceAll(doc.Ref.Path, `\`, "/")
	role := "code"
	if matches(e.cfg.Trace.TestPaths, file, true) {
		role = "test_code"
	}
	var features []string
	for name, patterns := range e.cfg.Trace.CodeFeatures {
		if matches(patterns, file, false) {
			features = append(features, name)
		}
	}
	if len(features) == 0 {
		e.result.Unmatched = append(e.result.Unmatched, e.safe(doc.Ref.Source+":"+file))
	}
	names := map[string]int{}
	nameOf := func(b model.Block) string {
		if len(b.Headings) == 0 {
			return b.Loc
		}
		return strings.Join(b.Headings, "::")
	}
	for _, b := range doc.Blocks {
		names[nameOf(b)]++
	}
	for i, b := range doc.Blocks {
		switch b.Kind {
		case "code_function", "code_type", "code_const", "code_macro":
		default:
			continue
		}
		symbol := doc.Ref.Source + ":" + file + "#" + nameOf(b)
		if names[nameOf(b)] > 1 {
			symbol += "@" + b.Loc
		}
		if strings.TrimSpace(b.Text) == "" || b.Loc == "" || e.safe(symbol) != symbol ||
			e.safe(b.Loc) != b.Loc || e.safe(b.Text) != b.Text {
			e.skip(doc.Ref.Source+":"+file, "code.invalid_or_sensitive_block")
			continue
		}
		n := &node{
			end: End{Symbol: symbol}, kind: role, features: features,
			evidence: validate.Evidence{Source: doc.Ref.Source, Path: doc.Ref.Path, SHA256: doc.Ref.SHA256, Loc: b.Loc, Quote: b.Text},
		}
		n.sourceHash = digest(n.evidence)
		symbols[i] = n
		e.nodes = append(e.nodes, n)
	}
	return symbols
}

func (r *Result) finish() {
	byID := func(a, b Candidate) int { return cmp.Compare(a.ID, b.ID) }
	slices.SortFunc(r.Links, byID)
	slices.SortFunc(r.Groups, byID)
	slices.SortFunc(r.Waived, byID)
	slices.SortFunc(r.Mismatches, byID)
	slices.SortFunc(r.Questions, func(a, b Pending) int {
		return cmp.Or(cmp.Compare(a.From.String(), b.From.String()), cmp.Compare(a.To.Item, b.To.Item))
	})
	slices.SortFunc(r.Skipped, func(a, b Skipped) int { return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Reason, b.Reason)) })
	r.Skipped = slices.Compact(r.Skipped)
	slices.Sort(r.NotEvaluated)
	slices.Sort(r.Unmatched)
	for _, list := range [][]Decision{r.Accepted, r.Rejected, r.Recheck} {
		slices.SortFunc(list, func(a, b Decision) int { return cmp.Compare(a.ID, b.ID) })
	}
	r.Counts = map[string]int{
		"links": len(r.Links), "mismatches": len(r.Mismatches), "groups": len(r.Groups),
		"questions": len(r.Questions), "skipped": len(r.Skipped),
		"accepted": len(r.Accepted), "rejected": len(r.Rejected), "recheck": len(r.Recheck),
		"unmatched_code_features": len(r.Unmatched), "not_evaluated": len(r.NotEvaluated),
		"mentions": len(r.Mentions), "similar_ids": len(r.SimilarIDs), "abbreviated_ids": len(r.AbbreviatedIDs),
		"org_refs": len(r.OrgRefs), "warnings": len(r.Warnings), "waived": len(r.Waived), "table_rows": len(r.TableRows),
		"rule:R1": 0, "rule:R2": 0, "rule:R3": 0, "rule:R7": 0,
	}
	for _, list := range [][]Candidate{r.Links, r.Groups, r.Mismatches} {
		for _, c := range list {
			r.Counts[c.Type]++
			r.Counts[c.Origin]++
		}
	}
}
