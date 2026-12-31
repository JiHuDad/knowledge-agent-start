package validate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	maxYAMLBytes = 2 * 1024 * 1024 // 2 MiB per YAML file / frontmatter
	maxYAMLDepth = 64              // maximum nesting depth for YAML structures
)

type yamlKind int

const (
	yamlScalar yamlKind = iota
	yamlMapping
	yamlSequence
)

type yamlMapEntry struct {
	Key       string
	KeyTag    string
	KeyLine   int
	Value     *yamlNode
	ValueLine int
}

type yamlNode struct {
	Kind     yamlKind
	Tag      string // Resolved scalar type, e.g. !!str or !!int.
	Line     int
	Value    string
	MapItems []yamlMapEntry
	SeqItems []*yamlNode
}

var yamlErrLineRe = regexp.MustCompile(`line (\d+)`)

// parseYAML parses YAML bytes using go.yaml.in/yaml/v3 (yaml.Node AST).
// lineOffset is added to 1-based YAML line numbers (e.g. 1 for frontmatter after '---').
func parseYAML(file string, data []byte, lineOffset int) (*yamlNode, []Issue) {
	if len(data) > maxYAMLBytes {
		return nil, []Issue{{
			File:    file,
			Line:    1 + lineOffset,
			Code:    "yaml.size_limit",
			Message: fmt.Sprintf("YAML input exceeds maximum allowed size (%d bytes)", maxYAMLBytes),
		}}
	}

	if !utf8.Valid(data) {
		return nil, []Issue{{
			File:    file,
			Line:    1 + lineOffset,
			Code:    "yaml.invalid_utf8",
			Message: "invalid UTF-8 encoding",
		}}
	}

	// Strip optional UTF-8 BOM.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	// Pre-scan flow nesting depth to prevent pathological deeply nested inputs
	// from exhausting stack or memory inside the YAML parser.
	if line, exceeded := checkFlowNestingDepth(data, maxYAMLDepth); exceeded {
		return nil, []Issue{{
			File:    file,
			Line:    line + lineOffset,
			Code:    "yaml.depth_limit",
			Message: fmt.Sprintf("YAML nesting depth exceeds maximum allowed depth (%d)", maxYAMLDepth),
		}}
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	err := dec.Decode(&doc)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		code := "yaml.syntax_error"
		if strings.Contains(err.Error(), "found a tab character") {
			code = "yaml.tab_indent"
		}
		return nil, []Issue{{
			File:    file,
			Line:    extractYAMLErrorLine(err, lineOffset),
			Code:    code,
			Message: err.Error(),
		}}
	}

	var issues []Issue

	// Reject multiple YAML documents in a single file/frontmatter.
	var extra yaml.Node
	err2 := dec.Decode(&extra)
	if err2 == nil {
		extraLine := extra.Line
		if extra.Kind == yaml.DocumentNode && len(extra.Content) > 0 && extra.Content[0].Line > 0 {
			extraLine = extra.Content[0].Line
		}
		if extraLine <= 0 {
			extraLine = 1
		}
		issues = append(issues, Issue{
			File:    file,
			Line:    extraLine + lineOffset,
			Code:    "yaml.multiple_documents",
			Message: "multiple YAML documents are not allowed",
		})
	} else if !errors.Is(err2, io.EOF) {
		issues = append(issues, Issue{
			File:    file,
			Line:    extractYAMLErrorLine(err2, lineOffset),
			Code:    "yaml.multiple_documents",
			Message: fmt.Sprintf("unexpected second YAML document or trailing content: %v", err2),
		})
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, issues
	}

	root := convertYAMLNode(file, doc.Content[0], lineOffset, 0, &issues)
	return root, issues
}

func convertYAMLNode(file string, n *yaml.Node, lineOffset, depth int, issues *[]Issue) *yamlNode {
	if n == nil {
		return &yamlNode{Kind: yamlScalar, Line: 1 + lineOffset}
	}
	line := n.Line + lineOffset
	if n.Line <= 0 {
		line = 1 + lineOffset
	}

	if depth > maxYAMLDepth {
		*issues = append(*issues, Issue{
			File:    file,
			Line:    line,
			Code:    "yaml.depth_limit",
			Message: fmt.Sprintf("YAML nesting depth exceeds maximum allowed depth (%d)", maxYAMLDepth),
		})
		return &yamlNode{Kind: yamlScalar, Line: line}
	}

	if n.Anchor != "" {
		*issues = append(*issues, Issue{
			File:    file,
			Line:    line,
			Code:    "yaml.anchor_not_allowed",
			Message: fmt.Sprintf("YAML anchor &%s is not allowed", n.Anchor),
		})
	}

	switch n.Kind {
	case yaml.AliasNode:
		*issues = append(*issues, Issue{
			File:    file,
			Line:    line,
			Code:    "yaml.alias_not_allowed",
			Message: fmt.Sprintf("YAML alias *%s is not allowed", n.Value),
		})
		return &yamlNode{Kind: yamlScalar, Line: line}

	case yaml.MappingNode:
		out := &yamlNode{
			Kind: yamlMapping,
			Line: line,
		}
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			kNode := n.Content[i]
			vNode := n.Content[i+1]

			kLine := kNode.Line + lineOffset
			if kNode.Line <= 0 {
				kLine = line
			}
			vLine := vNode.Line + lineOffset
			if vNode.Line <= 0 {
				vLine = kLine
			}

			if kNode.Anchor != "" {
				*issues = append(*issues, Issue{
					File:    file,
					Line:    kLine,
					Code:    "yaml.anchor_not_allowed",
					Message: fmt.Sprintf("YAML anchor &%s is not allowed", kNode.Anchor),
				})
			}
			if kNode.Kind == yaml.AliasNode {
				*issues = append(*issues, Issue{
					File:    file,
					Line:    kLine,
					Code:    "yaml.alias_not_allowed",
					Message: fmt.Sprintf("YAML alias *%s is not allowed", kNode.Value),
				})
				continue
			}
			if kNode.Kind != yaml.ScalarNode {
				*issues = append(*issues, Issue{
					File:    file,
					Line:    kLine,
					Code:    "yaml.invalid_key",
					Message: "YAML mapping key must be a scalar",
				})
				continue
			}

			key := kNode.Value
			if kNode.ShortTag() == "!!null" {
				key = ""
			}
			if prevLine, dup := seen[key]; dup {
				*issues = append(*issues, Issue{
					File:    file,
					Line:    kLine,
					Code:    "yaml.duplicate_key",
					Message: fmt.Sprintf("duplicate key %q (first defined at line %d)", key, prevLine),
				})
				// Still inspect the duplicate value for anchors/aliases/nested duplicates.
				_ = convertYAMLNode(file, vNode, lineOffset, depth+1, issues)
				continue
			}
			seen[key] = kLine

			val := convertYAMLNode(file, vNode, lineOffset, depth+1, issues)
			out.MapItems = append(out.MapItems, yamlMapEntry{
				Key:       key,
				KeyTag:    kNode.ShortTag(),
				KeyLine:   kLine,
				Value:     val,
				ValueLine: vLine,
			})
		}
		return out

	case yaml.SequenceNode:
		out := &yamlNode{
			Kind:     yamlSequence,
			Line:     line,
			SeqItems: make([]*yamlNode, 0, len(n.Content)),
		}
		for _, item := range n.Content {
			out.SeqItems = append(out.SeqItems, convertYAMLNode(file, item, lineOffset, depth+1, issues))
		}
		return out

	case yaml.ScalarNode:
		val := n.Value
		tag := n.ShortTag()
		if tag == "!!null" {
			val = ""
		}
		return &yamlNode{
			Kind:  yamlScalar,
			Tag:   tag,
			Line:  line,
			Value: val,
		}

	default:
		return &yamlNode{Kind: yamlScalar, Line: line}
	}
}

func extractYAMLErrorLine(err error, lineOffset int) int {
	if err == nil {
		return 1 + lineOffset
	}
	if m := yamlErrLineRe.FindStringSubmatch(err.Error()); len(m) == 2 {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil && n > 0 {
			return n + lineOffset
		}
	}
	return 1 + lineOffset
}

// checkFlowNestingDepth scans raw YAML bytes for excessive flow collection nesting ('[' / '{')
// outside quoted strings and comments.
func checkFlowNestingDepth(data []byte, limit int) (int, bool) {
	depth := 0
	line := 1
	inSingle := false
	inDouble := false
	inComment := false

	for i := 0; i < len(data); i++ {
		c := data[i]
		if c == '\n' {
			line++
			inComment = false
			continue
		}
		if inComment {
			continue
		}
		if inSingle {
			if c == '\'' {
				if i+1 < len(data) && data[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}
		if inDouble {
			if c == '\\' {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '#':
			if i == 0 || data[i-1] == ' ' || data[i-1] == '\t' || data[i-1] == '\n' || data[i-1] == '\r' {
				inComment = true
			}
		case '\'':
			if i == 0 || strings.ContainsRune(" \t\n\r:[,{", rune(data[i-1])) {
				inSingle = true
			}
		case '"':
			if i == 0 || strings.ContainsRune(" \t\n\r:[,{", rune(data[i-1])) {
				inDouble = true
			}
		case '[', '{':
			depth++
			if depth > limit {
				return line, true
			}
		case ']', '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return 0, false
}
