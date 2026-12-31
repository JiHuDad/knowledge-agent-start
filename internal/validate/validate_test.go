package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kl/internal/model"
)

const validSHA = "0fca84430e21df903b2f97ecd4de061007d516f39216409026a848a8fa0e34ff"

func hasCode(issues []Issue, code string) bool {
	for _, is := range issues {
		if is.Code == code {
			return true
		}
	}
	return false
}

func TestParseConfig_Valid(t *testing.T) {
	yamlData := `
version: 1
project: sample
sources:
  - {name: docs, type: folder, path: samples/a/docs}
  - {name: wiki, type: folder, path: samples/a/wiki, format: confluence}
  - {name: code, type: git, path: samples/a/src}
kinds: {requirement: REQ, design: DES, test: TST}
ids: "{kind}-{feature}-{num:03}"
links: {satisfies: {from: [design], to: [requirement]}, verifies: {from: [test], to: [requirement]}}
templates: templates/default
output: knowledge/
limits: {file_mb: 30, unzip_mb: 200, zip_ratio: 100, zip_entries: 5000, seconds: 60, memory_mb: 512}
`
	cfg, issues := ParseConfig("kl.yaml", []byte(yamlData), "/repo")
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues, got %v", issues)
	}
	if cfg.Project != "sample" || cfg.Version != 1 || len(cfg.Sources) != 3 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if cfg.Limits.FileMB != 30 || cfg.Limits.MemoryMB != 512 {
		t.Fatalf("unexpected limits: %+v", cfg.Limits)
	}
}

func TestParseConfig_AllViolationsReported(t *testing.T) {
	yamlData := `
version: 2
project: ""
extra_top: 123
sources:
  - {name: docs, type: folder, path: samples/a/docs, bogus: 1}
  - {name: docs, type: folder, path: samples/a/wiki}
kinds: {requirement: REQ}
ids: "{kind}-{org}-{num:abc}"
links:
  satisfies: {from: [design], to: [requirement], badkey: true}
output: samples/a/docs/out
limits: {file_mb: -5, unknown_limit: 10}
`
	_, issues := ParseConfig("kl.yaml", []byte(yamlData), "/repo")

	wantCodes := []string{
		"config.invalid_version",
		"config.invalid_project",
		"config.unknown_key",
		"config.duplicate_source_name",
		"config.invalid_ids_placeholder",
		"config.missing_key", // templates
		"config.unknown_link_kind",
		"config.output_inside_source",
		"config.invalid_limit_value",
	}
	for _, code := range wantCodes {
		if !hasCode(issues, code) {
			t.Errorf("expected issue code %q, got issues: %v", code, issues)
		}
	}
}

func TestParseConfig_WindowsPathOutputInsideSource(t *testing.T) {
	yamlData := `
version: 1
project: win-test
sources:
  - {name: docs, type: folder, path: 'data\docs'}
kinds: {req: REQ}
ids: "{kind}-{feature}-{num:03}"
links: {}
templates: templates/default
output: 'data\docs\knowledge'
`
	_, issues := ParseConfig("kl.yaml", []byte(yamlData), "/repo")
	if !hasCode(issues, "config.output_inside_source") {
		t.Fatalf("expected config.output_inside_source for Windows path, got: %v", issues)
	}
}

func TestParseConfig_BrokenInputs(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		_, issues := ParseConfig("kl.yaml", nil, "/repo")
		if !hasCode(issues, "config.empty") {
			t.Fatalf("expected config.empty, got %v", issues)
		}
	})
	t.Run("invalid utf8", func(t *testing.T) {
		_, issues := ParseConfig("kl.yaml", []byte{0xff, 0xfe, 0xfd}, "/repo")
		if !hasCode(issues, "yaml.invalid_utf8") {
			t.Fatalf("expected yaml.invalid_utf8, got %v", issues)
		}
	})
	t.Run("duplicate key", func(t *testing.T) {
		data := "version: 1\nversion: 1\nproject: p\nsources: [{name: s, type: folder, path: d}]\nkinds: {r: R}\nids: \"{kind}-{num:02}\"\nlinks: {}\ntemplates: t\noutput: o\n"
		_, issues := ParseConfig("kl.yaml", []byte(data), "/repo")
		if !hasCode(issues, "yaml.duplicate_key") {
			t.Fatalf("expected yaml.duplicate_key, got %v", issues)
		}
	})
	t.Run("tab indent", func(t *testing.T) {
		data := "version: 1\n\tproject: p\n"
		_, issues := ParseConfig("kl.yaml", []byte(data), "/repo")
		if !hasCode(issues, "yaml.tab_indent") {
			t.Fatalf("expected yaml.tab_indent, got %v", issues)
		}
	})
}

func sampleConfig(t *testing.T) *Config {
	t.Helper()
	yamlData := `
version: 1
project: sample
sources:
  - {name: docs, type: folder, path: samples/a/docs}
  - {name: wiki, type: folder, path: samples/a/wiki, format: confluence}
kinds: {requirement: REQ, design: DES, test: TST}
ids: "{kind}-{feature}-{num:03}"
links:
  satisfies: {from: [design], to: [requirement]}
  verifies: {from: [test], to: [requirement]}
templates: templates/default
output: knowledge/
`
	cfg, issues := ParseConfig("kl.yaml", []byte(yamlData), "/repo")
	if len(issues) != 0 {
		t.Fatalf("sampleConfig failed: %v", issues)
	}
	return cfg
}

func TestParseItem_ValidAndInvalid(t *testing.T) {
	cfg := sampleConfig(t)

	validItem := `---
id: REQ-PUMP-001
kind: requirement
title: 과압 시 펌프 정지
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: wiki, path: "pump-overview.xhtml", sha256: "` + validSHA + `", loc: "body/p[2]", quote: "과압이 감지되면 펌프를 멈춘다."}
links: []
---
본문 내용
`
	it, issues := ParseItem("items/REQ-PUMP-001.md", []byte(validItem), cfg)
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues, got %v", issues)
	}
	if it.ID != "REQ-PUMP-001" || len(it.Evidence) != 1 {
		t.Fatalf("unexpected item: %+v", it)
	}

	// Unknown basis with body reason is valid without evidence.
	unknownValid := `---
id: REQ-PUMP-002
kind: requirement
title: 미확인 항목
verification_status: verified
basis: unknown
evidence: []
links: []
---
원본 문서에서 관련 근거를 찾지 못함.
`
	_, issues = ParseItem("items/REQ-PUMP-002.md", []byte(unknownValid), cfg)
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues for valid unknown item, got %v", issues)
	}

	// Unknown basis with empty body must fail.
	unknownNoBody := `---
id: REQ-PUMP-003
kind: requirement
title: 미확인 항목
verification_status: unverified_candidate
basis: unknown
evidence: []
links: []
---
   
`
	_, issues = ParseItem("items/REQ-PUMP-003.md", []byte(unknownNoBody), cfg)
	if !hasCode(issues, "item.missing_unknown_reason") {
		t.Fatalf("expected item.missing_unknown_reason, got %v", issues)
	}

	// Multiple violations reported at once with line numbers.
	badItem := `---
id: BAD-ID
id: BAD-ID-DUP
kind: requirement
title: 제목
verification_status: draft
basis: fact
extra_field: nope
evidence: []
links:
  - {type: unknown_rel, to: REQ-PUMP-001, extra: 1}
---
본문
`
	_, issues = ParseItem("items/REQ-PUMP-999.md", []byte(badItem), cfg)
	wantCodes := []string{
		"yaml.duplicate_key",
		"item.invalid_verification_status",
		"item.unknown_key",
		"item.filename_id_mismatch",
		"item.id_format_mismatch",
		"item.missing_evidence",
		"item.unknown_link_type",
	}
	for _, code := range wantCodes {
		if !hasCode(issues, code) {
			t.Errorf("expected code %q, got: %v", code, issues)
		}
	}
	for _, is := range issues {
		if is.File == "" || is.Line <= 0 {
			t.Errorf("expected file and positive line number on issue: %+v", is)
		}
	}
}

func TestParseItem_EvidenceFieldValidation(t *testing.T) {
	cfg := sampleConfig(t)
	badEv := `---
id: REQ-PUMP-001
kind: requirement
title: 근거 오류
verification_status: unverified_candidate
basis: hypothesis
evidence:
  - {source: unknown_src, path: "../escape.docx", sha256: "short", loc: "", quote: ""}
links: []
---
본문
`
	_, issues := ParseItem("items/REQ-PUMP-001.md", []byte(badEv), cfg)
	for _, code := range []string{
		"item.unknown_evidence_source",
		"item.invalid_evidence_path",
		"item.invalid_sha256",
		"item.invalid_evidence_field",
	} {
		if !hasCode(issues, code) {
			t.Errorf("expected code %q, got: %v", code, issues)
		}
	}
}

func TestValidateCross_DuplicateAndLinks(t *testing.T) {
	cfg := sampleConfig(t)

	items := []*Item{
		{File: "a/REQ-PUMP-001.md", ID: "REQ-PUMP-001", IDLine: 2, Kind: "requirement"},
		{File: "b/REQ-PUMP-001.md", ID: "REQ-PUMP-001", IDLine: 2, Kind: "requirement"},
		{
			File: "a/DES-PUMP-001.md", ID: "DES-PUMP-001", IDLine: 2, Kind: "design",
			Links: []Link{
				{Type: "satisfies", To: "REQ-PUMP-001", Line: 8},  // valid
				{Type: "satisfies", To: "REQ-PUMP-999", Line: 9},  // broken
				{Type: "verifies", To: "REQ-PUMP-001", Line: 10},  // invalid from (design != test)
				{Type: "satisfies", To: "TST-PUMP-001", Line: 11}, // invalid to (test != requirement)
			},
		},
		{File: "a/TST-PUMP-001.md", ID: "TST-PUMP-001", IDLine: 2, Kind: "test"},
	}

	issues := ValidateCross(items, cfg)
	for _, code := range []string{
		"cross.duplicate_id",
		"cross.broken_link",
		"cross.invalid_link_from",
		"cross.invalid_link_to",
	} {
		if !hasCode(issues, code) {
			t.Errorf("expected code %q, got: %v", code, issues)
		}
	}
}

func TestValidateAgainstDocuments_RealSamplesAndTampering(t *testing.T) {
	docsDir := filepath.Join("..", "..", "samples", "a", "expected", "read")
	docs, loadIssues := LoadDocumentsDir(docsDir)
	if len(loadIssues) != 0 {
		t.Fatalf("LoadDocumentsDir(%s) failed: %v", docsDir, loadIssues)
	}
	if len(docs) == 0 {
		t.Fatalf("expected sample documents in %s", docsDir)
	}

	// Exact match including NBSP (\u00a0) in body/p[4] of pump-overview.xhtml.json.
	validItem := &Item{
		File: "items/REQ-PUMP-001.md",
		ID:   "REQ-PUMP-001",
		Evidence: []Evidence{
			{
				Source: "wiki",
				Path:   "pump-overview.xhtml",
				SHA256: validSHA,
				Loc:    "body/p[2]",
				Quote:  "과압이 감지되면 펌프를 멈춘다.",
				Line:   8,
			},
			{
				Source: "wiki",
				Path:   "pump-overview.xhtml",
				SHA256: validSHA,
				Loc:    "body/p[4]",
				Quote:  "압력 10\u00a0bar 초과",
				Line:   9,
			},
		},
	}
	if issues := ValidateAgainstDocuments([]*Item{validItem}, docs); len(issues) != 0 {
		t.Fatalf("expected 0 issues for valid sample evidence, got: %v", issues)
	}

	// Tampering tests:
	// 1) NBSP replaced with normal space -> MUST fail (no whitespace normalization).
	// 2) Quote from body/p[2] cited under body/p[5] -> MUST fail (no cross-loc matching).
	// 3) Wrong sha256 -> MUST fail.
	// 4) Non-existent loc -> MUST fail.
	// 5) Non-existent document -> MUST fail.
	tampered := &Item{
		File: "items/REQ-PUMP-002.md",
		ID:   "REQ-PUMP-002",
		Evidence: []Evidence{
			{Source: "wiki", Path: "pump-overview.xhtml", SHA256: validSHA, Loc: "body/p[4]", Quote: "압력 10 bar 초과", Line: 8},
			{Source: "wiki", Path: "pump-overview.xhtml", SHA256: validSHA, Loc: "body/p[5]", Quote: "과압이 감지되면 펌프를 멈춘다.", Line: 9},
			{Source: "wiki", Path: "pump-overview.xhtml", SHA256: strings.Repeat("a", 64), Loc: "body/p[2]", Quote: "과압이 감지되면 펌프를 멈춘다.", Line: 10},
			{Source: "wiki", Path: "pump-overview.xhtml", SHA256: validSHA, Loc: "body/p[99]", Quote: "과압", Line: 11},
			{Source: "wiki", Path: "no-such-doc.xhtml", SHA256: validSHA, Loc: "body/p[1]", Quote: "x", Line: 12},
		},
	}
	issues := ValidateAgainstDocuments([]*Item{tampered}, docs)
	for _, code := range []string{
		"source.quote_not_found",
		"source.sha256_mismatch",
		"source.loc_not_found",
		"source.document_not_found",
	} {
		if !hasCode(issues, code) {
			t.Errorf("expected code %q, got: %v", code, issues)
		}
	}
	// Specifically verify both line 8 (whitespace tamper) and line 9 (wrong loc) failed with quote_not_found.
	var gotLine8, gotLine9 bool
	for _, is := range issues {
		if is.Code == "source.quote_not_found" && is.Line == 8 {
			gotLine8 = true
		}
		if is.Code == "source.quote_not_found" && is.Line == 9 {
			gotLine9 = true
		}
	}
	if !gotLine8 || !gotLine9 {
		t.Fatalf("expected quote_not_found on both line 8 and line 9, got: %v", issues)
	}
}

func TestRun_TwoDifferentOrganizations(t *testing.T) {
	// Org A: hyphenated 3-digit IDs, requirement/design/test
	orgADir := t.TempDir()
	cfgAPath := filepath.Join(orgADir, "kl.yaml")
	itemsADir := filepath.Join(orgADir, "items")
	if err := os.MkdirAll(itemsADir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgA := `version: 1
project: org-a
sources:
  - {name: wiki, type: folder, path: wiki, format: confluence}
kinds: {requirement: REQ, design: DES}
ids: "{kind}-{feature}-{num:03}"
links:
  satisfies: {from: [design], to: [requirement]}
templates: templates/a
output: out/
`
	if err := os.WriteFile(cfgAPath, []byte(cfgA), 0o644); err != nil {
		t.Fatal(err)
	}
	reqA := `---
id: REQ-PUMP-001
kind: requirement
title: 펌프 정지
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: wiki, path: "pump-overview.xhtml", sha256: "` + validSHA + `", loc: "body/p[2]", quote: "펌프를 멈춘다."}
links: []
---
본문
`
	desA := `---
id: DES-PUMP-001
kind: design
title: 펌프 정지 설계
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: wiki, path: "pump-overview.xhtml", sha256: "` + validSHA + `", loc: "body/p[2]", quote: "과압이 감지되면"}
links:
  - {type: satisfies, to: REQ-PUMP-001}
---
설계 본문
`
	if err := os.WriteFile(filepath.Join(itemsADir, "REQ-PUMP-001.md"), []byte(reqA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(itemsADir, "DES-PUMP-001.md"), []byte(desA), 0o644); err != nil {
		t.Fatal(err)
	}

	resA := Run(Options{
		ConfigPath: cfgAPath,
		ItemsDir:   itemsADir,
		DocsDir:    filepath.Join("..", "..", "samples", "a", "expected", "read"),
	})
	if !resA.OK() {
		t.Fatalf("Org A validation failed: %v", resA.Issues)
	}

	// Org B: underscore 4-digit IDs, story/spec/qa, Korean paths with spaces
	orgBDir := t.TempDir()
	cfgBPath := filepath.Join(orgBDir, "kl.yaml")
	itemsBDir := filepath.Join(orgBDir, "지식 항목")
	if err := os.MkdirAll(itemsBDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgB := `version: 1
project: org-b
sources:
  - {name: handbook, type: folder, path: "원본 문서"}
kinds: {story: US, spec: SPEC}
ids: "{kind}_{feature}_{num:04}"
links:
  implements: {from: [spec], to: [story]}
templates: templates/b
output: knowledge_out/
`
	if err := os.WriteFile(cfgBPath, []byte(cfgB), 0o644); err != nil {
		t.Fatal(err)
	}
	shaB := strings.Repeat("b", 64)
	storyB := `---
id: US_AUTH_0001
kind: story
title: 로그인 제한
verification_status: verified
basis: fact
evidence:
  - {source: handbook, path: "인증 정책 문서.md", sha256: "` + shaB + `", loc: "L1-L3", quote: "5회 실패 시 잠금"}
links: []
---
사용자 스토리
`
	specB := `---
id: SPEC_AUTH_0001
kind: spec
title: 잠금 타이머 명세
verification_status: unverified_candidate
basis: hypothesis
evidence:
  - {source: handbook, path: "인증 정책 문서.md", sha256: "` + shaB + `", loc: "L1-L3", quote: "5회 실패"}
links:
  - {type: implements, to: US_AUTH_0001}
---
명세 본문
`
	if err := os.WriteFile(filepath.Join(itemsBDir, "US_AUTH_0001.md"), []byte(storyB), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(itemsBDir, "SPEC_AUTH_0001.md"), []byte(specB), 0o644); err != nil {
		t.Fatal(err)
	}

	docsB := []model.Document{
		{
			Ref:    model.SourceRef{Source: "handbook", Path: "인증 정책 문서.md", SHA256: shaB},
			Status: "ok",
			Blocks: []model.Block{
				{Loc: "L1-L3", Kind: "paragraph", Text: "로그인 5회 실패 시 잠금 처리한다."},
			},
		},
	}

	resB := Run(Options{
		ConfigPath: cfgBPath,
		ItemsDir:   itemsBDir,
		Docs:       docsB,
	})
	if !resB.OK() {
		t.Fatalf("Org B validation failed: %v", resB.Issues)
	}
}

func TestSymlinkRejected(t *testing.T) {
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.md")
	if err := os.WriteFile(realFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(dir, "REQ-PUMP-001.md")
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Skipf("symlink not supported in this environment: %v", err)
	}
	_, issues := LoadItemsDir(dir, nil)
	if !hasCode(issues, "item.symlink_rejected") {
		t.Fatalf("expected item.symlink_rejected, got: %v", issues)
	}
}

func TestSourceIgnoreMacros(t *testing.T) {
	parse := func(fields string) (*Config, []Issue) {
		data := `version: 1
project: sample
sources:
  - {name: src, type: folder, path: src, ` + fields + `}
kinds: {requirement: REQ}
ids: "{kind}-{num}"
links: {}
templates: templates
output: out
`
		return ParseConfig("kl.yaml", []byte(data), "/repo")
	}
	cfg, issues := parse("ignore_macros: [Q_DECLARE, _m2], format: code")
	if len(issues) != 0 || strings.Join(cfg.Sources[0].IgnoreMacros, ",") != "Q_DECLARE,_m2" {
		t.Fatal(cfg, issues)
	}
	for _, fields := range []string{
		"ignore_macros: []", "format: markdown, ignore_macros: [Q_DECLARE]",
		"format: code, ignore_macros: 'ABC'", "format: code, ignore_macros: [OK, '@file']",
		"format: code, ignore_macros: [true]", "format: code, ignore_macros: [null]",
		"format: code, ignore_macros: [{name: A}]", "format: code, ignore_macros: ['A(x)']",
		"format: code, ignore_macros: [A+B]", "format: code, ignore_macros: ['A,B']",
		"format: code, ignore_macros: [9ABC]", "format: code, ignore_macros: [한글]",
	} {
		if _, issues := parse(fields); !hasCode(issues, "config.invalid_source_field") {
			t.Errorf("%q: %v", fields, issues)
		}
	}
}

func TestTraceLinkMarkers(t *testing.T) {
	base := strings.Replace(taskBase, "links: {}", "links: {implements: {from: [code], to: [requirement]}, verifies: {from: [test_code], to: [requirement]}}", 1)
	parse := func(markers string) (*Config, []Issue) {
		return ParseConfig("kl.yaml", []byte("trace: {link_markers: "+markers+"}\n"+base), ".")
	}
	cfg, issues := parse(`{implements: "구현:"}`)
	if len(issues) > 0 || cfg.TraceMarkers()["implements"] != "구현:" || cfg.TraceMarkers()["verifies"] != "Verifies:" {
		t.Fatal(issues, cfg)
	}
	for _, value := range []string{
		"[]", "{unknown: x}", "{implements: true}", "{implements: []}", "{implements: '  '}",
		"{implements: x, verifies: ' x '}", "{implements: 'Verifies:'}", "{implements: x, implements: y}",
	} {
		if _, issues := parse(value); len(issues) == 0 {
			t.Errorf("accepted %s", value)
		}
	}
}
