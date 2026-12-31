package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// LoadConfig reads and validates a kl.yaml file from disk (read-only).
// Symlinks are rejected to prevent path escape.
func LoadConfig(path string) (*Config, []Issue) {
	normFile := filepath.ToSlash(path)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "config.read_error",
			Message: fmt.Sprintf("cannot stat config file: %v", err),
		}}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "config.symlink_rejected",
			Message: "symlink config file is not allowed",
		}}
	}
	if fi.IsDir() {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "config.is_dir",
			Message: "config path is a directory, expected file",
		}}
	}
	if fi.Size() > maxYAMLBytes {
		return nil, []Issue{{
			File:    normFile,
			Line:    1,
			Code:    "yaml.size_limit",
			Message: fmt.Sprintf("config file exceeds maximum allowed size (%d bytes)", maxYAMLBytes),
		}}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, []Issue{{
			File:    normFile,
			Line:    0,
			Code:    "config.read_error",
			Message: fmt.Sprintf("cannot read config file: %v", err),
		}}
	}
	return ParseConfig(normFile, data, filepath.Dir(path))
}

// ParseConfig parses and validates kl.yaml bytes. baseDir is used to resolve
// relative paths for checking whether output lies inside any source directory.
func ParseConfig(file string, data []byte, baseDir string) (*Config, []Issue) {
	if len(data) == 0 {
		return nil, []Issue{{
			File:    file,
			Line:    1,
			Code:    "config.empty",
			Message: "config file is empty",
		}}
	}

	root, issues := parseYAML(file, data, 0)
	if root == nil {
		if len(issues) == 0 {
			issues = append(issues, Issue{
				File:    file,
				Line:    1,
				Code:    "config.empty",
				Message: "config file contains no YAML content",
			})
		}
		return nil, issues
	}
	if root.Kind != yamlMapping {
		issues = append(issues, Issue{
			File:    file,
			Line:    root.Line,
			Code:    "config.invalid_root",
			Message: "config root must be a YAML mapping",
		})
		return nil, issues
	}

	cfg := &Config{
		Kinds:   map[string]string{},
		Links:   map[string]LinkRule{},
		Task:    TaskConfig{Retries: maxTaskRetries},
		BaseDir: baseDir,
	}

	allowedTop := map[string]bool{
		"version":   true,
		"project":   true,
		"sources":   true,
		"kinds":     true,
		"ids":       true,
		"links":     true,
		"templates": true,
		"output":    true,
		"limits":    true,
		"task":      true,
		"trace":     true,
	}
	requiredTop := []string{
		"version", "project", "sources", "kinds", "ids", "links", "templates", "output",
	}
	present := map[string]bool{}
	var outputLine int
	var trace *yamlNode

	for _, entry := range root.MapItems {
		if !allowedTop[entry.Key] {
			issues = append(issues, Issue{
				File:    file,
				Line:    entry.KeyLine,
				Code:    "config.unknown_key",
				Message: fmt.Sprintf("unknown config key %q", entry.Key),
			})
			continue
		}
		present[entry.Key] = true

		switch entry.Key {
		case "version":
			if entry.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_version",
					Message: "version must be integer 1",
				})
				continue
			}
			v, err := strconv.Atoi(entry.Value.Value)
			if err != nil || v != 1 {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_version",
					Message: fmt.Sprintf("version must be 1, got %q", entry.Value.Value),
				})
				continue
			}
			cfg.Version = v

		case "project":
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_project",
					Message: "project must be a non-empty string",
				})
				continue
			}
			cfg.Project = entry.Value.Value

		case "sources":
			srcs, srcIssues := parseSources(file, entry.Value)
			issues = append(issues, srcIssues...)
			cfg.Sources = srcs

		case "kinds":
			kinds, kindIssues := parseKinds(file, entry.Value)
			issues = append(issues, kindIssues...)
			cfg.Kinds = kinds

		case "ids":
			if entry.Value.Kind != yamlScalar || entry.Value.Value == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_ids",
					Message: "ids must be a non-empty template string",
				})
				continue
			}
			cfg.IDs = entry.Value.Value
			issues = append(issues, validateIDsTemplate(file, entry.ValueLine, cfg.IDs)...)

		case "links":
			links, linkIssues := parseLinksConfig(file, entry.Value)
			issues = append(issues, linkIssues...)
			cfg.Links = links

		case "templates":
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_templates",
					Message: "templates must be a non-empty path",
				})
				continue
			}
			cfg.Templates = entry.Value.Value

		case "output":
			outputLine = entry.ValueLine
			if entry.Value.Kind != yamlScalar || strings.TrimSpace(entry.Value.Value) == "" {
				issues = append(issues, Issue{
					File:    file,
					Line:    entry.ValueLine,
					Code:    "config.invalid_output",
					Message: "output must be a non-empty path",
				})
				continue
			}
			cfg.Output = entry.Value.Value

		case "limits":
			lim, limIssues := parseLimits(file, entry.Value)
			issues = append(issues, limIssues...)
			cfg.Limits = lim

		case "trace":
			trace = entry.Value
		case "task":
			issues = append(issues, parseTask(file, entry.Value, &cfg.Task)...)
		}
	}

	for _, req := range requiredTop {
		if !present[req] {
			issues = append(issues, Issue{
				File:    file,
				Line:    root.Line,
				Code:    "config.missing_key",
				Message: fmt.Sprintf("missing required config key %q", req),
			})
		}
	}

	if trace != nil {
		issues = append(issues, parseTrace(file, trace, cfg)...)
	}

	// Validate links reference known kinds (when kinds are defined).
	if len(cfg.Kinds) > 0 {
		for linkName, rule := range cfg.Links {
			for _, k := range rule.From {
				if !cfg.linkKind(k) {
					issues = append(issues, Issue{
						File:    file,
						Line:    rule.Line,
						Code:    "config.unknown_link_kind",
						Message: fmt.Sprintf("links.%s.from references unknown kind %q", linkName, k),
					})
				}
			}
			for _, k := range rule.To {
				if !cfg.linkKind(k) {
					issues = append(issues, Issue{
						File:    file,
						Line:    rule.Line,
						Code:    "config.unknown_link_kind",
						Message: fmt.Sprintf("links.%s.to references unknown kind %q", linkName, k),
					})
				}
			}
		}
	}

	// Reject output inside any source folder.
	if cfg.Output != "" {
		outAbs := resolveConfigPath(baseDir, cfg.Output)
		for _, src := range cfg.Sources {
			if src.Path == "" {
				continue
			}
			srcAbs := resolveConfigPath(baseDir, src.Path)
			if isOutputInsideSource(outAbs, srcAbs) {
				issues = append(issues, Issue{
					File:    file,
					Line:    outputLine,
					Code:    "config.output_inside_source",
					Message: fmt.Sprintf("output %q must not be inside source %q (%q)", cfg.Output, src.Name, src.Path),
				})
			}
		}
	}

	return cfg, issues
}

var macroIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func parseSources(file string, node *yamlNode) ([]SourceConfig, []Issue) {
	var issues []Issue
	if node.Kind != yamlSequence {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.invalid_sources",
			Message: "sources must be a sequence",
		})
		return nil, issues
	}
	if len(node.SeqItems) == 0 {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.empty_sources",
			Message: "sources must contain at least one entry",
		})
		return nil, issues
	}

	allowed := map[string]bool{
		"name":          true,
		"type":          true,
		"path":          true,
		"format":        true,
		"ignore_macros": true,
	}
	seenNames := map[string]int{}
	var srcs []SourceConfig

	for _, item := range node.SeqItems {
		if item.Kind != yamlMapping {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.Line,
				Code:    "config.invalid_source_entry",
				Message: "each source entry must be a mapping",
			})
			continue
		}
		sc := SourceConfig{Line: item.Line}
		var macros *yamlNode
		present := map[string]bool{}
		for _, e := range item.MapItems {
			if !allowed[e.Key] {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.KeyLine,
					Code:    "config.unknown_key",
					Message: fmt.Sprintf("unknown key %q in sources entry", e.Key),
				})
				continue
			}
			present[e.Key] = true
			if e.Key == "ignore_macros" {
				macros = e.Value
				continue
			}
			if e.Value.Kind != yamlScalar {
				issues = append(issues, Issue{
					File:    file,
					Line:    e.ValueLine,
					Code:    "config.invalid_source_field",
					Message: fmt.Sprintf("sources.%s must be a string", e.Key),
				})
				continue
			}
			switch e.Key {
			case "name":
				sc.Name = e.Value.Value
			case "type":
				sc.Type = e.Value.Value
			case "path":
				sc.Path = e.Value.Value
			case "format":
				sc.Format = e.Value.Value
			}
		}

		if macros != nil {
			if sc.Format != CodeFormat || macros.Kind != yamlSequence {
				issues = append(issues, Issue{File: file, Line: macros.Line, Code: "config.invalid_source_field",
					Message: "sources.ignore_macros requires format: code and a list of C identifiers"})
			} else {
				for _, m := range macros.SeqItems {
					if m.Kind != yamlScalar || m.Tag != "!!str" || !macroIdentifier.MatchString(m.Value) {
						issues = append(issues, Issue{File: file, Line: m.Line, Code: "config.invalid_source_field",
							Message: "sources.ignore_macros entries must be C identifiers"})
						continue
					}
					sc.IgnoreMacros = append(sc.IgnoreMacros, m.Value)
				}
			}
		}
		for _, req := range []string{"name", "type", "path"} {
			if !present[req] {
				issues = append(issues, Issue{
					File:    file,
					Line:    item.Line,
					Code:    "config.missing_key",
					Message: fmt.Sprintf("missing required key %q in sources entry", req),
				})
			}
		}
		if present["name"] && strings.TrimSpace(sc.Name) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.Line,
				Code:    "config.invalid_source_field",
				Message: "sources.name must not be empty",
			})
		}
		if present["type"] && strings.TrimSpace(sc.Type) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.Line,
				Code:    "config.invalid_source_field",
				Message: "sources.type must not be empty",
			})
		}
		if present["path"] && strings.TrimSpace(sc.Path) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    item.Line,
				Code:    "config.invalid_source_field",
				Message: "sources.path must not be empty",
			})
		}
		if sc.Name != "" {
			if prev, dup := seenNames[sc.Name]; dup {
				issues = append(issues, Issue{
					File:    file,
					Line:    item.Line,
					Code:    "config.duplicate_source_name",
					Message: fmt.Sprintf("duplicate source name %q (first defined at line %d)", sc.Name, prev),
				})
			} else {
				seenNames[sc.Name] = item.Line
			}
		}
		srcs = append(srcs, sc)
	}
	return srcs, issues
}

func parseKinds(file string, node *yamlNode) (map[string]string, []Issue) {
	var issues []Issue
	kinds := map[string]string{}
	if node.Kind != yamlMapping {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.invalid_kinds",
			Message: "kinds must be a mapping",
		})
		return kinds, issues
	}
	if len(node.MapItems) == 0 {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.empty_kinds",
			Message: "kinds must contain at least one entry",
		})
		return kinds, issues
	}
	for _, e := range node.MapItems {
		if e.Key == CodeFormat || e.Key == "test_code" {
			issues = append(issues, Issue{File: file, Line: e.KeyLine, Code: "config.reserved_kind", Message: "code and test_code are reserved link roles"})
			continue
		}
		if e.Value.Kind != yamlScalar || strings.TrimSpace(e.Value.Value) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.ValueLine,
				Code:    "config.invalid_kind_code",
				Message: fmt.Sprintf("kind %q must map to a non-empty code string", e.Key),
			})
			continue
		}
		kinds[e.Key] = e.Value.Value
	}
	return kinds, issues
}

func parseLinksConfig(file string, node *yamlNode) (map[string]LinkRule, []Issue) {
	var issues []Issue
	links := map[string]LinkRule{}
	if node.Kind != yamlMapping {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.invalid_links",
			Message: "links must be a mapping",
		})
		return links, issues
	}
	for _, e := range node.MapItems {
		if e.Value.Kind != yamlMapping {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.ValueLine,
				Code:    "config.invalid_link_rule",
				Message: fmt.Sprintf("links.%s must be a mapping with 'from' and 'to'", e.Key),
			})
			continue
		}
		rule := LinkRule{Line: e.KeyLine}
		present := map[string]bool{}
		for _, sub := range e.Value.MapItems {
			switch sub.Key {
			case "from":
				present["from"] = true
				vals, seqIssues := parseStringSeq(file, sub.Value, fmt.Sprintf("links.%s.from", e.Key))
				issues = append(issues, seqIssues...)
				rule.From = vals
			case "to":
				present["to"] = true
				vals, seqIssues := parseStringSeq(file, sub.Value, fmt.Sprintf("links.%s.to", e.Key))
				issues = append(issues, seqIssues...)
				rule.To = vals
			default:
				issues = append(issues, Issue{
					File:    file,
					Line:    sub.KeyLine,
					Code:    "config.unknown_key",
					Message: fmt.Sprintf("unknown key %q in links.%s", sub.Key, e.Key),
				})
			}
		}
		if !present["from"] {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.KeyLine,
				Code:    "config.missing_key",
				Message: fmt.Sprintf("missing required key \"from\" in links.%s", e.Key),
			})
		}
		if !present["to"] {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.KeyLine,
				Code:    "config.missing_key",
				Message: fmt.Sprintf("missing required key \"to\" in links.%s", e.Key),
			})
		}
		links[e.Key] = rule
	}
	return links, issues
}

func parseStringSeq(file string, node *yamlNode, field string) ([]string, []Issue) {
	var issues []Issue
	if node.Kind != yamlSequence {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.invalid_link_rule",
			Message: fmt.Sprintf("%s must be a sequence of strings", field),
		})
		return nil, issues
	}
	var out []string
	for _, it := range node.SeqItems {
		if it.Kind != yamlScalar || strings.TrimSpace(it.Value) == "" {
			issues = append(issues, Issue{
				File:    file,
				Line:    it.Line,
				Code:    "config.invalid_link_rule",
				Message: fmt.Sprintf("%s entries must be non-empty strings", field),
			})
			continue
		}
		out = append(out, it.Value)
	}
	return out, issues
}

func parseLimits(file string, node *yamlNode) (LimitsConfig, []Issue) {
	var lim LimitsConfig
	var issues []Issue
	if node.Kind != yamlMapping {
		issues = append(issues, Issue{
			File:    file,
			Line:    node.Line,
			Code:    "config.invalid_limits",
			Message: "limits must be a mapping",
		})
		return lim, issues
	}
	allowed := map[string]*int{
		"file_mb":     &lim.FileMB,
		"unzip_mb":    &lim.UnzipMB,
		"zip_ratio":   &lim.ZipRatio,
		"zip_entries": &lim.ZipEntries,
		"seconds":     &lim.Seconds,
		"memory_mb":   &lim.MemoryMB,
	}
	for _, e := range node.MapItems {
		dst, ok := allowed[e.Key]
		if !ok {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.KeyLine,
				Code:    "config.unknown_key",
				Message: fmt.Sprintf("unknown key %q in limits", e.Key),
			})
			continue
		}
		if e.Value.Kind != yamlScalar {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.ValueLine,
				Code:    "config.invalid_limit_value",
				Message: fmt.Sprintf("limits.%s must be a positive integer", e.Key),
			})
			continue
		}
		v, err := strconv.Atoi(e.Value.Value)
		if err != nil || v <= 0 {
			issues = append(issues, Issue{
				File:    file,
				Line:    e.ValueLine,
				Code:    "config.invalid_limit_value",
				Message: fmt.Sprintf("limits.%s must be a positive integer, got %q", e.Key, e.Value.Value),
			})
			continue
		}
		*dst = v
	}
	return lim, issues
}

type idToken struct {
	literal string
	kind    string // "literal", "kind", "feature", "num"
	width   int    // for "num": 0 means variable digits, >0 means exact width
}

func parseIDsTemplate(tmpl string) ([]idToken, []string) {
	var tokens []idToken
	var errs []string
	i := 0
	for i < len(tmpl) {
		ch := tmpl[i]
		if ch == '}' {
			errs = append(errs, "unmatched '}' in ids template")
			i++
			continue
		}
		if ch != '{' {
			start := i
			for i < len(tmpl) && tmpl[i] != '{' && tmpl[i] != '}' {
				i++
			}
			tokens = append(tokens, idToken{kind: "literal", literal: tmpl[start:i]})
			continue
		}
		end := strings.IndexByte(tmpl[i+1:], '}')
		if end < 0 {
			errs = append(errs, "unclosed '{' in ids template")
			break
		}
		inner := tmpl[i+1 : i+1+end]
		i = i + 1 + end + 1

		switch {
		case inner == "kind":
			tokens = append(tokens, idToken{kind: "kind"})
		case inner == "feature":
			tokens = append(tokens, idToken{kind: "feature"})
		case inner == "num":
			tokens = append(tokens, idToken{kind: "num", width: 0})
		case strings.HasPrefix(inner, "num:"):
			spec := inner[len("num:"):]
			w, err := strconv.Atoi(spec)
			if err != nil || w <= 0 || !isAllDigits(spec) {
				errs = append(errs, fmt.Sprintf("invalid num format placeholder {%s} in ids template", inner))
				continue
			}
			tokens = append(tokens, idToken{kind: "num", width: w})
		default:
			errs = append(errs, fmt.Sprintf("disallowed placeholder {%s} in ids template (allowed: {kind}, {feature}, {num:...})", inner))
		}
	}
	return tokens, errs
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validateIDsTemplate(file string, line int, tmpl string) []Issue {
	_, errs := parseIDsTemplate(tmpl)
	var issues []Issue
	for _, msg := range errs {
		issues = append(issues, Issue{
			File:    file,
			Line:    line,
			Code:    "config.invalid_ids_placeholder",
			Message: msg,
		})
	}
	return issues
}

// MatchID checks whether id conforms to cfg.IDs for the given item kind.
func MatchID(cfg *Config, kind, id string) bool {
	if cfg == nil || cfg.IDs == "" {
		return true
	}
	kindCode, ok := cfg.Kinds[kind]
	if !ok {
		return false
	}
	tokens, errs := parseIDsTemplate(cfg.IDs)
	if len(errs) > 0 {
		return false
	}
	re, err := regexp.Compile("^" + idPattern(tokens, kindCode) + "$")
	return err == nil && re.MatchString(id)
}

// IDPattern returns the unanchored ID expression with the feature in capture 1, if present.
func IDPattern(cfg *Config, kind string) (*regexp.Regexp, error) {
	tokens, errs := parseIDsTemplate(cfg.IDs)
	code, ok := cfg.Kinds[kind]
	if !ok || len(errs) > 0 || cfg.IDs == "" {
		return nil, fmt.Errorf("invalid ID template or kind")
	}
	return regexp.Compile(idPattern(tokens, code))
}

func idPattern(tokens []idToken, kindCode string) string {
	var pattern strings.Builder
	for idx, tok := range tokens {
		switch tok.kind {
		case "literal":
			pattern.WriteString(regexp.QuoteMeta(tok.literal))
		case "kind":
			pattern.WriteString(regexp.QuoteMeta(kindCode))
		case "feature":
			// Exclude path separators, whitespace, and the immediately following literal's first char if any.
			excl := `/\\\s`
			if idx+1 < len(tokens) && tokens[idx+1].kind == "literal" && len(tokens[idx+1].literal) > 0 {
				nextCh := tokens[idx+1].literal[:1]
				excl += regexp.QuoteMeta(nextCh)
			}
			pattern.WriteString("([^" + excl + "]+)")
		case "num":
			if tok.width > 0 {
				pattern.WriteString(fmt.Sprintf("[0-9]{%d}", tok.width))
			} else {
				pattern.WriteString("[0-9]+")
			}
		}
	}
	return pattern.String()
}

func resolveConfigPath(baseDir, p string) string {
	// Normalize Windows backslashes so path containment checks work cross-platform.
	norm := strings.ReplaceAll(p, `\`, "/")
	var joined string
	if baseDir == "" || filepath.IsAbs(norm) || strings.HasPrefix(norm, "/") {
		joined = filepath.Clean(filepath.FromSlash(norm))
	} else {
		joined = filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(norm)))
	}
	if abs, err := filepath.Abs(joined); err == nil {
		return abs
	}
	return joined
}

// canonicalizePath resolves symlinks along the longest existing prefix of p.
func canonicalizePath(p string) string {
	abs := p
	if a, err := filepath.Abs(p); err == nil {
		abs = a
	}
	cur := filepath.Clean(abs)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, suffix...)
			return filepath.Clean(filepath.Join(parts...))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs)
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

func isOutputInsideSource(outPath, srcPath string) bool {
	outCanon := canonicalizePath(outPath)
	srcCanon := canonicalizePath(srcPath)

	if isPathInside(outCanon, srcCanon) {
		return true
	}

	// Check via os.SameFile along outPath's ancestor chain when source exists on disk.
	if srcInfo, err := os.Stat(srcCanon); err == nil {
		cur := outCanon
		for {
			if curInfo, statErr := os.Stat(cur); statErr == nil && os.SameFile(curInfo, srcInfo) {
				return true
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	// On case-insensitive platforms (macOS, Windows), also compare case-insensitively
	// so virtual/non-existent paths (e.g., D/out vs d) are caught.
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if isPathInside(strings.ToLower(outCanon), strings.ToLower(srcCanon)) {
			return true
		}
	}

	return false
}

func isPathInside(target, parent string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, "../"))
}
