package trace

import (
	"bytes"
	"fmt"
	"math/rand"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/korean"

	"kl/internal/model"
	"kl/internal/validate"
)

func fixture(t *testing.T) (*validate.Config, []*validate.Item, []model.Document) {
	t.Helper()
	cfg, issues := validate.LoadConfig("../../samples/a/kl.yaml")
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	cfg.Trace.Require = map[string]validate.RequireRule{
		"missing_implementation": {Kind: "requirement", Link: "implements", Features: []string{"PUMP"}},
	}
	hash := strings.Repeat("a", 64)
	source := model.SourceRef{Source: "docs", Path: "합성 문서.md", SHA256: hash}
	docs := []model.Document{
		{Ref: source, Status: "ok", Blocks: []model.Block{{Loc: "a", Text: "정지"}, {Loc: "b", Text: "버튼"}, {Loc: "c", Text: "설계 REQ-PUMP-001"}}},
		{Ref: model.SourceRef{Source: "code", Path: "pump.cpp", SHA256: hash}, Status: "partial", Blocks: []model.Block{
			{Kind: "code_other", Loc: "L1-L1", Text: "// REQ-PUMP-888"},
			{Kind: "code_function", Loc: "L2-L3", Text: "// REQ-PUMP-001 REQ-PUMP-001\nvoid a() {}", Headings: []string{"a()"}},
			{Kind: "code_type", Loc: "L4-L5", Text: "// REQ-PUMP-999\nstruct B {};", Headings: []string{"B"}},
			{Kind: "code_comment", Loc: "L6-L6", Text: "// REQ-PUMP-0030 XREQ-PUMP-001"},
		}},
		{Ref: model.SourceRef{Source: "code", Path: `하위 폴더\pump_test.cpp`, SHA256: hash}, Status: "ok", Blocks: []model.Block{
			{Kind: "code_function", Loc: "L1-L2", Text: "// REQ-PUMP-001\nvoid test() {}", Headings: []string{"test()"}},
			{Kind: "code_function", Loc: "L3-L3", Text: "void other() {}", Headings: []string{"other()"}},
		}},
	}
	cfg.Trace.TestPaths = []string{"하위 폴더/*_test.*"}
	newItem := func(id, kind, loc, quote string) *validate.Item {
		return &validate.Item{File: id + ".md", ID: id, Kind: kind, Title: "합성", VerificationStatus: "verified", Basis: "fact", Evidence: []validate.Evidence{{Source: "docs", Path: source.Path, SHA256: hash, Loc: loc, Quote: quote}}}
	}
	items := []*validate.Item{newItem("REQ-PUMP-001", "requirement", "a", "정지"), newItem("REQ-PUMP-002", "requirement", "b", "버튼"), newItem("DES-PUMP-001", "design", "c", "설계")}
	items[2].Body = "REQ-PUMP-002 DES-PUMP-001"
	return cfg, items, docs
}

func evaluate(t *testing.T, cfg *validate.Config, items []*validate.Item, docs []model.Document, ds ...Decision) Result {
	t.Helper()
	r, err := Evaluate(cfg, items, docs, nil, ds)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRules(t *testing.T) {
	cfg, items, docs := fixture(t)
	r, err := Rules(cfg, items, docs)
	if err != nil || len(r.Skipped) != 0 || len(r.Questions) != 0 || len(r.Warnings) != 2 || r.Counts["satisfies"] != 0 || r.Counts["implements"] != 1 || r.Counts["verifies"] != 1 || r.Counts["broken_reference"] != 2 || r.Counts["unsupported_code"] != 2 || r.Counts["missing_implementation"] != 2 || len(r.Unmatched) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	for _, c := range slices.Concat(r.Links, r.Mismatches) {
		if !candidateID.MatchString(c.ID) || CandidateSHA256(c) != c.CandidateSHA256 || c.VerificationStatus != "unverified_candidate" || len(c.Evidence) == 0 {
			t.Error(c)
		}
		if issues := validate.ValidateAgainstDocuments([]*validate.Item{{Evidence: c.Evidence}}, docs); len(issues) > 0 {
			t.Fatal(issues)
		}
		switch c.Origin {
		case "rule:R1":
			if c.Basis != "hypothesis" || len(c.Evidence) != 2 || !strings.HasPrefix(c.ID, "LNK-") {
				t.Error(c)
			}
		case "rule:R3":
			if c.Basis != "fact" || c.MissingID != "REQ-PUMP-999" && c.MissingID != "REQ-PUMP-888" {
				t.Error(c)
			}
		case "rule:R7":
			want := "none"
			if c.Ends[0].Item == "REQ-PUMP-001" || strings.HasSuffix(c.Ends[0].Symbol, "#a()") {
				want = "candidate"
			}
			if c.Basis != "hypothesis" || c.Coverage != want {
				t.Error(c)
			}
		default:
			t.Error(c)
		}
	}
	cfg.Links["also"] = cfg.Links["implements"]
	r = evaluate(t, cfg, items, docs)
	if len(r.Questions) != 1 || !slices.Equal(r.Questions[0].Choices, []string{"also", "implements"}) || r.Counts["implements"] != 0 || r.Counts["missing_implementation"] != 2 {
		t.Fatal(r.Counts, r.Questions)
	}
	delete(cfg.Links, "also")
	docs[1].Blocks[3].Text = "// REQ-PUMP-002"
	r = evaluate(t, cfg, items, docs)
	if r.Counts["implements"] != 1 || r.Counts["unsupported_code"] != 2 || len(r.Mentions) != 7 {
		t.Fatal(r.Counts)
	}
}

func TestPreflightAndNoCode(t *testing.T) {
	cfg, items, docs := fixture(t)
	r := evaluate(t, cfg, items, docs[:1])
	if !slices.Equal(r.NotEvaluated, []string{"missing_implementation", "unsupported_code"}) || len(r.Mismatches) > 0 {
		t.Fatal(r)
	}
	items[0].Evidence[0].SHA256 = strings.Repeat("b", 64)
	items[1].Evidence[0].Quote = "위조"
	r = evaluate(t, cfg, items, docs)
	if len(r.Skipped) != 2 || len(r.Links) != 0 || r.Counts["missing_implementation"] != 0 {
		t.Fatal(r)
	}
}

func TestReviewAndChangedEvidence(t *testing.T) {
	cfg, items, docs := fixture(t)
	r := evaluate(t, cfg, items, docs)
	c := r.Links[slices.IndexFunc(r.Links, func(c Candidate) bool { return c.Type == "implements" })]
	d := Decision{ID: c.ID, Decision: "reject", By: "확인자", Date: "2026-12-30", CandidateSHA256: c.CandidateSHA256}
	r = evaluate(t, cfg, items, docs, d)
	if len(r.Rejected) != 1 || r.Counts["implements"] != 0 || r.Counts["missing_implementation"] != 2 || r.Counts["unsupported_code"] != 2 {
		t.Fatal(r.Counts)
	}
	d.Decision = "accept"
	r = evaluate(t, cfg, items, docs, d)
	if len(r.Accepted) != 1 || r.Counts["missing_implementation"] != 1 || r.Counts["unsupported_code"] != 1 {
		t.Fatal(r.Counts)
	}
	docs[1].Ref.SHA256 = strings.Repeat("c", 64)
	r = evaluate(t, cfg, items, docs, d)
	for _, v := range r.Mismatches {
		if v.Origin == "rule:R7" && (v.Ends[0] == c.Ends[0] || v.Ends[0] == c.Ends[1]) {
			if v.Coverage != "candidate" || v.CandidateSHA256 != CandidateSHA256(v) {
				t.Fatal(v)
			}
		}
	}
	changed := r.Links[slices.IndexFunc(r.Links, func(v Candidate) bool { return v.ID == c.ID })]
	if changed.CandidateSHA256 == c.CandidateSHA256 || len(r.Recheck) != 1 || r.Counts["missing_implementation"] != 2 || r.Counts["unsupported_code"] != 2 {
		t.Fatal(r.Counts)
	}
}

func TestDecisionFormat(t *testing.T) {
	row := fmt.Sprintf("- {id: LNK-012345abcdef, decision: accept, date: 2026-12-30, by: reviewer, candidate_sha256: %s}\n", strings.Repeat("a", 64))
	if ds, err := ParseDecisions([]byte(row)); err != nil || len(ds) != 1 {
		t.Fatal(ds, err)
	}
	for _, s := range []string{
		"", "null", "- {}", "---\n[]\n---\n[]", row + row,
		strings.Replace(row, "by:", "x:", 1),
		strings.Replace(row, "by:", "reason: 1, by:", 1),
		strings.Replace(row, "by:", "reason: a, reason: b, by:", 1),
		strings.Replace(row, "by:", "reason:", 1),
		strings.Replace(row, "by:", "by: one, by:", 1),
		strings.Replace(row, "by:", "by: true, extra:", 1),
		strings.Replace(row, "reviewer", "false", 1),
		strings.Replace(row, "reviewer", "'  '", 1),
		strings.Replace(row, "accept", "approved", 1),
		strings.Replace(row, "2026-12-30", "2026-02-30", 1),
		strings.Replace(row, "LNK", "BAD", 1),
		strings.Replace(row, "aaaa", "xyz", 1),
	} {
		if _, err := ParseDecisions([]byte(s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestDeterministicAndMasked(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[1].Blocks = append(docs[1].Blocks, model.Block{Loc: "L7-L7", Kind: "code_const", Text: "password=NeverPublish"}, model.Block{Loc: "L8-L8", Kind: "code_macro", Text: "#define ID 사번-123456"})
	items[2].Body += strings.Repeat(" 자료", 100000) + " REQ-PUMP-456"
	cfg.Links["alt"] = cfg.Links["satisfies"]
	rng := rand.New(rand.NewSource(195))
	var first map[string][]byte
	for i := 0; i < 6; i++ {
		rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		rng.Shuffle(len(docs), func(i, j int) { docs[i], docs[j] = docs[j], docs[i] })
		for _, d := range docs {
			rng.Shuffle(len(d.Blocks), func(i, j int) { d.Blocks[i], d.Blocks[j] = d.Blocks[j], d.Blocks[i] })
		}
		r := evaluate(t, cfg, items, docs)
		if len(r.Skipped) == 0 || r.Counts["broken_reference"] != 2 {
			t.Fatal(r)
		}
		files, err := r.Files()
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			if bytes.Contains(data, []byte("NeverPublish")) || bytes.Contains(data, []byte("123456")) {
				t.Fatal(name)
			}
		}
		if i == 0 {
			first = files
		} else if !reflect.DeepEqual(first, files) {
			t.Fatal("unstable output")
		}
	}
}

func TestNoNet(t *testing.T) {
	cmd := exec.Command("go", "list", "-mod=vendor", "-deps", ".")
	cmd.Env = append(cmd.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local")
	out, err := cmd.CombinedOutput()
	if err != nil || slices.Contains(strings.Fields(string(out)), "net") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestFunctionPrefix(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.LinkMarkers = nil
	items[0].ID = "REQ-PUMP-007"
	items[0].File = items[0].ID + ".md"
	items = items[:1]
	docs = docs[:2]
	docs[0].Blocks = docs[0].Blocks[:1]
	docs[1].Blocks = docs[1].Blocks[1:2]
	for _, tc := range []struct{ prefix, basis string }{
		{"// Implements: REQ-PUMP-007", "fact"},
		{"// Implements: REQ-PUMP-007.", "fact"},
		{"//Implements:REQ-PUMP-007", "fact"},
		{"/* Implements: REQ-PUMP-007*/", "fact"},
		{"//REQ-PUMP-007", "hypothesis"},
		{"// Implements: (__REQ-PUMP-007__).", "fact"},
		{"// Implements: “_REQ-PUMP-007_”!", "fact"},
		{"// _REQ-PUMP-007_", "hypothesis"},
		{"   ///   Implements: REQ-PUMP-007 (주석)", "fact"},
		{"/* Implements: REQ-PUMP-007 */", "fact"},
		{"/**\n * Implements: REQ-PUMP-007\n */", "fact"},
		{"// REQ-PUMP-007", "hypothesis"},
		{"// REQ-PUMP-007/008", "hypothesis"},
		{"// Verifies: REQ-PUMP-007", ""},
		{"// 참고 Implements: REQ-PUMP-007", ""},
		{"// Implements: 대상 REQ-PUMP-007", ""},
		{"// Implements: REQ-PUMP-007\n", ""},
		{"// TODO: REQ-PUMP-007 is NOT implemented", ""},
		{"// REQ-PUMP-007 is NOT implemented", ""},
		{"// \"Implements: REQ-PUMP-007\"", ""},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			docs[1].Blocks[0].Text = tc.prefix + "\nvoid a() {}"
			r := evaluate(t, cfg, items, docs)
			if len(r.Mentions) != 1 || !r.Mentions[0].ValidItem || r.Mentions[0].ID != items[0].ID {
				t.Fatal(r)
			}
			if tc.basis == "" {
				if len(r.Links) != 0 {
					t.Fatal(r)
				}
			} else if len(r.Links) != 1 || r.Links[0].Type != "implements" || r.Links[0].Origin != "rule:R1" || r.Links[0].Basis != tc.basis {
				t.Fatal(r)
			}
			if tc.basis == "fact" {
				if !r.Mentions[0].HasLinkMarker || r.Findings() {
					t.Fatal(r)
				}
				return
			}
			if r.Counts["missing_implementation"] != 1 || r.Counts["unsupported_code"] != 1 {
				t.Fatal(r)
			}
			for _, c := range r.Mismatches {
				if tc.basis == "hypothesis" {
					if c.Coverage != "candidate" || !strings.Contains(c.Reason, "후보 있음, 확인 필요") {
						t.Fatal(c)
					}
				} else if c.Coverage != "none" {
					t.Fatal(c)
				}
			}
		})
	}
}

func TestOnlyMentions(t *testing.T) {
	cfg, items, docs := fixture(t)
	items[0].ID = "REQ-PUMP-003"
	items[0].File = items[0].ID + ".md"
	docs[0].Blocks = docs[0].Blocks[:2]
	docs[1].Blocks = []model.Block{
		{Kind: "code_comment", Loc: "L1-L1", Text: "// Implements: REQ-PUMP-002"},
		{Kind: "code_function", Loc: "L3-L10", Text: `void a() {
 // TODO: REQ-PUMP-002
 // Implements: REQ-PUMP-002
 puts("REQ-PUMP-003");
 auto c='REQ-PUMP-003';
 auto s=R"tag(
// Implements: REQ-PUMP-003
 )tag"; }`},
		{Kind: "code_other", Loc: "L11-L11", Text: "// REQ-PUMP-999"},
		{Kind: "code_macro", Loc: "L12-L12", Text: "// Implements: REQ-PUMP-003"},
	}
	r := evaluate(t, cfg, items[:2], docs[:2])
	if len(r.Mentions) != 8 || len(r.Links) != 0 || r.Counts["missing_implementation"] != 2 || r.Counts["broken_reference"] != 1 {
		t.Fatal(r)
	}
	for _, c := range r.Mismatches {
		if c.Origin == "rule:R7" && c.Coverage != "none" {
			t.Fatal(c)
		}
	}
}

func TestOnlySourceBlocks(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.Require = map[string]validate.RequireRule{"missing_design": {Kind: "requirement", Link: "satisfies"}}
	items[1].ID = "REQ-PUMP-004"
	items[1].File = items[1].ID + ".md"
	items[2].Body = "근거 없는 REQ-PUMP-004"
	docs = docs[:1]
	docs[0].Blocks[2].Text = "설계"
	r := evaluate(t, cfg, items, docs)
	if !slices.Equal(r.Warnings, []Warning{{"body_only_reference", items[2].ID, "REQ-PUMP-004"}}) || len(r.Mentions)+len(r.Links) != 0 || r.Counts["missing_design"] != 2 {
		t.Fatal(r)
	}
	items[2].Body += " REQ-PUMP-777 SRS-400"
	docs[0].Blocks = append(docs[0].Blocks,
		model.Block{Loc: "p", Text: "미인용 REQ-PUMP-999"},
		model.Block{Loc: "table", Text: "| REQ-PUMP-001 | SRS-100 | REQ-PUMP-888 |\n| SRS-200 |"},
		model.Block{Loc: "secret", Text: "password=REQ-PUMP-666"},
	)
	r = evaluate(t, cfg, items, docs)
	if len(r.Warnings) != 3 || len(r.OrgRefs) != 0 || len(r.Links) != 0 || len(r.Mentions) != 5 || len(r.TableRows) != 2 || !slices.Equal(r.TableRows[0].RowIDs, []string{"REQ-PUMP-001", "SRS-100", "REQ-PUMP-888"}) {
		t.Fatal(r)
	}
	var broken []string
	for _, c := range r.Mismatches {
		if c.Type == "broken_reference" {
			broken = append(broken, c.MissingID)
		}
	}
	slices.Sort(broken)
	if !slices.Equal(broken, []string{"REQ-PUMP-888", "REQ-PUMP-999"}) {
		t.Fatal(r)
	}
}

func TestCellRowsAndOrgRefs(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.Require = map[string]validate.RequireRule{"missing_design": {Kind: "requirement", Link: "satisfies"}, "unsupported_design": {Kind: "design", Link: "satisfies"}}
	cfg.Trace.RefPatterns = []string{"SRS-[0-9]+", "LEGACY-[A-Z]+-[0-9]+", "SRS-100", "REQ-PUMP-[0-9]+"}
	items[2].Body = "SRS-100 LEGACY-A-7"
	docs = docs[:1]
	docs[0].Blocks[0].Text += " SRS-100 LEGACY-A-7"
	docs[0].Blocks[1].Text += " LEGACY-B-8"
	docs[0].Blocks[2].Text += " SRS-100 LEGACY-A-7"
	for _, pair := range [][2]string{
		{"body/tbl[1]/r[2]/c[1]", "body/tbl[1]/r[2]/c[2]"},
		{"sheet[합성]/A1", "sheet[합성]/C1"},
		{"body/table[1]/tr[1]/td[1]", "body/table[1]/tr[1]/td[2]"},
		{"L17-L17/c[1]", "L17-L17/c[2]"},
	} {
		docs[0].Blocks = append(docs[0].Blocks, model.Block{Kind: "table_cell", Loc: pair[0], Text: "REQ-PUMP-001"}, model.Block{Kind: "table_cell", Loc: pair[1], Text: "SRS-100"})
	}
	r := evaluate(t, cfg, items, docs)
	if len(r.Warnings) != 0 || len(r.OrgRefs) != 5 || len(r.TableRows) != 4 || len(r.Links) != 1 || r.Counts["broken_reference"] != 0 {
		t.Fatal(r)
	}
	for _, row := range r.TableRows {
		if !slices.Equal(row.RowIDs, []string{"REQ-PUMP-001", "SRS-100"}) {
			t.Fatal(row)
		}
	}
	c := r.Links[0]
	if c.Origin != "rule:R2" || c.Type != "satisfies" || c.Basis != "hypothesis" || c.Ends[0].Item != items[2].ID || c.Ends[1].Item != items[0].ID || len(c.Evidence) != 2 || c.Evidence[0].Quote != c.Evidence[1].Quote {
		t.Fatal(c)
	}
	if issues := validate.ValidateAgainstDocuments([]*validate.Item{{Evidence: c.Evidence}}, docs); len(issues) > 0 {
		t.Fatal(issues)
	}
	if len(r.Mismatches) != 3 {
		t.Fatal(r)
	}
	for _, m := range r.Mismatches {
		if (m.Coverage == "candidate") != (m.Ends[0].Item != items[1].ID) {
			t.Fatal(m)
		}
	}
	docs[0].Blocks[0].Text += " LEGACY-B-8"
	r = evaluate(t, cfg, items, docs)
	if len(r.Groups) != 1 || r.Groups[0].Origin != "rule:R2" || r.Groups[0].Basis != "hypothesis" || len(r.Links) != 1 {
		t.Fatal(r)
	}
}

func TestWaivedReopensOnChange(t *testing.T) {
	cfg, items, docs := fixture(t)
	items = items[:1]
	docs = docs[:2]
	docs[1].Blocks = docs[1].Blocks[1:2]
	items[0].Evidence = append(items[0].Evidence, validate.Evidence{Source: "docs", Path: docs[0].Ref.Path, SHA256: docs[0].Ref.SHA256, Loc: "b", Quote: "버튼"})
	r := evaluate(t, cfg, items, docs)
	var ds []Decision
	for _, c := range r.Mismatches {
		ds = append(ds, Decision{ID: c.ID, Decision: "reject", By: "검토", Date: "2026-12-30", Reason: "정비 전용", CandidateSHA256: c.CandidateSHA256})
	}
	r = evaluate(t, cfg, items, docs, ds...)
	if r.Findings() || len(r.Waived) != 2 || r.Counts["mismatches"] != 0 || r.Waived[0].Reason != "정비 전용" {
		t.Fatal(r)
	}
	check := func() {
		t.Helper()
		r := evaluate(t, cfg, items, docs, ds...)
		if !r.Findings() || len(r.Recheck) != 2 || len(r.Waived) != 0 || len(r.Mismatches) != 2 {
			t.Fatal(r)
		}
	}
	docs[0].Blocks[1].Text += " 변경"
	check()
	docs[0].Blocks[1].Text = "버튼"
	text := docs[1].Blocks[0].Text
	docs[1].Blocks[0].Text = strings.Replace(text, "{}", "{ return; }", 1)
	check()
	docs[1].Blocks[0].Text = text
	docs[1].Ref.SHA256 = strings.Repeat("d", 64)
	check()
	docs[1].Ref.SHA256 = strings.Repeat("a", 64)
	ds = append(ds, Decision{ID: r.Links[0].ID, Decision: "reject", By: "검토", Date: "2026-12-30", CandidateSHA256: r.Links[0].CandidateSHA256})
	check()
}

func TestRowDoesNotExtendCitation(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.Require = map[string]validate.RequireRule{"missing_design": {Kind: "requirement", Link: "satisfies"}}
	docs = docs[:1]
	items = []*validate.Item{items[0], items[2]}
	items[1].Body = "SRS-100 REQ-PUMP-001"
	items[1].Evidence[0].Loc = "L8-L8/c[2]"
	docs[0].Blocks = []model.Block{
		{Loc: "a", Text: "정지 SRS-100"},
		{Kind: "table_cell", Loc: "L8-L8/c[1]", Text: "REQ-PUMP-001 SRS-100"},
		{Kind: "table_cell", Loc: "L8-L8/c[2]", Text: "설계"},
	}
	r := evaluate(t, cfg, items, docs)
	if len(r.Warnings) != 2 || len(r.OrgRefs) != 1 || len(r.Links) != 0 || len(r.TableRows) != 1 || len(r.Mismatches) != 1 || r.Mismatches[0].Coverage != "none" {
		t.Fatal(r)
	}
	docs[0].Blocks[2].Text += " SRS-100"
	r = evaluate(t, cfg, items, docs)
	if len(r.Warnings) != 1 || len(r.OrgRefs) != 2 || len(r.Links) != 1 || r.Links[0].Basis != "hypothesis" || r.Mismatches[0].Coverage != "candidate" {
		t.Fatal(r)
	}
}

func TestEmphasizedReferences(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[0].Blocks = []model.Block{
		{Loc: "a", Text: "정지 (_REQ-PUMP-999_), “__REQ-PUMP-998__”! _SRS-100_."},
		{Loc: "b", Text: "|_SRS-100_|__REQ-PUMP-001__|my_SRS-100|"},
	}
	r := evaluate(t, cfg, items[:1], docs[:1])
	if len(r.Mentions) != 5 || len(r.OrgRefs) != 1 || r.OrgRefs[0].OrgID != "SRS-100" || r.OrgRefs[0].Item != items[0].ID ||
		len(r.TableRows) != 1 || !slices.Equal(r.TableRows[0].RowIDs, []string{"SRS-100", "REQ-PUMP-001"}) ||
		len(r.SimilarIDs) != 1 || r.SimilarIDs[0].Token != "my_SRS-100" || len(r.Links) != 0 {
		t.Fatal(r)
	}
	var missing []string
	for _, c := range r.Mismatches {
		if c.Type != "broken_reference" || c.Basis != "fact" || c.Evidence[0].Quote != c.MissingID {
			t.Fatal(c)
		}
		missing = append(missing, c.MissingID)
	}
	slices.Sort(missing)
	if !slices.Equal(missing, []string{"REQ-PUMP-998", "REQ-PUMP-999"}) {
		t.Fatal(missing)
	}
}

func TestSimilarIDsInSources(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.RefPatterns = []string{"SRS-[0-9]{3,}", "SRS-100", "REQ-PUMP-[0-9]{3}"}
	docs[0].Blocks = []model.Block{
		{Loc: "a", Text: "정지 REQ-PUMP-997_v2, spec_REQ-PUMP-996. SRS-100_v2!"},
		{Loc: "b", Text: "|버튼|my_SRS-100|_REQ-PUMP-002|REQ-PUMP-001__|"},
	}
	docs[1].Blocks = []model.Block{
		{Loc: "L1-L1", Kind: "code_other", Text: `puts("err_REQ-PUMP-995");`},
		{Loc: "L2-L2", Kind: "code_comment", Text: "// see REQ-PUMP-994_old"},
	}
	r := evaluate(t, cfg, items[:2], docs[:2])
	if len(r.Mentions) != 2 || len(r.TableRows) != 1 || !slices.Equal(r.TableRows[0].RowIDs, []string{"REQ-PUMP-002", "REQ-PUMP-001"}) ||
		len(r.OrgRefs)+len(r.Groups)+len(r.Links)+r.Counts["broken_reference"] != 0 {
		t.Fatal(r)
	}
	var got []string
	for _, id := range r.SimilarIDs {
		if id.Quote != id.Token || len(validate.ValidateAgainstDocuments([]*validate.Item{{Evidence: []validate.Evidence{id.Evidence}}}, docs[:2])) != 0 {
			t.Fatal(id)
		}
		got = append(got, id.Token)
	}
	want := []string{"err_REQ-PUMP-995", "REQ-PUMP-994_old", "REQ-PUMP-997_v2", "spec_REQ-PUMP-996", "SRS-100_v2", "my_SRS-100"}
	if !slices.Equal(got, want) || r.Counts["similar_ids"] != len(want) {
		t.Fatal(got)
	}
}

func TestSimilarIDsAfterMarker(t *testing.T) {
	cfg, items, docs := fixture(t)
	items[2].Kind, items[2].ID, items[2].File = "requirement", "REQ-PUMP-003", "REQ-PUMP-003.md"
	docs[0].Blocks[2].Text = "설계"
	docs[1].Blocks = nil
	tokens := []string{"REQ-PUMP-001-draft", "REQ-PUMP-002.1", "REQ-PUMP-003~005"}
	for i, token := range tokens {
		docs[1].Blocks = append(docs[1].Blocks, model.Block{Kind: "code_function", Loc: fmt.Sprintf("L%d-L%d", 2*i+1, 2*i+2),
			Text: fmt.Sprintf("// Implements: %s\nvoid f%d() {}", token, i)})
	}
	r := evaluate(t, cfg, items, docs[:2])
	if len(r.SimilarIDs) != 3 || len(r.Mentions)+len(r.Links)+r.Counts["broken_reference"] != 0 || r.Counts["missing_implementation"] != 3 {
		t.Fatal(r)
	}
	for i, token := range tokens {
		if r.SimilarIDs[i].Token != token {
			t.Fatal(r.SimilarIDs)
		}
	}
	for _, c := range r.Mismatches {
		if c.Coverage != "none" {
			t.Fatal(c)
		}
	}
}

func TestSimilarIDSeparators(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[0].Blocks = docs[0].Blocks[:1]
	docs[1].Blocks = docs[1].Blocks[1:2]
	const prefix = "// Implements: REQ-PUMP-001"
	for _, suffix := range []string{
		"∼005", "～005", "〜005", "–005", "‐005", "‑draft", "＿v2", "．1", "CP949",
		"A", "0", "-draft", "_v2", ".1", "~005",
	} {
		t.Run(suffix, func(t *testing.T) {
			line := prefix + suffix
			if suffix == "CP949" {
				decoded, err := korean.EUCKR.NewDecoder().String(prefix + "\xa1\xad005")
				if err != nil || decoded != prefix+"∼005" {
					t.Fatalf("CP949: %q, %v", decoded, err)
				}
				line = decoded
			}
			docs[1].Blocks[0].Text = line + "\nvoid a() {}"
			r := evaluate(t, cfg, items[:1], docs[:2])
			want := strings.TrimPrefix(line, "// Implements: ")
			if len(r.SimilarIDs) != 1 || r.SimilarIDs[0].Token != want || r.SimilarIDs[0].Quote != want ||
				len(r.Links)+len(r.Mentions)+r.Counts["broken_reference"] != 0 ||
				r.Counts["missing_implementation"] != 1 || r.Counts["unsupported_code"] != 1 {
				t.Fatalf("want only similar ID %q and both gaps: %v, %v", want, r.SimilarIDs, r.Counts)
			}
		})
	}
}

func TestSimilarOrgIDBoundaries(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[0].Blocks = []model.Block{{Loc: "a", Text: "정지 SRS-100_v2, my_SRS-101 SRS-100.1 SRS-100-draft SRS-100~102 XSRS-100 SRS-100A 그리고 SRS-102을. _SRS-103_"}}
	for _, pattern := range []string{`\bSRS-[0-9]{3,}\b`, `^SRS-[0-9]{3,}$`, `^(?:\bSRS-[0-9]{3,}\b)$`} {
		t.Run(pattern, func(t *testing.T) {
			cfg.Trace.RefPatterns = []string{pattern}
			r := evaluate(t, cfg, items[:1], docs[:1])
			var got []string
			for _, id := range r.SimilarIDs {
				got = append(got, id.Token)
			}
			if !slices.Equal(got, []string{"SRS-100_v2", "my_SRS-101", "SRS-100.1", "SRS-100-draft", "SRS-100~102", "XSRS-100", "SRS-100A"}) ||
				len(r.Mentions) != 2 || r.Mentions[0].ID != "SRS-102" || r.Mentions[1].ID != "SRS-103" ||
				len(r.OrgRefs) != 2 || r.OrgRefs[0].OrgID != "SRS-102" || r.OrgRefs[1].OrgID != "SRS-103" || len(r.Links)+r.Counts["broken_reference"] != 0 {
				t.Fatal(got, r.Mentions, r.OrgRefs, r.Counts)
			}
		})
	}
}

func TestNestedTestPaths(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[0].Blocks = docs[0].Blocks[:1]
	docs[1].Blocks = []model.Block{{Kind: "code_function", Loc: "L1-L2", Text: "// Verifies: REQ-PUMP-001\nvoid test() {}"}}
	cfg.Trace.CodeFeatures = map[string][]string{"PUMP": {"p*"}}
	for _, file := range []string{"src/sub/deep/p_test.cpp", `src\하위 폴더\deep\p_test.cpp`} {
		docs[1].Ref.Path = file
		cfg.Trace.TestPaths = []string{"*_test.*"}
		r := evaluate(t, cfg, items[:1], docs[:2])
		if len(r.Unmatched) != 1 || len(r.Links) != 1 || r.Links[0].Type != "verifies" || r.Links[0].Basis != "fact" || r.Counts["unsupported_code"] != 0 {
			t.Fatal(r)
		}
		cfg.Trace.TestPaths = []string{"src/*_test.*"}
		r = evaluate(t, cfg, items[:1], docs[:2])
		if len(r.Links) != 0 || r.Counts["unsupported_code"] != 1 {
			t.Fatal(r)
		}
	}
}

func TestConfiguredIDTokenPrecedence(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.RefPatterns = []string{"SRS-[0-9]+", "SRS-[0-9]+(-A)?", "OLD#[0-9]+", "^ABC-[0-9]+$", "REQ-PUMP-[0-9]+"}
	docs[0].Blocks = []model.Block{{Loc: "a", Text: "정지 (__SRS-100-A__), OLD#12; _ABC-345_? REQ-PUMP-001! OLD#12_v2"}}
	r := evaluate(t, cfg, items[:1], docs[:1])
	if len(r.Mentions) != 4 || len(r.OrgRefs) != 3 || !r.Mentions[3].ValidItem || len(r.SimilarIDs) != 1 || r.SimilarIDs[0].Token != "OLD#12_v2" {
		t.Fatal(r)
	}
	for i, id := range []string{"SRS-100-A", "OLD#12", "ABC-345", "REQ-PUMP-001"} {
		if r.Mentions[i].ID != id {
			t.Fatal(r.Mentions)
		}
	}
}

func TestNormalIDBoundaries(t *testing.T) {
	cfg, items, docs := fixture(t)
	cfg.Trace.RefPatterns = []string{`^\bSRS-[0-9]{3}\b$`}
	for _, tc := range []struct{ text, ids string }{
		{"REQ-PUMP-999: 설명", "REQ-PUMP-999"},
		{"**REQ-PUMP-999**", "REQ-PUMP-999"},
		{"REQ-PUMP-999…", "REQ-PUMP-999"},
		{"REQ-PUMP-999—설명", "REQ-PUMP-999"},
		{"REQ-PUMP-999를 참조", "REQ-PUMP-999"},
		{"요구REQ-PUMP-999의 설명", "REQ-PUMP-999"},
		{"_REQ-PUMP-999_", "REQ-PUMP-999"},
		{"__REQ-PUMP-998__", "REQ-PUMP-998"},
		{"REQ-PUMP-999/REQ-PUMP-998", "REQ-PUMP-999 REQ-PUMP-998"},
		{"SRS-100:", "SRS-100"},
		{"SRS-100을", "SRS-100"},
		{"_SRS-100_", "SRS-100"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			docs[0].Blocks = []model.Block{{Loc: "a", Text: "정지 " + tc.text}}
			r := evaluate(t, cfg, items[:1], docs[:1])
			want := strings.Fields(tc.ids)
			if len(r.Mentions) != len(want) || len(r.SimilarIDs)+len(r.AbbreviatedIDs)+len(r.Links)+len(r.Skipped) != 0 {
				t.Fatal(r)
			}
			for i, id := range want {
				m := r.Mentions[i]
				if m.ID != id || m.Quote != id {
					t.Fatal(m)
				}
				if id == "SRS-100" {
					if m.IDType != "org_id" || len(r.OrgRefs) != 1 || r.OrgRefs[0].OrgID != id || len(r.Mismatches) != 0 {
						t.Fatal(r)
					}
				} else if m.IDType != "kind_id" || len(r.OrgRefs) != 0 || !slices.ContainsFunc(r.Mismatches, func(c Candidate) bool {
					return c.Type == "broken_reference" && c.MissingID == id && c.Basis == "fact"
				}) {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestMarkerIDBoundaries(t *testing.T) {
	cfg, items, docs := fixture(t)
	docs[0].Blocks = docs[0].Blocks[:1]
	for _, target := range []string{
		"REQ-PUMP-001: 정지", "**REQ-PUMP-001**", "REQ-PUMP-001/002",
		"REQ-PUMP-001/draft", "REQ-PUMP-001:2", "REQ-PUMP-001@v2", "REQ-PUMP-001=old",
		"REQ-PUMP-001#2", "REQ-PUMP-001+1", "REQ-PUMP-001·002",
	} {
		t.Run(target, func(t *testing.T) {
			line := "// Implements: " + target
			docs[1].Blocks = []model.Block{{Kind: "code_function", Loc: "L1-L2", Text: line + "\nvoid f() {}"}}
			r := evaluate(t, cfg, items[:1], docs[:2])
			wantAbbreviated := 0
			if target == "REQ-PUMP-001/002" {
				wantAbbreviated = 1
			}
			if len(r.Mentions) != 1 || !r.Mentions[0].HasLinkMarker || len(r.Links) != 1 ||
				r.Links[0].Basis != "fact" || r.Links[0].Evidence[0].Quote != line || len(r.SimilarIDs)+len(r.Mismatches) != 0 ||
				len(r.AbbreviatedIDs) != wantAbbreviated {
				t.Fatal(r)
			}
		})
	}
}

func TestAbbreviatedIDs(t *testing.T) {
	cfg, _, docs := fixture(t)
	cfg.IDs = "{kind}-{num:03}"
	cfg.Trace.RefPatterns = []string{`\bSRS-[0-9]{3}\b`, `^[0-9]{3}-SPEC$`}
	for _, tc := range []struct{ text, ids, numbers, quote string }{
		{"REQ-001/002", "REQ-001", "002", "REQ-001/002"},
		{"REQ-001,002", "REQ-001", "002", "REQ-001,002"},
		{"REQ-001|002", "REQ-001", "002", "REQ-001|002"},
		{"REQ-001/002/003", "REQ-001", "002 003", "REQ-001/002/003"},
		{"SRS-100/101", "SRS-100", "101", "SRS-100/101"},
		{"SRS-100/101,102|103", "SRS-100", "101 102 103", "SRS-100/101,102|103"},
		{"REQ-001/REQ-002", "REQ-001 REQ-002", "", ""},
		{"REQ-001/002-SPEC", "REQ-001 002-SPEC", "", ""},
		{"REQ-001/002/003-SPEC", "REQ-001 003-SPEC", "002", "REQ-001/002"},
		{"REQ-001/ 002", "REQ-001", "", ""},
		{"spec_REQ-001/002", "", "", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			docs[0].Blocks = []model.Block{{Loc: "a", Text: tc.text}}
			r := evaluate(t, cfg, nil, docs[:1])
			var ids, numbers []string
			for _, m := range r.Mentions {
				ids = append(ids, m.ID)
			}
			for _, a := range r.AbbreviatedIDs {
				numbers = append(numbers, a.Token)
				if a.Quote != tc.quote || len(validate.ValidateAgainstDocuments([]*validate.Item{{Evidence: []validate.Evidence{a.Evidence}}}, docs[:1])) != 0 {
					t.Fatal(a)
				}
			}
			if strings.Join(ids, " ") != tc.ids || strings.Join(numbers, " ") != tc.numbers ||
				r.Counts["abbreviated_ids"] != len(numbers) || r.Counts["broken_reference"] != strings.Count(tc.ids, "REQ-") {
				t.Fatal(r)
			}
		})
	}
}
