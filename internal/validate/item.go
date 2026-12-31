package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ValidateItemFile reads and validates a single <ID>.md item file from disk (read-only).
func ValidateItemFile(path string, cfg *Config) (*Item, []Issue) {
	normFile := filepath.ToSlash(path)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "item.read_error",
			Message: fmt.Sprintf("cannot stat item file: %v", err),
		}}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "item.symlink_rejected",
			Message: "symlink item file is not allowed",
		}}
	}
	if fi.IsDir() {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "item.is_dir",
			Message: "item path is a directory, expected .md file",
		}}
	}
	if fi.Size() > maxYAMLBytes {
		return nil, []Issue{{
			File:    normFile,
			Line:    1,
			Code:    "yaml.size_limit",
			Message: fmt.Sprintf("item file exceeds maximum allowed size (%d bytes)", maxYAMLBytes),
		}}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "item.read_error",
			Message: fmt.Sprintf("cannot read item file: %v", err),
		}}
	}
	return ParseItem(normFile, data, cfg)
}

// ParseItem parses and validates a single <ID>.md item from raw bytes.
func ParseItem(file string, data []byte, cfg *Config) (*Item, []Issue) {
	if !utf8.Valid(data) {
		return nil, []Issue{{
			File:    file,
			Line:    1,
			Code:    "item.invalid_utf8",
			Message: "invalid UTF-8 encoding",
		}}
	}
	if len(data) == 0 {
		return nil, []Issue{{
			File:    file,
			Line:    1,
			Code:    "item.empty",
			Message: "item file is empty",
		}}
	}

	fmData, body, bodyLine, fmIssues := splitFrontmatter(file, string(data))
	if len(fmIssues) > 0 {
		return nil, fmIssues
	}

	root, issues := parseYAML(file, []byte(fmData), 1)
	if root == nil {
		if len(issues) == 0 {
			issues = append(issues, Issue{
				File:    file,
				Line:    2,
				Code:    "item.empty_frontmatter",
				Message: "YAML frontmatter is empty",
			})
		}
		return nil, issues
	}
	if root.Kind != yamlMapping {
		issues = append(issues, Issue{
			File:    file,
			Line:    root.Line,
			Code:    "item.invalid_frontmatter",
			Message: "YAML frontmatter root must be a mapping",
		})
		return nil, issues
	}

	item := &Item{
		File:     file,
		Body:     body,
		BodyLine: bodyLine,
	}

	allowedKeys := map[string]bool{
		"id":                  true,
		"kind":                true,
		"title":               true,
		"verification_status": true,
		"basis":               true,
		"evidence":            true,
		"links":               true,
	}
	requiredKeys := []string{
		"id", "kind", "title", "verification_status", "basis", "evidence", "links",
	}
	present := map[string]bool{}

	sourceNames := map[string]bool{}
	if cfg != nil {
		for _, s := range cfg.Sources {
			if s.Name != "" {
				sourceNames[s.Name] = true
			}
		}
	}

	for _, entry := range root.MapItems {
		if !allowedKeys[entry.Key] {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.KeyLine,
				Code:    "item.unknown_key",
				Message: fmt.Sprintf("unknown frontmatter key %q", entry.Key),
			})
			continue
		}
		present[entry.Key] = true

		switch entry.Key {
		case "id":
			item.IDLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_id",
					Message: "id must be a non-empty string",
				})
				continue
			}
			item.ID = entry.Value.Value

		case "kind":
			item.KindLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_kind",
					Message: "kind must be a non-empty string",
				})
				continue
			}
			item.Kind = entry.Value.Value

		case "title":
			item.TitleLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_title",
					Message: "title must be a non-empty string",
				})
				continue
			}
			item.Title = entry.Value.Value

		case "verification_status":
			item.VerificationStatusLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_verification_status",
					Message: "verification_status must be 'unverified_candidate' or 'verified'",
				})
				continue
			}
			item.VerificationStatus = entry.Value.Value
			if item.VerificationStatus != "unverified_candidate" && item.VerificationStatus != "verified" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_verification_status",
					Message: fmt.Sprintf("verification_status must be 'unverified_candidate' or 'verified', got %q", item.VerificationStatus),
				})
			}

		case "basis":
			item.BasisLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_basis",
					Message: "basis must be 'fact', 'hypothesis', or 'unknown'",
				})
				continue
			}
			item.Basis = entry.Value.Value
			if item.Basis != "fact" && item.Basis != "hypothesis" && item.Basis != "unknown" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "item.invalid_basis",
					Message: fmt.Sprintf("basis must be 'fact', 'hypothesis', or 'unknown', got %q", item.Basis),
				})
			}

		case "evidence":
			evs, evIssues := parseEvidence(file, entry.Value, sourceNames, cfg != nil)
			issues = append(issues, evIssues...)
			item.Evidence = evs

		case "links":
			lnks, lnkIssues := parseItemLinks(file, entry.Value, cfg)
			issues = append(issues, lnkIssues...)
			item.Links = lnks
		}
	}

	for _, req := range requiredKeys {
		if !present[req] {
			issues = append(issues, Issue{
				File:    file,
				Line:    root.Line,
				Code:    "item.missing_key",
				Message: fmt.Sprintf("missing required frontmatter key %q", req),
			})
		}
	}

	// Filename must match <ID>.md.
	base := filepath.Base(filepath.FromSlash(file))
	if !strings.HasSuffix(base, ".md") {
		issues = append(issues, Issue{
			File:    file,
			Line:    1,
			Code:    "item.filename_extension",
			Message: fmt.Sprintf("item filename %q must end with .md", base),
		})
	} else if item.ID != "" {
		stem := strings.TrimSuffix(base, ".md")
		if stem != item.ID {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.IDLine,
				Code:    "item.filename_id_mismatch",
				Message: fmt.Sprintf("filename %q does not match id %q", base, item.ID),
			})
		}
	}

	// Validate kind & id against config rules.
	if item.Kind == CodeFormat || item.Kind == "test_code" {
		issues = append(issues, Issue{File: file, Line: item.KindLine, Code: "item.unknown_kind", Message: "code and test_code are reserved link roles"})
	} else if cfg != nil {
		if item.Kind != "" {
			if _, ok := cfg.Kinds[item.Kind]; !ok {
				issues = append(issues, Issue{
					File:    file,
					Line:    item.KindLine,
					Code:    "item.unknown_kind",
					Message: fmt.Sprintf("kind %q is not defined in config kinds", item.Kind),
				})
			} else if item.ID != "" && !MatchID(cfg, item.Kind, item.ID) {
				issues = append(issues, Issue{
					File:    file,
					Line:    item.IDLine,
					Code:    "item.id_format_mismatch",
					Message: fmt.Sprintf("id %q does not match ids template %q for kind %q (code %q)", item.ID, cfg.IDs, item.Kind, cfg.Kinds[item.Kind]),
				})
			}
		}
	}

	// Basis rules: fact/hypothesis require >= 1 evidence; unknown requires non-empty body reason.
	switch item.Basis {
	case "fact", "hypothesis":
		if len(item.Evidence) == 0 {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.BasisLine,
				Code:    "item.missing_evidence",
				Message: fmt.Sprintf("basis %q requires at least one evidence entry", item.Basis),
			})
		}
	case "unknown":
		if strings.TrimSpace(item.Body) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.BodyLine,
				Code:    "item.missing_unknown_reason",
				Message: "basis 'unknown' requires a non-empty reason in the markdown body",
			})
		}
	}

	return item, issues
}

func splitFrontmatter(file, content string) (string, string, int, []Issue) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) == 0 || lines[0] != "---" {
		return "", "", 0, []Issue{{
			File:    file,
			Line:    1,
			Code:    "item.missing_frontmatter",
			Message: "item file must start with '---' YAML frontmatter delimiter",
		}}
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return "", "", 0, []Issue{{
			File:    file,
			Line:    1,
			Code:    "item.unclosed_frontmatter",
			Message: "YAML frontmatter is missing closing '---' delimiter",
		}}
	}
	fm := strings.Join(lines[1:closeIdx], "\n")
	body := ""
	bodyLine := closeIdx + 2
	if closeIdx+1 < len(lines) {
		body = strings.Join(lines[closeIdx+1:], "\n")
	}
	return fm, body, bodyLine, nil
}

func parseEvidence(file string, node *yamlNode, sourceNames map[string]bool, checkSourceName bool) ([]Evidence, []Issue) {
	var issues []Issue
	if node.Kind != yamlSequence {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "item.invalid_evidence",
			Message: "evidence must be a sequence",
		})
		return nil, issues
	}

	allowed := map[string]bool{
		"source": true,
		"path":   true,
		"sha256": true,
		"loc":    true,
		"quote":  true,
	}
	required := []string{"source", "path", "sha256", "loc", "quote"}
	var out []Evidence

	for _, entry := range node.SeqItems {
		if entry.Kind != yamlMapping {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_evidence_entry",
				Message: "each evidence entry must be a mapping",
			})
			continue
		}
		ev := Evidence{Line: entry.Line}
		present := map[string]bool{}
		for _, e := range entry.MapItems {
			if !allowed[e.Key] {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.KeyLine,
					Code:    "item.unknown_key",
					Message: fmt.Sprintf("unknown key %q in evidence entry", e.Key),
				})
				continue
			}
			present[e.Key] = true
			if e.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.ValueLine,
					Code:    "item.invalid_evidence_field",
					Message: fmt.Sprintf("evidence.%s must be a string", e.Key),
				})
				continue
			}
			switch e.Key {
			case "source":
				ev.Source = e.Value.Value
			case "path":
				ev.Path = e.Value.Value
			case "sha256":
				ev.SHA256 = e.Value.Value
			case "loc":
				ev.Loc = e.Value.Value
			case "quote":
				ev.Quote = e.Value.Value
			}
		}

		for _, req := range required {
			if !present[req] {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.missing_evidence_key",
					Message: fmt.Sprintf("missing required key %q in evidence entry", req),
				})
			}
		}

		if present["source"] {
			if strings.TrimSpace(ev.Source) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.invalid_evidence_field",
					Message: "evidence.source must not be empty",
				})
			} else if checkSourceName && len(sourceNames) > 0 && !sourceNames[ev.Source] {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.unknown_evidence_source",
					Message: fmt.Sprintf("evidence.source %q is not declared in config sources", ev.Source),
				})
			}
		}
		if present["path"] {
			if ev.Path == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.invalid_evidence_field",
					Message: "evidence.path must not be empty",
				})
			} else if msg := validateRelativeSourcePath(ev.Path); msg != "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.invalid_evidence_path",
					Message: msg,
				})
			}
		}
		if present["sha256"] && !isValidSHA256(ev.SHA256) {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_sha256",
				Message: fmt.Sprintf("evidence.sha256 must be 64 hex characters, got %q", ev.SHA256),
			})
		}
		if present["loc"] && strings.TrimSpace(ev.Loc) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_evidence_field",
				Message: "evidence.loc must not be empty",
			})
		}
		if present["quote"] && strings.TrimSpace(ev.Quote) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_evidence_field",
				Message: "evidence.quote must not be empty",
			})
		}

		out = append(out, ev)
	}
	return out, issues
}

func parseItemLinks(file string, node *yamlNode, cfg *Config) ([]Link, []Issue) {
	var issues []Issue
	if node.Kind != yamlSequence {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "item.invalid_links",
			Message: "links must be a sequence",
		})
		return nil, issues
	}

	allowed := map[string]bool{
		"type": true,
		"to":   true,
	}
	var out []Link
	for _, entry := range node.SeqItems {
		if entry.Kind != yamlMapping {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_link_entry",
				Message: "each links entry must be a mapping",
			})
			continue
		}
		lnk := Link{Line: entry.Line}
		present := map[string]bool{}
		for _, e := range entry.MapItems {
			if !allowed[e.Key] {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.KeyLine,
					Code:    "item.unknown_key",
					Message: fmt.Sprintf("unknown key %q in links entry", e.Key),
				})
				continue
			}
			present[e.Key] = true
			if e.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.ValueLine,
					Code:    "item.invalid_link_field",
					Message: fmt.Sprintf("links.%s must be a string", e.Key),
				})
				continue
			}
			switch e.Key {
			case "type":
				lnk.Type = e.Value.Value
			case "to":
				lnk.To = e.Value.Value
			}
		}
		if !present["type"] {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.missing_link_key",
				Message: "missing required key \"type\" in links entry",
			})
		} else if strings.TrimSpace(lnk.Type) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_link_field",
				Message: "links.type must not be empty",
			})
		} else if cfg != nil {
			if _, ok := cfg.Links[lnk.Type]; !ok {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.Line,
					Code:    "item.unknown_link_type",
					Message: fmt.Sprintf("link type %q is not defined in config links", lnk.Type),
				})
			}
		}
		if !present["to"] {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.missing_link_key",
				Message: "missing required key \"to\" in links entry",
			})
		} else if strings.TrimSpace(lnk.To) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.Line,
				Code:    "item.invalid_link_field",
				Message: "links.to must not be empty",
			})
		}
		out = append(out, lnk)
	}
	return out, issues
}

func isValidSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func validateRelativeSourcePath(p string) string {
	if strings.Contains(p, `\`) {
		return fmt.Sprintf("evidence.path %q must use '/' path separators", p)
	}
	if strings.HasPrefix(p, "/") {
		return fmt.Sprintf("evidence.path %q must be a relative path", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Sprintf("evidence.path %q must not contain path traversal '..'", p)
		}
	}
	return ""
}
