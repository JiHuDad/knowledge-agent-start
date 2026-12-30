package task

import (
	"path"
	"strings"

	"kl/internal/model"
)

// ReadStats counts documents, never split orders.
type ReadStats struct {
	Documents  map[string]map[string]int `json:"documents"`
	Gaps       map[string]int            `json:"gaps"`
	DurationMS int64                     `json:"duration_ms"`
}

// Statistics is the only shareable output. Even map keys loaded from a
// previous report must pass through a closed vocabulary before publication.
type Statistics struct {
	Documents    map[string]map[string]int `json:"documents"`
	Gaps         map[string]int            `json:"gaps"`
	Saved        int                       `json:"saved"`
	Unclassified int                       `json:"unclassified"`
	FailedItems  int                       `json:"failed_items"`
	Withdrawn    int                       `json:"withdrawn"`
	States       map[string]int            `json:"states"`
	Failures     map[string]int            `json:"failures"`
	ReadMS       int64                     `json:"read_ms"`
	TaskMS       int64                     `json:"task_ms"`
	CLIMS        int64                     `json:"cli_ms"`
}

func documentKind(kind string) string {
	switch kind {
	case "docx", "xlsx", "pptx", "md", "confluence", "csv":
		return kind
	case "xhtml":
		return "confluence"
	case "markdown":
		return "md"
	}
	return "unknown"
}

func gapCode(reason string) string {
	switch reason {
	case "image", "chart", "diagram", "equation", "embedded_object", "deleted_text", "macro", "ambiguous_macro", "external_ref",
		"attachment_missing", "metadata_missing", "unknown_element", "empty", "encrypted", "corrupt", "limit",
		"timeout", "crash", "unsupported", "verification_failed", "invalid_utf8", "secret_omitted":
		return reason
	}
	return "unknown"
}

func (s *ReadStats) add(kind, status string, n int) {
	kind = documentKind(kind)
	if s.Documents[kind] == nil {
		s.Documents[kind] = map[string]int{"ok": 0, "partial": 0, "failed": 0, "rejected": 0, "unsupported": 0}
	}
	if _, ok := s.Documents[kind][status]; !ok {
		status = "unknown"
	}
	s.Documents[kind][status] += n
}

func CountRead(r model.Report) ReadStats {
	s := ReadStats{Documents: map[string]map[string]int{}, Gaps: map[string]int{}, DurationMS: r.DurationMS}
	for _, doc := range r.Documents {
		ext := strings.ToLower(path.Ext(baseName(doc.Ref)))
		s.add(strings.TrimPrefix(ext, "."), doc.Status, 1)
		for _, g := range doc.Gaps {
			s.Gaps[gapCode(g.Reason)]++
		}
	}
	for _, g := range r.SourceErrors {
		s.Gaps[gapCode(g.Reason)]++
	}
	return s
}

func itemFailure(reason string) string {
	switch {
	case strings.Contains(reason, "expected verbatim unmasked quote"), reason == "quote_mismatch":
		return "quote_mismatch"
	case strings.Contains(reason, "partial quote needs"):
		return "quote_too_short"
	case strings.Contains(reason, "missing or ambiguous loc"):
		return "invalid_loc"
	case reason == "unknown kind":
		return "unknown_kind"
	case reason == "unknown feature":
		return "unknown_feature"
	case reason == "missing evidence":
		return "missing_evidence"
	}
	return "invalid_item"
}

func (s Summary) Statistics() Statistics {
	read := CountRead(model.Report{})
	for kind, counts := range s.Read.Documents {
		for status, n := range counts {
			read.add(kind, status, n)
		}
	}
	stats := Statistics{Documents: read.Documents, Gaps: read.Gaps, States: map[string]int{}, Failures: map[string]int{},
		ReadMS: s.Read.DurationMS, TaskMS: s.DurationMS}
	fail := stats.Failures
	for reason, n := range s.Read.Gaps {
		code := gapCode(reason)
		stats.Gaps[code] += n
		switch code {
		case "corrupt", "encrypted", "limit", "timeout", "crash", "verification_failed", "invalid_utf8":
			fail[code] += n
		}
	}
	for _, skip := range s.Skipped {
		if skip.Loc == "document" && skip.Reason != "secret" {
			stats.States["skipped"]++
		}
		switch skip.Reason {
		case "secret":
			fail["secret_omitted"]++
		case "limit", "empty", "unsupported", "missing_status":
			fail[skip.Reason]++
		}
	}
	for _, st := range s.States {
		switch st.Phase {
		case "ready", "running", "saving", "done", "partial", "rejected", "failed", "changed", "skipped":
			stats.States[st.Phase]++
		default:
			stats.States["unknown"]++
		}
		stats.Saved += len(st.ItemIDs)
		stats.Unclassified += len(st.Unclassified)
		stats.FailedItems += len(st.Rejected)
		stats.Withdrawn += len(st.Withdrawn)
		stats.CLIMS += st.DurationMS
		if st.Failure != "" || st.Phase == "failed" {
			// Details after the reason are private, never use them as map keys.
			reason, _, _ := strings.Cut(st.Failure, ":")
			switch reason {
			case "CLI timeout", "cli_timeout", "context deadline exceeded":
				fail["cli_timeout"]++
			case "CLI limit", "cli_limit", "limit":
				fail["cli_limit"]++
			default:
				fail["cli_crash"]++
			}
		}
		for _, r := range st.Rejected {
			fail[itemFailure(r.Reason)]++
		}
		for _, v := range st.Issues {
			switch v.Code {
			case "task.item": // already counted by rejected item
			case "task.answer":
				fail["invalid_json"]++
			case "task.limit":
				fail["limit"]++
			case "task.order":
				fail["invalid_order"]++
			case "task.save":
				fail["save_failed"]++
			case "task.resolution":
				fail["invalid_resolution"]++
			default:
				fail["unknown"]++
			}
		}
	}
	return stats
}
