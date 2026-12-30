package task

import (
	"encoding/json"
	"slices"
	"strings"

	"kl/internal/model"
)

type part struct {
	blocks []model.Block
	input  string
}

// Split only after exclusion. Each retained block contributes one JSON line,
// regardless of the reader's table format.
func split(ref model.SourceRef, prepared []preparedBlock, p prompt, limit int) ([]part, []Skipped, error) {
	lines := make([]string, len(prepared))
	boundary := make([]bool, len(prepared))
	for i, b := range prepared {
		raw, err := json.Marshal(b.Block)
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
	capacity := p.capacity(limit)
	for start := 0; start < len(lines); {
		if len(lines[start]) > capacity {
			skipped = append(skipped, Skipped{ref, prepared[start].loc, "limit"})
			start++
			continue
		}
		end, last, room := start, start, capacity
		for end < len(lines) && len(lines[end]) <= room {
			if boundary[end] {
				last = end
			}
			room -= len(lines[end])
			end++
		}
		if end < len(lines) && !boundary[end] && last > start {
			end = last
		}
		blocks := make([]model.Block, 0, end-start)
		for _, b := range prepared[start:end] {
			blocks = append(blocks, b.Block)
		}
		parts = append(parts, part{blocks, p.render(strings.Join(lines[start:end], ""))})
		start = end
	}
	return parts, skipped, nil
}
