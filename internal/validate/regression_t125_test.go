package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kl/internal/model"
)

// B6 (3MB): 3,000,000 '[' characters (~3MB) must be rejected safely via size/depth limit without crashing.
func TestRegressionB6_3MBDeepNesting(t *testing.T) {
	dir := t.TempDir()
	bad := "---\nid: " + strings.Repeat("[", 3000000) + "\n---\n"
	good := t120Item("REQ-A-002", "Valid", `"0.5s"`)
	if err := os.WriteFile(filepath.Join(dir, "REQ-A-001.md"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "REQ-A-002.md"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	items, issues := LoadItemsDir(dir, nil)
	if !hasIssueCode(issues, "yaml.size_limit") && !hasIssueCode(issues, "yaml.depth_limit") {
		t.Fatalf("expected yaml.size_limit or yaml.depth_limit for 3MB nested input, got %v", issues)
	}
	foundGood := false
	for _, it := range items {
		if it.ID == "REQ-A-002" {
			foundGood = true
		}
	}
	if !foundGood {
		t.Fatalf("expected valid sibling item REQ-A-002 to still be parsed")
	}
}

// B7: Block scalars (|-, >-) must preserve '#' lines and blank lines faithfully.
func TestRegressionB7_BlockScalarHashAndBlankLines(t *testing.T) {
	cases := []struct {
		name         string
		quote        string
		wantQuote    string
		sourceText   string
		wantMismatch bool
	}{
		{
			name:         "fabricated_hash_line_rejected",
			quote:        "|-\n      #include <fabricated.h>\n      int a;",
			wantQuote:    "#include <fabricated.h>\nint a;",
			sourceText:   "int a;",
			wantMismatch: true,
		},
		{
			name:         "blank_line_mismatch_rejected",
			quote:        "|-\n      first\n\n      second",
			wantQuote:    "first\n\nsecond",
			sourceText:   "first\nsecond",
			wantMismatch: true,
		},
		{
			name:         "true_quote_with_blank_line_accepted",
			quote:        "|-\n      first\n\n      second",
			wantQuote:    "first\n\nsecond",
			sourceText:   "first\n\nsecond",
			wantMismatch: false,
		},
		{
			name:         "true_quote_with_hash_line_accepted",
			quote:        "|-\n      #include <stdio.h>\n      int a;",
			wantQuote:    "#include <stdio.h>\nint a;",
			sourceText:   "#include <stdio.h>\nint a;",
			wantMismatch: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := t120Item("REQ-A-001", "T", tc.quote)
			it, parseIssues := ParseItem("REQ-A-001.md", []byte(raw), nil)
			if len(parseIssues) != 0 {
				t.Fatalf("unexpected parse issues: %v", parseIssues)
			}
			if it.Evidence[0].Quote != tc.wantQuote {
				t.Fatalf("parsed quote = %q, want %q", it.Evidence[0].Quote, tc.wantQuote)
			}
			docs := []model.Document{t120Doc("ok", tc.sourceText)}
			issues := ValidateAgainstDocuments([]*Item{it}, docs)
			if tc.wantMismatch {
				if !hasIssueCode(issues, "source.quote_not_found") {
					t.Fatalf("expected source.quote_not_found, got %v", issues)
				}
			} else if len(issues) != 0 {
				t.Fatalf("expected 0 issues, got %v", issues)
			}
		})
	}
}

// B8: Inline comment after a plain scalar containing a single quote must be stripped properly.
func TestRegressionB8_SingleQuoteValueWithInlineComment(t *testing.T) {
	y := `version: 1
project: p
sources:
  - name: docs
    type: folder
    path: Kim's # main
kinds: {requirement: REQ}
ids: "{kind}-{feature}-{num:03}"
links: {}
templates: t
output: "Kim's/out"
`
	cfg, issues := ParseConfig("kl.yaml", []byte(y), "/r")
	if cfg == nil || len(cfg.Sources) != 1 {
		t.Fatalf("expected 1 parsed source, got %+v (issues=%v)", cfg, issues)
	}
	if cfg.Sources[0].Path != "Kim's" {
		t.Fatalf("parsed path = %q, want %q", cfg.Sources[0].Path, "Kim's")
	}
	if !hasIssueCode(issues, "config.output_inside_source") {
		t.Fatalf("expected config.output_inside_source, got %v", issues)
	}
}

// Strict YAML AST rules: duplicate keys at all nesting levels, multiple documents, anchors, aliases.
func TestYAMLStrictRules_LineNumbers(t *testing.T) {
	t.Run("duplicate_keys_nested_and_top", func(t *testing.T) {
		y := `version: 1
project: p
project: p2
sources:
  - name: docs
    type: folder
    path: d
    path: d2
kinds:
  requirement: REQ
  requirement: REQ2
ids: "{kind}-{feature}-{num:03}"
links: {}
templates: t
output: o
`
		_, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		dupLines := map[int]bool{}
		for _, is := range issues {
			if is.Code == "yaml.duplicate_key" {
				dupLines[is.Line] = true
			}
		}
		for _, wantLine := range []int{3, 8, 11} {
			if !dupLines[wantLine] {
				t.Fatalf("expected yaml.duplicate_key at line %d, got issues %v", wantLine, issues)
			}
		}
	})

	t.Run("multiple_documents", func(t *testing.T) {
		y := t120BaseCfg + "---\nversion: 1\n"
		_, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		found := false
		for _, is := range issues {
			if is.Code == "yaml.multiple_documents" && is.Line > 1 {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected yaml.multiple_documents with line > 1, got %v", issues)
		}
	})

	t.Run("anchors_and_aliases_rejected_with_lines", func(t *testing.T) {
		y := `version: 1
project: &proj p
sources:
  - name: docs
    type: folder
    path: d
kinds: {requirement: REQ}
ids: "{kind}-{feature}-{num:03}"
links: {}
templates: *proj
output: o
`
		_, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		hasAnchor := false
		hasAlias := false
		for _, is := range issues {
			if is.Code == "yaml.anchor_not_allowed" && is.Line == 2 {
				hasAnchor = true
			}
			if is.Code == "yaml.alias_not_allowed" && is.Line == 10 {
				hasAlias = true
			}
		}
		if !hasAnchor || !hasAlias {
			t.Fatalf("expected anchor at line 2 and alias at line 10, got %v", issues)
		}
	})

	t.Run("explicit_null_and_empty_str_tags_rejected", func(t *testing.T) {
		for _, val := range []string{"!!null", `!!str ""`} {
			raw := t120Item("REQ-A-001", val, `"0.5s"`)
			_, issues := ParseItem("REQ-A-001.md", []byte(raw), nil)
			if !hasIssueCode(issues, "item.invalid_title") {
				t.Fatalf("title=%s: expected item.invalid_title, got %v", val, issues)
			}
		}
	})
}

// OS metadata files (.DS_Store, Thumbs.db) are ignored in items dir, while other non-.md files still fail.
func TestLoadItemsDir_IgnoreOSMetadataFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Thumbs.db"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "REQ-A-001.md"), []byte(t120Item("REQ-A-001", "Valid", `"0.5s"`)), 0o644); err != nil {
		t.Fatal(err)
	}

	items, issues := LoadItemsDir(dir, nil)
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues when only .DS_Store and Thumbs.db are present, got %v", issues)
	}
	if len(items) != 1 || items[0].ID != "REQ-A-001" {
		t.Fatalf("unexpected items: %+v", items)
	}

	// Adding .txt and .markdown must still trigger item.unexpected_file.
	for _, badName := range []string{"notes.txt", "REQ-A-002.markdown"} {
		if err := os.WriteFile(filepath.Join(dir, badName), []byte("garbage"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, issues2 := LoadItemsDir(dir, nil)
	unexpectedCount := 0
	for _, is := range issues2 {
		if is.Code == "item.unexpected_file" {
			unexpectedCount++
		}
	}
	if unexpectedCount != 2 {
		t.Fatalf("expected 2 item.unexpected_file issues for .txt and .markdown, got %v", issues2)
	}
}
