package validate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"kl/internal/model"
)

const t120SHA = "0000000000000000000000000000000000000000000000000000000000000001"

const t120BaseCfg = `version: 1
project: p
sources:
  - {name: docs, type: folder, path: d}
kinds: {requirement: REQ, design: DES}
ids: "{kind}-{feature}-{num:03}"
links: {satisfies: {from: [design], to: [requirement]}}
templates: t
output: o
`

func t120Item(id, title, quote string) string {
	return "---\nid: " + id + "\nkind: requirement\ntitle: " + title +
		"\nverification_status: unverified_candidate\nbasis: fact\nevidence:\n" +
		"  - source: docs\n    path: a.md\n    sha256: " + t120SHA +
		"\n    loc: L1\n    quote: " + quote + "\nlinks: []\n---\nbody\n"
}

func t120Doc(status, text string) model.Document {
	return model.Document{
		Ref:    model.SourceRef{Source: "docs", Path: "a.md", SHA256: t120SHA},
		Status: status,
		Blocks: []model.Block{{Loc: "L1", Text: text}},
	}
}

func hasIssueCode(issues []Issue, code string) bool {
	for _, is := range issues {
		if is.Code == code {
			return true
		}
	}
	return false
}

// B1: output inside source must be blocked across mixed abs/rel paths, case-insensitive FS, and symlinks.
func TestRegressionB1_OutputInsideSource(t *testing.T) {
	t.Run("rel_source_abs_output_with_rel_base", func(t *testing.T) {
		absOut, err := filepath.Abs("d/out")
		if err != nil {
			t.Fatal(err)
		}
		y := strings.Replace(t120BaseCfg, "output: o", "output: "+absOut, 1)
		_, issues := ParseConfig("kl.yaml", []byte(y), ".")
		if !hasIssueCode(issues, "config.output_inside_source") {
			t.Fatalf("expected config.output_inside_source, got %v", issues)
		}
	})

	t.Run("load_config_abs_source_rel_config_path", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		y := strings.Replace(t120BaseCfg, "path: d}", "path: "+filepath.Join(dir, "d")+"}", 1)
		y = strings.Replace(y, "output: o", "output: d/out", 1)
		if err := os.WriteFile(filepath.Join(dir, "kl2.yaml"), []byte(y), 0o644); err != nil {
			t.Fatal(err)
		}
		origWD, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		defer os.Chdir(origWD)
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		_, issues := LoadConfig("kl2.yaml")
		if !hasIssueCode(issues, "config.output_inside_source") {
			t.Fatalf("expected config.output_inside_source, got %v", issues)
		}
	})

	t.Run("symlink_output_pointing_to_source", func(t *testing.T) {
		dir := t.TempDir()
		srcDir := filepath.Join(dir, "d")
		if err := os.MkdirAll(srcDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(srcDir, filepath.Join(dir, "o")); err != nil {
			t.Skipf("symlink not supported: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "kl.yaml"), []byte(t120BaseCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		_, issues := LoadConfig(filepath.Join(dir, "kl.yaml"))
		if !hasIssueCode(issues, "config.output_inside_source") {
			t.Fatalf("expected config.output_inside_source for symlink output, got %v", issues)
		}
	})

	t.Run("case_insensitive_fs_path", func(t *testing.T) {
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			t.Skip("case-insensitive check targets darwin/windows")
		}
		y := strings.Replace(t120BaseCfg, "output: o", "output: D/out", 1)
		_, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		if !hasIssueCode(issues, "config.output_inside_source") {
			t.Fatalf("expected config.output_inside_source for D/out vs d, got %v", issues)
		}
	})
}

// B2: Document.Status must be trusted ("ok" or "partial"); failed/rejected/unsupported/empty must be rejected.
func TestRegressionB2_UntrustedDocumentStatus(t *testing.T) {
	it, parseIssues := ParseItem("REQ-A-001.md", []byte(t120Item("REQ-A-001", "T", `"0.5s"`)), nil)
	if len(parseIssues) != 0 {
		t.Fatalf("unexpected parse issues: %v", parseIssues)
	}

	for _, status := range []string{"failed", "rejected", "unsupported", ""} {
		t.Run("reject_"+status, func(t *testing.T) {
			issues := ValidateAgainstDocuments([]*Item{it}, []model.Document{t120Doc(status, "stop in 0.5s")})
			if !hasIssueCode(issues, "source.untrusted_document_status") {
				t.Fatalf("status=%q: expected source.untrusted_document_status, got %v", status, issues)
			}
		})
	}

	for _, status := range []string{"ok", "partial"} {
		t.Run("accept_"+status, func(t *testing.T) {
			issues := ValidateAgainstDocuments([]*Item{it}, []model.Document{t120Doc(status, "stop in 0.5s")})
			if len(issues) != 0 {
				t.Fatalf("status=%q: expected 0 issues, got %v", status, issues)
			}
		})
	}
}

// B3: Duplicate (source, path) documents must be reported regardless of order.
func TestRegressionB3_DuplicateDocumentsOrderIndependent(t *testing.T) {
	it, parseIssues := ParseItem("REQ-A-001.md", []byte(t120Item("REQ-A-001", "T", `"0.5s"`)), nil)
	if len(parseIssues) != 0 {
		t.Fatalf("unexpected parse issues: %v", parseIssues)
	}

	dStale := t120Doc("ok", "changed")
	dGood := t120Doc("ok", "stop in 0.5s")

	issues1 := ValidateAgainstDocuments([]*Item{it}, []model.Document{dStale, dGood})
	issues2 := ValidateAgainstDocuments([]*Item{it}, []model.Document{dGood, dStale})

	if !hasIssueCode(issues1, "source.duplicate_document") {
		t.Fatalf("stale-first: expected source.duplicate_document, got %v", issues1)
	}
	if !hasIssueCode(issues2, "source.duplicate_document") {
		t.Fatalf("stale-last: expected source.duplicate_document, got %v", issues2)
	}
	if len(issues1) != len(issues2) {
		t.Fatalf("expected identical issue counts regardless of order, got %d vs %d", len(issues1), len(issues2))
	}
}

// B4: .MD and .markdown (and other non-.md) files in items dir must not be silently ignored.
func TestRegressionB4_CaseVariantAndUnexpectedItemFiles(t *testing.T) {
	for _, name := range []string{"REQ-A-001.MD", "REQ-A-001.markdown"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("garbage"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, issues := LoadItemsDir(dir, nil)
			if len(issues) == 0 {
				t.Fatalf("%s: expected validation issues, got 0", name)
			}
		})
	}
}

// B5: Whitespace-only quote, YAML null/~, and empty block scalar (|) must be rejected.
func TestRegressionB5_EmptyAndNullRequiredValues(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"quote_space", t120Item("REQ-A-001", "T", `" "`), "item.invalid_evidence_field"},
		{"quote_null", t120Item("REQ-A-001", "T", "null"), "item.invalid_evidence_field"},
		{"title_null", t120Item("REQ-A-001", "null", `"0.5s"`), "item.invalid_title"},
		{"title_tilde", t120Item("REQ-A-001", "~", `"0.5s"`), "item.invalid_title"},
		{"title_empty_block_scalar", t120Item("REQ-A-001", "|", `"0.5s"`), "item.invalid_title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := ParseItem("REQ-A-001.md", []byte(tc.raw), nil)
			if !hasIssueCode(issues, tc.code) {
				t.Fatalf("expected %s, got %v", tc.code, issues)
			}
		})
	}

	t.Run("config_project_null", func(t *testing.T) {
		y := strings.Replace(t120BaseCfg, "project: p", "project: null", 1)
		_, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		if !hasIssueCode(issues, "config.invalid_project") {
			t.Fatalf("expected config.invalid_project, got %v", issues)
		}
	})
}

// B6: Deeply nested YAML flow collections and oversized inputs must report issues without crashing.
func TestRegressionB6_DeepNestingAndSizeLimit(t *testing.T) {
	t.Run("deep_flow_nesting_no_crash", func(t *testing.T) {
		dir := t.TempDir()
		bad := "---\nid: " + strings.Repeat("[", 300000) + "\n---\n"
		good := t120Item("REQ-A-002", "Valid", `"0.5s"`)
		if err := os.WriteFile(filepath.Join(dir, "REQ-A-001.md"), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "REQ-A-002.md"), []byte(good), 0o644); err != nil {
			t.Fatal(err)
		}
		items, issues := LoadItemsDir(dir, nil)
		if !hasIssueCode(issues, "yaml.depth_limit") {
			t.Fatalf("expected yaml.depth_limit, got %v", issues)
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
	})

	t.Run("oversized_yaml_rejected", func(t *testing.T) {
		big := make([]byte, maxYAMLBytes+1)
		for i := range big {
			big[i] = 'a'
		}
		_, issues := ParseConfig("big.yaml", big, "/r")
		if !hasIssueCode(issues, "yaml.size_limit") {
			t.Fatalf("expected yaml.size_limit, got %v", issues)
		}
	})
}

// N1: Indentless YAML sequences (same indentation as parent mapping key) must be accepted.
func TestRegressionN1_IndentlessYAMLSequence(t *testing.T) {
	t.Run("item_indentless_evidence", func(t *testing.T) {
		raw := strings.ReplaceAll(t120Item("REQ-A-001", "T", `"0.5s"`), "\n  - source", "\n- source")
		raw = strings.ReplaceAll(raw, "\n    ", "\n  ")
		it, issues := ParseItem("REQ-A-001.md", []byte(raw), nil)
		if len(issues) != 0 {
			t.Fatalf("expected 0 issues for indentless evidence sequence, got %v", issues)
		}
		if it == nil || len(it.Evidence) != 1 || it.Evidence[0].Quote != "0.5s" {
			t.Fatalf("unexpected parsed item: %+v", it)
		}
	})

	t.Run("config_indentless_sources", func(t *testing.T) {
		y := strings.Replace(t120BaseCfg, "  - {name", "- {name", 1)
		cfg, issues := ParseConfig("kl.yaml", []byte(y), "/r")
		if len(issues) != 0 {
			t.Fatalf("expected 0 issues for indentless sources sequence, got %v", issues)
		}
		if cfg == nil || len(cfg.Sources) != 1 || cfg.Sources[0].Name != "docs" {
			t.Fatalf("unexpected parsed config: %+v", cfg)
		}
	})
}
