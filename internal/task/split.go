package task

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"kl/internal/model"
)

type part struct {
	blocks []OrderBlock
	input  string
}

// Split only after exclusion. Each retained block contributes one JSON line,
// regardless of the reader's table format.
func split(ref model.SourceRef, prepared []preparedBlock, cells []model.Cell, p prompt, limit int) ([]part, []Skipped, error) {
	capacity := p.capacity(limit)
	orders, overflow := withHeaders(prepared, cells, capacity)
	lines := make([]string, len(prepared))
	boundary := make([]bool, len(prepared))
	for i, b := range prepared {
		if overflow[i] {
			continue
		}
		raw, err := json.Marshal(orders[i])
		if err != nil {
			return nil, nil, err
		}
		lines[i] = string(raw) + "\n"
		if i > 0 {
			prev := prepared[i-1]
			boundary[i] = strings.HasPrefix(b.Kind, "heading") ||
				(!strings.HasPrefix(prev.Kind, "heading") && !slices.Equal(prev.Headings, b.Headings))
		}
	}

	var parts []part
	var skipped []Skipped
	for start := 0; start < len(lines); {
		if overflow[start] || len(lines[start]) > capacity {
			skipped = append(skipped, Skipped{ref, prepared[start].loc, "limit"})
			start++
			continue
		}
		end, last, room := start, start, capacity
		for end < len(lines) && !overflow[end] && len(lines[end]) <= room {
			if boundary[end] {
				last = end
			}
			room -= len(lines[end])
			end++
		}
		if end < len(lines) && !boundary[end] && last > start {
			end = last
		}
		blocks := orders[start:end]
		parts = append(parts, part{blocks, p.render(strings.Join(lines[start:end], ""))})
		start = end
	}
	return parts, skipped, nil
}

// Coordinates are always taken from original locations. Only retained,
// redacted blocks supply the references that leave this package.
var cellSuffix = regexp.MustCompile(`/r\[([0-9]+)\]/c\[([0-9]+)\]$`)
var mdCell = regexp.MustCompile(`^L([0-9]+)-L[0-9]+/c\[([0-9]+)\]$`)

type tableCell struct {
	loc, header             string
	ref                     HeaderRef
	row, col, height, width int
}

// Both directions use the same sweep. Depth increases away from the
// headers, and [start,end) is the range covered across the other axis.
type band struct {
	depth, start, end int
	cell              *tableCell
}

type contextRefs struct {
	cols, rows, firstRow, firstCol []HeaderRef
	size                           int
}

func withHeaders(blocks []preparedBlock, empty []model.Cell, capacity int) ([]OrderBlock, []bool) {
	tables := map[string][]*tableCell{}
	add := func(c *tableCell, id string) {
		m := cellSuffix.FindStringSubmatch(c.loc)
		if m != nil {
			id = strings.TrimSuffix(c.loc, m[0])
		} else {
			m = mdCell.FindStringSubmatch(c.loc)
			if m == nil {
				return
			}
		}
		c.row, _ = strconv.Atoi(m[1])
		c.col, _ = strconv.Atoi(m[2])
		c.height = max(c.height, 1)
		c.width = max(c.width, 1)
		tables[id] = append(tables[id], c)
	}
	for _, b := range blocks {
		if b.table != "" {
			add(&tableCell{b.loc, b.header, HeaderRef{b.Loc, b.Text}, 0, 0, b.RowSpan, b.ColSpan}, b.table)
		}
	}
	for _, c := range empty {
		add(&tableCell{loc: c.Loc, header: c.Header, height: c.RowSpan, width: c.ColSpan}, "")
	}
	refs := map[string]*contextRefs{}
	for _, table := range tables {
		for _, dir := range []string{"col", "row"} {
			bands := make([]band, 0, len(table))
			explicit := false
			for _, c := range table {
				explicit = explicit || c.header == dir
				if dir == "col" {
					bands = append(bands, band{c.row, c.col, c.col + c.width, c})
				} else {
					bands = append(bands, band{c.col, c.row, c.row + c.height, c})
				}
			}
			collectHeaders(bands, dir, explicit, refs, capacity)
		}
	}
	overflow := make([]bool, len(blocks))
	out := make([]OrderBlock, len(blocks))
	for i, b := range blocks {
		o := &out[i]
		o.Block = b.Block
		size := len(b.Text) + len(b.Loc)
		// Visit enclosing cells from the outside in, including textless ones.
		for pos := 0; pos < len(b.loc); {
			j := strings.Index(b.loc[pos:], "/c[")
			if j < 0 {
				break
			}
			pos += j + 3
			end := strings.IndexByte(b.loc[pos:], ']')
			if end < 0 {
				break
			}
			pos += end + 1
			if r := refs[b.loc[:pos]]; r != nil {
				size += r.size
				if size > capacity {
					overflow[i] = true
					break
				}
				o.ColHeaders = append(o.ColHeaders, r.cols...)
				o.RowHeaders = append(o.RowHeaders, r.rows...)
				o.FirstRow = append(o.FirstRow, r.firstRow...)
				o.FirstCol = append(o.FirstCol, r.firstCol...)
			}
		}
	}
	return out, overflow
}

func compareBand(a, b band) int {
	if n := cmp.Compare(a.depth, b.depth); n != 0 {
		return n
	}
	return cmp.Compare(a.start, b.start)
}

func collectHeaders(bands []band, dir string, explicit bool, refs map[string]*contextRefs, capacity int) {
	slices.SortFunc(bands, compareBand)
	// Index ordinary headers separately so a tall table never has to
	// scan every row label per cell. Never expand untrusted Office spans.
	single := map[int][]band{}
	var merged []band
	last := map[[2]int]int{}
	for i, b := range bands {
		candidate := explicit && b.cell.header == dir || !explicit && b.depth == 1
		key := [2]int{b.start, b.end}
		// A new section replaces older headings of exactly the same extent.
		if prev, ok := last[key]; candidate && ok {
			for _, d := range bands[prev+1 : i] {
				if d.cell.header == "" && d.depth > bands[prev].depth && d.depth < b.depth && d.start < b.end && b.start < d.end {
					if b.end == b.start+1 {
						delete(single, b.start)
					} else {
						merged = slices.DeleteFunc(merged, func(h band) bool { return h.start == b.start && h.end == b.end })
					}
					break
				}
			}
		}
		// Stop accumulating as soon as even unescaped references cannot fit.
		var matches []band
		size := 0
		include := func(h band) {
			if h.depth < b.depth && h.start < b.end && b.start < h.end && h.cell.ref.Text != "" {
				size += len(h.cell.ref.Text) + len(h.cell.ref.Loc)
				if size <= capacity {
					matches = append(matches, h)
				}
			}
		}
		if b.end-b.start <= len(single)+1 {
			for k := b.start; k < b.end; k++ {
				for _, h := range single[k] {
					if size > capacity {
						break
					}
					include(h)
				}
			}
		} else {
			for _, hs := range single {
				for _, h := range hs {
					include(h)
				}
			}
		}
		for _, h := range merged {
			include(h)
		}
		if size > 0 {
			slices.SortFunc(matches, compareBand)
			r := refs[b.cell.loc]
			if r == nil {
				r = &contextRefs{}
				refs[b.cell.loc] = r
			}
			r.size += size
			dest := &r.cols
			switch {
			case dir == "row" && explicit:
				dest = &r.rows
			case dir == "row":
				dest = &r.firstCol
			case !explicit:
				dest = &r.firstRow
			}
			for _, h := range matches {
				*dest = append(*dest, h.cell.ref)
			}
		}
		if !candidate {
			continue
		}
		last[key] = i
		if b.end == b.start+1 {
			single[b.start] = append(single[b.start], b)
		} else {
			merged = append(merged, b)
		}
	}
}
