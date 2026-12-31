package task

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

// Keep source locations for coverage and limit reports even when a custom
// rule masks the location in the order.
type preparedBlock struct {
	model.Block
	loc, table, header string
}

type preparedDocument struct {
	blocks  []preparedBlock
	omitted bool
}

func isCSV(doc model.Document, sources []validate.SourceConfig) bool {
	for _, src := range sources {
		if src.Name == doc.Ref.Source && src.Type == "csv" {
			return true
		}
	}
	return strings.EqualFold(path.Ext(doc.Ref.Path), ".csv") || slices.ContainsFunc(doc.Blocks, func(b model.Block) bool {
		return strings.HasPrefix(b.Loc, "row[")
	})
}

// Legacy Markdown exposes source lines but no table ID. A blank line separates
// tables even when there is no intervening block. Only the delimiter just
// below the header may be absent within a table.
type markdownTable struct {
	id       string
	lastLine int
	header   bool
}

func (m *markdownTable) track(line string) string {
	from, to, _ := strings.Cut(line[1:], "-L")
	start, err1 := strconv.Atoi(from)
	end, err2 := strconv.Atoi(to)
	if err1 != nil || err2 != nil || end < start {
		// With no reliable source line, do not infer a new table boundary.
		if m.id == "" {
			m.id = line
		}
		return m.id
	}
	gap := start - m.lastLine
	if m.id == "" || gap > 1 && !(m.header && gap == 2) {
		m.id, m.header = line, true
	} else if gap > 0 {
		m.header = false
	}
	m.lastLine = end
	return m.id
}

func containerID(loc string, md *markdownTable) string {
	if line, _, cell := strings.Cut(loc, "/c["); cell && strings.HasPrefix(line, "L") {
		return md.track(line)
	}
	*md = markdownTable{}
	if strings.HasPrefix(loc, "sheet[") {
		sheet, _, _ := strings.Cut(loc, "/")
		return sheet
	}
	// Everything in an outer table shares its path, including nested tables.
	// PPTX uses the enclosing shape as the table ID.
	if i := strings.Index(loc, "/tbl["); i >= 0 {
		table, _, _ := strings.Cut(loc[i+1:], "/")
		return loc[:i+1+len(table)]
	}
	if shape, _, ok := strings.Cut(loc, "/r["); ok {
		return shape
	}
	return ""
}

func (r redactor) prepare(doc model.Document, mode string, sources []validate.SourceConfig) (preparedDocument, []Skipped) {
	csv := isCSV(doc, sources)
	containers := make([]string, len(doc.Blocks))
	sensitive := make(map[string]bool)
	var md markdownTable
	for i, b := range doc.Blocks {
		id := "csv"
		if !csv {
			id = containerID(b.Loc, &md)
			if b.Table != "" {
				id = b.Table
			}
		}
		containers[i] = id
		if id != "" && !sensitive[id] && (mask.SecretLabel(b.Text) || csv && slices.ContainsFunc(b.Headings, mask.SecretLabel)) {
			sensitive[id] = true
		}
	}

	var result preparedDocument
	var skipped []Skipped
	ref := model.SourceRef{Source: doc.Ref.Source, Path: doc.Ref.Path}
	hidden := make(map[string]bool)
	inKey := false
	for i, b := range doc.Blocks {
		id := containers[i]
		exclude := sensitive[id] || id == "" && mask.SecretLabel(b.Text)
		redact := inKey || sensitive[id]
		inKey = mask.PrivateKeyOpen(b.Text, inKey)
		if exclude || redact {
			hidden[strings.TrimSpace(b.Text)] = true
		}
		if mode != "mask" && exclude {
			skipped = append(skipped, Skipped{ref, b.Loc, "secret"})
			continue
		}
		prepared := preparedBlock{Block: r.block(b, redact), loc: b.Loc}
		if b.Kind == "table_cell" && !csv {
			prepared.table, prepared.header = id, b.Header
		}
		result.blocks = append(result.blocks, prepared)
	}
	// Keep only genuine retained parent locations and use the same masked
	// spelling as their blocks. Do not mutate the reader's slices.
	parents := make(map[string]string, len(result.blocks))
	for _, b := range result.blocks {
		parents[b.loc] = b.Loc
	}
	// Headings can copy a later omitted cell. Never edit the reader's slices.
	for i := range result.blocks {
		b := &result.blocks[i]
		var kept []string
		for _, h := range b.Headings {
			if !sensitive["csv"] && !hidden[strings.TrimSpace(h)] && !mask.SecretLabel(h) {
				kept = append(kept, r.text(h))
			}
		}
		b.Headings = kept
		var attached []string
		for _, loc := range b.AttachedTo {
			if masked, ok := parents[loc]; ok && !mask.SecretLabel(loc) {
				attached = append(attached, masked)
			}
		}
		b.AttachedTo = attached
	}
	result.omitted = len(skipped) > 0
	return result, skipped
}
