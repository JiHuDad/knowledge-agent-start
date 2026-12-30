package validate

import "fmt"

// ValidateCross checks cross-file invariants across parsed items:
//   - duplicate item IDs
//   - broken links (target ID does not exist)
//   - link kind rules (links.<type>.from / links.<type>.to)
func ValidateCross(items []*Item, cfg *Config) []Issue {
	var issues []Issue

	byID := make(map[string]*Item, len(items))
	for _, it := range items {
		if it == nil || it.ID == "" {
			continue
		}
		if first, dup := byID[it.ID]; dup {
			issues = append(issues, Issue{
				File:    it.File,
				Line:    it.IDLine,
				Code:    "cross.duplicate_id",
				Message: fmt.Sprintf("duplicate item id %q (first defined in %s:%d)", it.ID, first.File, first.IDLine),
			})
			continue
		}
		byID[it.ID] = it
	}

	for _, it := range items {
		if it == nil {
			continue
		}
		for _, lnk := range it.Links {
			if lnk.To == "" {
				continue
			}
			target, ok := byID[lnk.To]
			if !ok {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    lnk.Line,
					Code:    "cross.broken_link",
					Message: fmt.Sprintf("link %q references non-existent target id %q", lnk.Type, lnk.To),
				})
				continue
			}
			if cfg == nil || lnk.Type == "" {
				continue
			}
			rule, hasRule := cfg.Links[lnk.Type]
			if !hasRule {
				continue
			}
			if it.Kind != "" && !containsString(rule.From, it.Kind) {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    lnk.Line,
					Code:    "cross.invalid_link_from",
					Message: fmt.Sprintf("link %q is not allowed from kind %q (allowed: %v)", lnk.Type, it.Kind, rule.From),
				})
			}
			if target.Kind != "" && !containsString(rule.To, target.Kind) {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    lnk.Line,
					Code:    "cross.invalid_link_to",
					Message: fmt.Sprintf("link %q is not allowed to target %q of kind %q (allowed: %v)", lnk.Type, target.ID, target.Kind, rule.To),
				})
			}
		}
	}

	return issues
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
