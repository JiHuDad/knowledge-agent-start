package validate

import (
	"strings"
	"testing"
)

func TestTraceConfig(t *testing.T) {
	base := strings.Replace(taskBase, "links: {}", "links: {implements: {from: [code, test_code], to: [requirement, test_code, code]}}", 1)
	parse := func(value string) (*Config, []Issue) {
		return ParseConfig("kl.yaml", []byte("trace: "+value+"\n"+base), ".")
	}
	cfg, issues := parse(`{ref_patterns: ['S[0-9]+'], code_features: {P: ['src/*']}, test_paths: ['*_test.*'], max_questions: 0, require: {missing_implementation: {kind: requirement, link: implements, features: [P]}, unsupported_code: {kind: code, link: implements}}}`)
	if len(issues) != 0 || cfg.Trace.Require["missing_implementation"].Features[0] != "P" || cfg.Trace.TestPaths[0] != "*_test.*" || cfg.Trace.CodeFeatures["P"][0] != "src/*" {
		t.Fatal(issues, cfg)
	}
	for _, s := range []string{
		"[]",
		"{extra: 1}",
		"{ref_patterns: ['[']}",
		"{ref_patterns: [1]}",
		"{test_paths: ['[']}",
		"{code_features: {P: ['a[']}}",
		"{code_features: {1: [a]}}",
		"{test_paths: true}",
		"{max_questions: -1}",
		"{max_questions: '2'}",
		"{max_questions: 1.5}",
		"{require: []}",
		"{require: {bad: {kind: code, link: implements}}}",
		"{require: {unsupported_code: {kind: bad, link: implements}}}",
		"{require: {unsupported_code: {kind: code, link: bad}}}",
		"{require: {unsupported_code: {kind: test_code, link: implements, extra: []}}}",
		"{require: {unsupported_code: {kind: code, link: implements, features: [true]}}}",
	} {
		if _, issues := parse(s); len(issues) == 0 {
			t.Errorf("accepted %s", s)
		}
	}
	for _, k := range []string{"code", "test_code"} {
		cfg.Kinds[k] = "SRC"
		_, issues := ParseItem("SRC-P-001.md", []byte("---\nid: SRC-P-001\nkind: "+k+"\ntitle: 예\nverification_status: verified\nbasis: unknown\nevidence: []\nlinks: []\n---\n사유"), cfg)
		if !hasCode(issues, "item.unknown_kind") {
			t.Error(issues)
		}
	}
}
