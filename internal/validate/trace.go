package validate

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

type TraceConfig struct {
	RefPatterns  []string
	LinkMarkers  map[string]string
	CodeFeatures map[string][]string
	TestPaths    []string
	MaxQuestions int
	Require      map[string]RequireRule
}

// TraceMarkers applies overrides per link, including for typed callers and
// configurations with no trace section.
func (cfg *Config) TraceMarkers() map[string]string {
	markers := map[string]string{}
	for name, marker := range map[string]string{"implements": "Implements:", "verifies": "Verifies:", "satisfies": "Satisfies:"} {
		if _, ok := cfg.Links[name]; ok {
			markers[name] = marker
		}
	}
	for name, marker := range cfg.Trace.LinkMarkers {
		markers[name] = marker
	}
	return markers
}

type RequireRule struct {
	Kind, Link string
	Features   []string
}

func (cfg *Config) linkKind(k string) bool {
	_, ok := cfg.Kinds[k]
	return ok || k == CodeFormat || k == "test_code"
}

// Delay reference checks until kinds and links have both been parsed.
func parseTrace(file string, node *yamlNode, cfg *Config) []Issue {
	var issues []Issue
	invalid := func(line int, message string) {
		issues = append(issues, Issue{File: file, Line: line, Code: "config.invalid_trace", Message: "trace: " + message})
	}
	unknown := func(e yamlMapEntry) {
		issues = append(issues, Issue{File: file, Line: e.KeyLine, Code: "config.unknown_key", Message: "unknown trace key " + e.Key})
	}
	list := func(n *yamlNode, field string) []string {
		if n.Kind != yamlSequence {
			invalid(n.Line, field+" must be a sequence")
			return nil
		}
		values := make([]string, 0, len(n.SeqItems))
		for _, v := range n.SeqItems {
			if v.Tag != "!!str" || strings.TrimSpace(v.Value) == "" {
				invalid(v.Line, field+" requires non-empty strings")
				continue
			}
			switch field {
			case "ref_patterns":
				if _, err := regexp.Compile(v.Value); err != nil {
					invalid(v.Line, "invalid regular expression")
				}
			case "test_paths", "code_features":
				if _, err := path.Match(v.Value, ""); err != nil {
					invalid(v.Line, "invalid glob pattern")
				}
			}
			values = append(values, v.Value)
		}
		return values
	}
	if node.Kind != yamlMapping {
		invalid(node.Line, "expected mapping")
		return issues
	}
	t := &cfg.Trace
	for _, e := range node.MapItems {
		v := e.Value
		switch e.Key {
		case "max_questions":
			n, err := strconv.Atoi(v.Value)
			if v.Tag != "!!int" || err != nil || n < 0 {
				invalid(v.Line, "max_questions must be a non-negative integer")
				continue
			}
			t.MaxQuestions = n
		case "ref_patterns":
			t.RefPatterns = list(v, e.Key)
		case "link_markers":
			if v.Kind != yamlMapping {
				invalid(v.Line, "link_markers must be a mapping")
				continue
			}
			t.LinkMarkers = make(map[string]string)
			for _, entry := range v.MapItems {
				if _, ok := cfg.Links[entry.Key]; !ok || entry.KeyTag != "!!str" {
					invalid(entry.KeyLine, "link_markers requires a known link")
					continue
				}
				marker := strings.TrimSpace(entry.Value.Value)
				if entry.Value.Tag != "!!str" || marker == "" || strings.ContainsAny(marker, "\r\n") {
					invalid(entry.ValueLine, "expected a non-empty single-line marker")
					continue
				}
				t.LinkMarkers[entry.Key] = marker
			}
			seen := map[string]bool{}
			for _, marker := range cfg.TraceMarkers() {
				if seen[marker] {
					invalid(v.Line, "duplicate link marker")
				}
				seen[marker] = true
			}
		case "test_paths":
			t.TestPaths = list(v, e.Key)
		case "code_features":
			if v.Kind != yamlMapping {
				invalid(v.Line, "code_features must be a mapping")
				continue
			}
			t.CodeFeatures = make(map[string][]string)
			for _, feature := range v.MapItems {
				if feature.KeyTag != "!!str" || strings.TrimSpace(feature.Key) == "" {
					invalid(feature.KeyLine, "expected feature name")
				}
				t.CodeFeatures[feature.Key] = list(feature.Value, e.Key)
			}
		case "require":
			if v.Kind != yamlMapping {
				invalid(v.Line, "require must be a mapping")
				continue
			}
			t.Require = make(map[string]RequireRule)
			for _, rule := range v.MapItems {
				switch rule.Key {
				case "missing_implementation", "missing_design", "missing_verification", "unsupported_code", "unsupported_design", "unsupported_test":
				default:
					unknown(rule)
					continue
				}
				if rule.Value.Kind != yamlMapping {
					invalid(rule.ValueLine, "expected rule mapping")
					continue
				}
				var r RequireRule
				for _, sub := range rule.Value.MapItems {
					switch sub.Key {
					case "features":
						r.Features = list(sub.Value, sub.Key)
					case "kind", "link":
						if sub.Value.Tag != "!!str" || strings.TrimSpace(sub.Value.Value) == "" {
							invalid(sub.ValueLine, "expected non-empty "+sub.Key)
							continue
						}
						if sub.Key == "kind" {
							r.Kind = sub.Value.Value
						} else {
							r.Link = sub.Value.Value
						}
					default:
						unknown(sub)
					}
				}
				if !cfg.linkKind(r.Kind) || r.Kind == "" {
					invalid(rule.KeyLine, rule.Key+" requires a known kind")
				}
				if _, ok := cfg.Links[r.Link]; !ok || r.Link == "" {
					invalid(rule.KeyLine, rule.Key+" requires a known link")
				}
				t.Require[rule.Key] = r
			}
		default:
			unknown(e)
		}
	}
	return issues
}
