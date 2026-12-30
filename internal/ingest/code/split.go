package code

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

var (
	comma    = regexp.MustCompile(`,[ \t]*`)
	constant = regexp.MustCompile(`\b(const|constexpr)\b`)
)

const maxDepth = 128

func stableName(name string) string {
	if strings.HasPrefix(name, "__anon") {
		return "(anonymous)"
	}
	return name
}

// Match before normalizing scopes. Two anonymous types in the same
// namespace have distinct path-dependent IDs in the same ctags run.
func anonymousAliases(tags []tag) map[string]tag {
	aliases := make(map[string]tag)
	for _, t := range tags {
		if t.Kind != "typedef" || !strings.Contains(t.TypeRef, "__anon") {
			continue
		}
		if old, ok := aliases[t.TypeRef]; !ok || t.Line < old.Line {
			aliases[t.TypeRef] = t
		}
	}
	return aliases
}

func splitTags(lines []string, tags []tag) []Span {
	aliases := anonymousAliases(tags)
	var candidates []Span
	for _, t := range tags {
		// Ctags omits end for typedefs. An unterminated body, on the
		// other hand, has no trustworthy extent and must stay uncovered.
		if t.End == 0 {
			if t.Kind != "typedef" {
				continue
			}
			t.End = t.Line
		}
		s := Span{Start: t.Line, End: t.End}
		depth := 0
		if t.Scope != "" {
			depth = 1 + strings.Count(t.Scope, "::")
		}
		if depth > maxDepth || depth == maxDepth && t.Kind == "namespace" {
			// Reserve the whole region against nested tags, then leave
			// it to the same gap accounting as other unclassified lines.
			candidates = append(candidates, s)
			continue
		}
		if strings.HasPrefix(t.Name, "__anon") {
			qualified := t.Name
			if t.Scope != "" {
				qualified = t.Scope + "::" + t.Name
			}
			if alias, ok := aliases[t.Kind+":"+qualified]; ok {
				t.Name = alias.Name
				// The closing brace and typedef name may be on separate lines.
				s.End = max(s.End, alias.Line, alias.End)
				if s.End < len(lines) && strings.TrimSpace(lines[s.End]) == ";" && !strings.HasSuffix(strings.TrimSpace(lines[s.End-1]), ";") {
					s.End++
				}
			}
		}
		t.Name = stableName(t.Name)
		switch t.Kind {
		case "namespace":
			// On separate lines ctags points at the name for a named
			// namespace, but at the opening brace for an anonymous one.
			s.Kind = "code_other"
			s.End = t.Line
			if strings.TrimSpace(lines[t.Line-1]) == "{" && t.Line > 1 && strings.TrimSpace(lines[t.Line-2]) == "namespace" {
				s.Start--
			} else if t.Line < t.End && !strings.Contains(lines[t.Line-1], "{") && strings.TrimSpace(lines[t.Line]) == "{" {
				s.End++
			}
			candidates = append(candidates, s)
			if t.End > s.End && strings.TrimSpace(lines[t.End-1]) != "" {
				candidates = append(candidates, Span{Start: t.End, End: t.End, Kind: "code_other"})
			}
			continue
		case "function":
			s.Kind = "code_function"
			t.Name += comma.ReplaceAllString(t.Signature, ", ")
		case "class", "struct", "enum", "union", "typedef":
			s.Kind = "code_type"
		case "macro":
			s.Kind = "code_macro"
		case "variable":
			s.Kind = "code_other"
			decl, _, _ := strings.Cut(lines[t.Line-1], "=")
			decl, _, _ = strings.Cut(decl, ";")
			if constant.MatchString(decl) {
				s.Kind = "code_const"
			}
		default:
			continue
		}
		if t.Scope != "" && s.Kind != "code_macro" {
			s.Headings = strings.Split(t.Scope, "::")
			for i, name := range s.Headings {
				s.Headings[i] = stableName(name)
			}
		}
		s.Headings = append(s.Headings, t.Name)
		candidates = append(candidates, s)
	}
	spans := disjoint(candidates)
	prev := 0
	for i, s := range spans {
		if s.Kind == "code_function" && ambiguousHeader(lines[s.Start-1:s.End]) {
			spans[i] = Span{Start: s.Start, End: s.End, Reason: "ambiguous_macro",
				Detail: "함수 헤더의 여러 줄에 호출이 있어 매크로와 함수 이름을 구분할 수 없음"}
		} else if s.Start > prev+1 {
			extendDeclaration(lines[prev:s.Start-1], &spans[i])
		}
		prev = s.End
	}
	return spans
}

func boundary(s Span) bool { return s.Kind == "code_other" && len(s.Headings) == 0 }

// Ctags sorts by name. Restore source order, outermost first. For identical
// ranges prefer a type over its inline method and any symbol over a boundary.
func disjoint(spans []Span) []Span {
	const (
		unclassified = iota
		wholeType
		symbol
		namespaceEdge
	)
	priority := func(s Span) int {
		switch {
		case s.Kind == "":
			return unclassified
		case s.Kind == "code_type":
			return wholeType
		case boundary(s):
			return namespaceEdge
		default:
			return symbol
		}
	}
	slices.SortStableFunc(spans, func(a, b Span) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(b.End, a.End), cmp.Compare(priority(a), priority(b)))
	})
	out := spans[:0]
	for _, s := range spans {
		if len(out) > 0 {
			last := &out[len(out)-1]
			if s.Start <= last.End {
				// Crossing ranges or two distinct peer declarations on
				// the same line cannot be assigned to just one symbol.
				peers := s.Start == last.Start && s.End == last.End && priority(s) == symbol && priority(*last) == symbol
				if s.End > last.End || peers && !slices.Equal(s.Headings, last.Headings) {
					*last = Span{Start: last.Start, End: s.End}
				}
				continue
			}
			if boundary(*last) && boundary(s) && last.End+1 == s.Start {
				last.End = s.End
				continue
			}
		}
		out = append(out, s)
	}
	return slices.DeleteFunc(out, func(s Span) bool { return s.Kind == "" })
}
