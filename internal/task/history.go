package task

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

// Replay and live processing share this transition. Only newly accepted drafts
// go to the writer. An open number permanently selects the resolution protocol.
func (s *State) checkAnswer(o Order, doc model.Document, cfg *validate.Config, data []byte) []Draft {
	s.Attempts++
	s.ResultSHA256 = digest(data)
	s.ResultHashes = append(s.ResultHashes, s.ResultSHA256)
	if len(s.Rejected) == 0 {
		var drafts []Draft
		drafts, s.Unclassified, s.Rejected, s.Issues = Check(o, doc, cfg, data)
		return drafts
	}

	s.Issues = nil
	m, err := documentMask(cfg, o.Ref)
	if err != nil {
		s.Issues = []validate.Issue{issue(o, "order", err.Error())}
		return nil
	}
	raw, err := answerJSON(data)
	if err != nil {
		s.Issues = []validate.Issue{issue(o, "answer", err.Error())}
		return nil
	}
	var entries []json.RawMessage
	if err := object(raw, map[string]any{"resolutions": &entries}); err != nil {
		s.Issues = []validate.Issue{issue(o, "answer", err.Error())}
		s.reportExtras(raw, m)
		return nil
	}
	blocks, err := indexBlocks(o, doc, cfg)
	if err != nil {
		s.Issues = []validate.Issue{issue(o, "order", err.Error())}
		return nil
	}

	// Group before validating actions. Even a malformed second response for
	// the same number invalidates the first one, regardless of their order.
	grouped := make(map[int][]json.RawMessage, len(s.Rejected))
	for _, r := range s.Rejected {
		grouped[r.Number] = nil
	}
	for i, entry := range entries {
		number := resolutionNumber(entry)
		if _, ok := grouped[number]; !ok {
			s.unrequested(entry, number, i+1, m)
			continue
		}
		grouped[number] = append(grouped[number], entry)
	}

	var drafts []Draft
	var pending []RejectedItem
	for _, r := range s.Rejected {
		group := grouped[r.Number]
		var problem string
		switch len(group) {
		case 0:
			problem = "번호 누락"
		case 1:
			action, item, reason, err := resolution(group[0])
			if err != nil {
				problem = err.Error()
				break
			}
			if action == "withdraw" {
				title, _ := m.Text(r.Title)
				reason, _ = m.Text(reason)
				s.Withdrawn = append(s.Withdrawn, WithdrawnItem{r.Number, title, reason})
				continue
			}
			d, err := checkItem(item, doc, cfg, blocks)
			if err != nil {
				r.Reason = err.Error()
				problem = r.Reason
				break
			}
			if d.Feature == unclassifiedFeature {
				s.Unclassified = append(s.Unclassified, d.unclassified())
			} else {
				d.index, d.number = r.Index, r.Number
				drafts = append(drafts, d)
			}
			continue
		default:
			problem = "번호 중복"
		}
		pending = append(pending, r)
		s.Issues = append(s.Issues, issue(o, "resolution", fmt.Sprintf("number %d: %s", r.Number, problem)))
	}
	s.Rejected = pending
	return drafts
}

// Select only the exact lowercase key. Decoding into a struct would also
// accept "Number" and allow it to obscure a duplicate response.
func resolutionNumber(raw json.RawMessage) int {
	var fields map[string]json.RawMessage
	var n int
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["number"], &n) != nil {
		return 0
	}
	return n
}

func resolution(raw json.RawMessage) (action string, item json.RawMessage, reason string, err error) {
	var header struct{ Action string }
	if err = json.Unmarshal(raw, &header); err != nil {
		return "", nil, "", fmt.Errorf("invalid resolution")
	}
	var number int
	fields := map[string]any{"number": &number, "action": &action}
	switch header.Action {
	case "withdraw":
		fields["reason"] = &reason
	case "fix":
		fields["item"] = &item
	default:
		return "", nil, "", fmt.Errorf("invalid action")
	}
	err = object(raw, fields)
	if err == nil && action == "withdraw" && strings.TrimSpace(reason) == "" {
		err = fmt.Errorf("withdraw requires a nonempty reason")
	}
	return
}

func (s *State) unrequested(raw json.RawMessage, number, index int, m *mask.Masker) {
	var meta struct {
		Title string
		Item  *struct{ Title string }
	}
	// Best-effort diagnostics only. Never treat an unsolicited item as a fix.
	_ = json.Unmarshal(raw, &meta)
	if meta.Item != nil {
		meta.Title = meta.Item.Title
	}
	title, _ := m.Text(meta.Title)
	s.Unrequested = append(s.Unrequested, UnrequestedItem{
		Attempt: s.Attempts, Index: index, Number: number, Title: title, Reason: "요청한 실패 번호에 없는 항목",
	})
}

// A mixed envelope is invalid as a whole. Account for unsolicited items
// (including a repeated full answer) without resolving any open number.
func (s *State) reportExtras(raw json.RawMessage, m *mask.Masker) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		s.unrequested(raw, 0, 1, m)
		return
	}
	if fields["title"] != nil || fields["item"] != nil {
		s.unrequested(raw, resolutionNumber(raw), 1, m)
		return
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if key == "none_reason" {
			continue
		}
		var values []json.RawMessage
		if json.Unmarshal(fields[key], &values) != nil {
			values = []json.RawMessage{fields[key]}
		}
		for i, value := range values {
			n := resolutionNumber(value)
			if key == "resolutions" && slices.ContainsFunc(s.Rejected, func(r RejectedItem) bool { return r.Number == n }) {
				continue
			}
			s.unrequested(value, n, i+1, m)
		}
	}
}
