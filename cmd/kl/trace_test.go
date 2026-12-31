package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"kl/internal/model"
	"kl/internal/trace"
	"kl/internal/validate"
)

func TestTraceSampleA(t *testing.T) {
	before := snapshot(t, samples)
	cfg := filepath.Join(samples, "kl.yaml")
	out := t.TempDir()
	if rc, stdout, stderr := kl("read", "--config", cfg, "--out", out); rc != exitFindings {
		t.Fatalf("%d %s %s", rc, stdout, stderr)
	}
	docs := filepath.Join(out, "read")
	items := filepath.Join(samples, "expected/items")
	work := filepath.Join(out, "추적 결과")
	args := []string{"trace", "make", "--config", cfg, "--items", items, "--docs", docs, "--work", work}
	if rc, stdout, stderr := kl(args...); rc != exitFindings {
		t.Fatalf("%d %s %s", rc, stdout, stderr)
	}
	r := readJSON[trace.Result](t, filepath.Join(work, "report.json"))
	for key, want := range map[string]int{"links": 2, "implements": 1, "verifies": 1, "broken_reference": 1, "mentions": 3, "unsupported_code": 14, "missing_implementation": 9, "missing_design": 9, "missing_verification": 16, "unsupported_test": 2, "unsupported_design": 1, "mismatches": 52, "unmatched_code_features": 2} {
		if r.Counts[key] != want {
			t.Fatalf("%s: %v", key, r.Counts)
		}
	}
	loaded, issues := validate.LoadDocumentsDir(docs)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	for _, list := range [][]trace.Candidate{r.Links, r.Mismatches} {
		for _, c := range list {
			if c.Origin == "rule:R1" && c.Ends[1].Item != "REQ-PUMP-007" || c.Type == "broken_reference" && c.MissingID != "REQ-PUMP-999" {
				t.Error(c)
			}
			if v := validate.ValidateAgainstDocuments([]*validate.Item{{Evidence: c.Evidence}}, loaded); len(v) > 0 {
				t.Fatal(v)
			}
		}
	}
	compareTraceSample(t, r, work, loaded)
	saved := snapshot(t, work)
	args[1] = "check"
	if rc, _, stderr := kl(args...); rc != exitFindings || stderr != "" || snapshot(t, work) != saved {
		t.Fatal(rc, stderr)
	}
	if snapshot(t, samples) != before {
		t.Fatal("sample changed")
	}
}

func TestTraceCLI(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "kl.yaml")
	cfg := strings.Split(string(sample(t, "kl.yaml")), "trace:\n")[0] + "trace:\n  code_features: {PUMP: ['pump*']}\n  require:\n    missing_implementation: {kind: requirement, link: implements}\noutput: knowledge\ntemplates: templates\n"
	write(t, configFile, []byte(cfg))
	docs := filepath.Join(root, "읽기 결과")
	for _, file := range []string{"wiki/pump-overview.xhtml.json", "code/pump_controller.cpp.json"} {
		write(t, filepath.Join(docs, file), sample(t, "expected/read/"+file))
	}
	items := filepath.Join(root, "knowledge")
	name := "REQ-PUMP-007.md"
	write(t, filepath.Join(items, name), sample(t, "expected/items/"+name))
	// Keep just one function with an unmarked attached ID.
	file := filepath.Join(docs, "code/pump_controller.cpp.json")
	doc := readJSON[model.Document](t, file)
	doc.Blocks = doc.Blocks[2:3]
	writeJSON := func() {
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		write(t, file, data)
	}
	writeJSON()
	work := filepath.Join(root, "trace-out")
	invoke := func(action string, want int, extras ...string) {
		t.Helper()
		args := []string{"trace", action, "--config", configFile, "--docs", docs, "--work", work}
		if rc, out, stderr := kl(append(args, extras...)...); rc != want {
			t.Fatalf("want %d got %d: %s %s", want, rc, out, stderr)
		}
	}
	invoke("run", 2)
	invoke("make", 2, "--work", filepath.Join(items, "bad"))
	invoke("make", 2, "--work", filepath.Join(root, "src", "bad"))
	invoke("make", 3, "--docs", filepath.Join(root, "absent"))
	invoke("make", 1)
	invoke("check", 1)
	report := func() trace.Result { return readJSON[trace.Result](t, filepath.Join(work, "report.json")) }
	c := report().Links[0]
	decisions := filepath.Join(root, "trace-decisions.yaml")
	links := filepath.Join(work, "candidates", "links.yaml")
	decide := func(action, hash string, rc int) trace.Result {
		t.Helper()
		data := []byte(fmt.Sprintf("- {id: %s, decision: %s, by: reviewer, date: 2026-12-30, candidate_sha256: '%s'}\n", c.ID, action, hash))
		write(t, decisions, data)
		invoke("check", rc)
		if !bytes.Equal(data, must(t, decisions)) {
			t.Fatal("modified human decisions")
		}
		return report()
	}
	if r := decide("reject", c.CandidateSHA256, 1); len(r.Rejected) != 1 || r.Counts["missing_implementation"] != 1 || r.Counts["unsupported_code"] != 1 || strings.Contains(string(must(t, links)), c.ID) {
		t.Fatal(r)
	}
	if r := decide("accept", c.CandidateSHA256, 0); len(r.Accepted) != 1 || len(r.Mismatches) != 0 {
		t.Fatal(r)
	}
	if r := decide("accept", strings.Repeat("f", 64), 1); len(r.Recheck) != 1 || r.Counts["missing_implementation"] != 1 {
		t.Fatal(r)
	}
	decide("accept", c.CandidateSHA256, 0)
	original := doc.Ref.SHA256
	doc.Ref.SHA256 = strings.Repeat("b", 64)
	writeJSON()
	invoke("check", 1)
	if r := report(); len(r.Recheck) != 1 || r.Counts["missing_implementation"] != 1 || len(r.Skipped) == 0 {
		t.Fatal(r)
	}
	doc.Ref.SHA256 = original
	writeJSON()
	decide("wrong", c.CandidateSHA256, 2)
	write(t, decisions, []byte("[]\n"))
	invoke("make", 1, "--decisions", decisions)
	// Only the two open R7 findings remain. Preserve both human reasons
	// and reopen both when the related function body changes.
	var waivers []trace.Decision
	for _, mis := range report().Mismatches {
		waivers = append(waivers, trace.Decision{ID: mis.ID, Decision: "reject", By: "검토", Date: "2026-12-30", CandidateSHA256: mis.CandidateSHA256, Reason: "정비 전용"})
	}
	data, err := yaml.Marshal(waivers)
	if err != nil {
		t.Fatal(err)
	}
	write(t, decisions, data)
	invoke("check", 0)
	invoke("check", 0)
	if r := report(); r.Findings() || len(r.Waived) != 2 || r.Counts["mismatches"] != 0 || len(r.Rejected) != 2 {
		t.Fatal(r)
	}
	for _, name := range []string{"report.json", "report.md", "candidates/waived.yaml"} {
		if !strings.Contains(string(must(t, filepath.Join(work, name))), "정비 전용") {
			t.Fatal(name)
		}
	}
	if !bytes.Equal(must(t, decisions), data) {
		t.Fatal("modified human decisions")
	}
	unmarked := doc.Blocks[0].Text
	doc.Blocks[0].Text = strings.Replace(unmarked, "bar > 12", "bar > 13", 1)
	writeJSON()
	invoke("make", 1)
	if r := report(); len(r.Recheck) != 2 || len(r.Waived) != 0 || len(r.Mismatches) != 2 {
		t.Fatal(r)
	}
	write(t, decisions, []byte("[]\n"))
	write(t, configFile, []byte(strings.Replace(cfg, "trace:\n", "trace:\n  link_markers: {implements: '구현:'}\n", 1)))
	for _, marker := range []string{"Implements:", "구현:"} {
		doc.Blocks[0].Text = strings.Replace(unmarked, "// REQ", "// "+marker+" REQ", 1)
		writeJSON()
		if marker == "구현:" {
			invoke("make", 0)
			if r := report(); len(r.Links) != 1 || r.Links[0].Basis != "fact" || !r.Mentions[0].HasLinkMarker {
				t.Fatal(r)
			}
		} else {
			invoke("make", 1)
			if r := report(); len(r.Mentions) != 1 || len(r.Links) != 0 || len(r.Mismatches) != 2 {
				t.Fatal(r)
			}
		}
	}
	tampered := bytes.ReplaceAll(must(t, links), []byte("unverified_candidate"), []byte("verified"))
	write(t, links, tampered)
	invoke("check", 1)
	if !bytes.Equal(must(t, links), tampered) {
		t.Fatal("overwrote invalid candidates")
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(items, alias); err == nil {
		invoke("make", 2, "--work", filepath.Join(alias, "x"))
	}
	write(t, filepath.Join(items, name), bytes.ReplaceAll(sample(t, "expected/items/"+name), []byte("basis: fact"), []byte("basis: fact\nbogus: 1")))
	write(t, filepath.Join(docs, "empty.json"), nil)
	write(t, filepath.Join(docs, "bad.json"), []byte("{"))
	invoke("make", 1)
	if r := report(); len(r.Skipped) != 3 || len(r.Links) != 0 {
		t.Fatal(r)
	}
}

// Compare the reviewed T197 files with actual read → trace make output.
// The sample uses descriptive decision IDs, so bind them by type and ends.
func compareTraceSample(t *testing.T, r trace.Result, work string, docs []model.Document) {
	t.Helper()
	load := func(name string, dst any) {
		t.Helper()
		if err := yaml.Unmarshal(sample(t, "expected/trace/rules/"+name+".yaml"), dst); err != nil {
			t.Fatal(err)
		}
	}
	var mentions struct{ Mentions []trace.Mention }
	load("mentions", &mentions)
	var saved []trace.Mention
	if err := yaml.Unmarshal(must(t, filepath.Join(work, "candidates/mentions.yaml")), &saved); err != nil || !slices.Equal(saved, r.Mentions) {
		t.Fatal(err, saved)
	}
	if len(mentions.Mentions) != len(saved) || len(r.OrgRefs)+len(r.TableRows)+len(r.Warnings) != 0 {
		t.Fatal(r.Counts)
	}
	for _, m := range mentions.Mentions {
		if !slices.Contains(saved, m) {
			t.Error("missing mention", m)
		}
	}
	type expected struct {
		trace.Candidate    `yaml:",inline"`
		From, To           trace.End
		Item, Source, Path string
		Symbols            []trace.End
	}
	lookup := func(list []trace.Candidate, typ string, ends ...trace.End) trace.Candidate {
		t.Helper()
		for _, c := range list {
			if c.Type == typ && slices.Equal(c.Ends, ends) {
				return c
			}
		}
		t.Fatalf("missing %s %v", typ, ends)
		return trace.Candidate{}
	}
	match := func(c trace.Candidate, w expected) {
		t.Helper()
		if c.Origin != w.Origin || c.Basis != w.Basis || c.Coverage != w.Coverage || c.VerificationStatus != w.VerificationStatus || c.MissingID != w.MissingID {
			t.Error(c, w)
		}
		if len(w.Evidence) > 0 && len(w.Evidence) != len(c.Evidence) {
			t.Fatal(c)
		}
		for i, ev := range w.Evidence {
			got := c.Evidence[i]
			if !strings.Contains(got.Quote, ev.Quote) {
				t.Fatal(got, ev)
			}
			got.Quote = ev.Quote
			if got != ev {
				t.Fatal(got, ev)
			}
		}
	}
	var links struct{ Links []expected }
	load("links", &links)
	if len(r.Links) != len(links.Links) {
		t.Fatal(r.Links)
	}
	for _, w := range links.Links {
		match(lookup(r.Links, w.Type, w.From, w.To), w)
	}
	var mismatches map[string][]expected
	load("mismatches", &mismatches)
	total := 0
	for typ, entries := range mismatches {
		for _, w := range entries {
			switch typ {
			case "unmatched_code_features":
				if !slices.Contains(r.Unmatched, w.Source+":"+w.Path) {
					t.Fatal(w)
				}
				// The global require rule also covers these five symbols.
				for _, end := range w.Symbols {
					c := lookup(r.Mismatches, "unsupported_code", end)
					if c.Coverage != "none" {
						t.Fatal(c)
					}
					total++
				}
			case "failed_code_documents":
				if !slices.ContainsFunc(r.Skipped, func(s trace.Skipped) bool { return s.File == w.Source+":"+w.Path }) {
					t.Fatal(w)
				}
			default:
				if w.Item != "" {
					w.Ends = []trace.End{{Item: w.Item}}
				}
				match(lookup(r.Mismatches, typ, w.Ends...), w)
				total++
			}
		}
	}
	if total != len(r.Mismatches) {
		t.Fatal(total, r.Counts)
	}
	cfg, issues := validate.LoadConfig(filepath.Join(samples, "kl.yaml"))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	items, issues := validate.LoadItemsDir(filepath.Join(samples, "expected/items"), cfg)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	var decisions struct {
		Scenarios []struct {
			Name      string
			Candidate expected
			Entry     trace.Decision `yaml:"decision_entry"`
			After     struct {
				Status   string `yaml:"decision_status"`
				Basis    string `yaml:"link_basis"`
				Coverage string `yaml:"missing_verification_coverage"`
			} `yaml:"expected_after"`
		}
	}
	load("decisions", &decisions)
	if len(decisions.Scenarios) != 5 {
		t.Fatal("expected five review scenarios")
	}
	for _, scenario := range decisions.Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			w := scenario.Candidate
			var c trace.Candidate
			if w.Origin == "rule:R1" {
				c = lookup(r.Links, w.Type, w.From, w.To)
			} else {
				c = lookup(r.Mismatches, w.Type, w.Ends...)
			}
			d := scenario.Entry
			d.ID = c.ID
			if strings.HasPrefix(d.CandidateSHA256, "<") {
				d.CandidateSHA256 = c.CandidateSHA256
			}
			got, err := trace.Evaluate(cfg, items, docs, nil, []trace.Decision{d})
			if err != nil || (scenario.After.Status == "recheck") != (len(got.Recheck) == 1) {
				t.Fatal(err, got.Counts)
			}
			if w.Origin == "rule:R7" {
				if scenario.After.Status == "applied" {
					if len(got.Waived) != 1 || got.Waived[0].ID != c.ID || got.Waived[0].Reason != d.Reason || len(got.Mismatches) != total-1 {
						t.Fatal(got.Counts)
					}
				} else if len(got.Waived) != 0 || lookup(got.Mismatches, c.Type, c.Ends...).ID != c.ID {
					t.Fatal(got.Counts)
				}
				return
			}
			if d.Decision == "reject" {
				if len(got.Links) != 1 || got.Links[0].ID == c.ID || lookup(got.Mismatches, "missing_verification", w.To).Coverage != scenario.After.Coverage {
					t.Fatal(got.Counts)
				}
				return
			}
			link := lookup(got.Links, w.Type, w.From, w.To)
			if link.Basis != scenario.After.Basis || link.VerificationStatus != "unverified_candidate" {
				t.Fatal(link)
			}
			if link.Basis == "fact" {
				if len(got.Mismatches) != total-2 || slices.ContainsFunc(got.Mismatches, func(m trace.Candidate) bool {
					return m.Type == "missing_implementation" && m.Ends[0] == w.To || m.Type == "unsupported_code" && m.Ends[0] == w.From
				}) {
					t.Fatal(got.Counts)
				}
			} else if lookup(got.Mismatches, "missing_implementation", w.To).Coverage != "candidate" || lookup(got.Mismatches, "unsupported_code", w.From).Coverage != "candidate" {
				t.Fatal(got.Counts)
			}
		})
	}
}

func TestTraceBrokenReferenceWaiver(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "kl.yaml")
	write(t, cfg, sample(t, "kl.yaml"))
	items := filepath.Join(root, "items")
	if err := os.Mkdir(items, 0700); err != nil {
		t.Fatal(err)
	}
	docs, work := filepath.Join(root, "read"), filepath.Join(root, "trace-out")
	file := filepath.Join(docs, "docs", "합성 문서.md.json")
	doc := model.Document{
		Ref: model.SourceRef{Source: "docs", Path: "합성 문서.md", SHA256: strings.Repeat("a", 64)}, Status: "ok",
		Blocks: []model.Block{{Kind: "paragraph", Loc: "L1-L1", Text: "_REQ-PUMP-999_ 참조. spec_REQ-PUMP-996, SRS-100_v2."}},
	}
	save := func() {
		t.Helper()
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		write(t, file, data)
	}
	run := func(action string, want int) trace.Result {
		t.Helper()
		if rc, out, stderr := kl("trace", action, "--config", cfg, "--docs", docs, "--items", items, "--work", work); rc != want || stderr != "" {
			t.Fatalf("want %d got %d: %s %s", want, rc, out, stderr)
		}
		return readJSON[trace.Result](t, filepath.Join(work, "report.json"))
	}
	save()
	r := run("make", 1)
	if len(r.Mismatches) != 1 || r.Mismatches[0].Type != "broken_reference" || r.Mismatches[0].MissingID != "REQ-PUMP-999" ||
		len(r.SimilarIDs) != 2 || r.SimilarIDs[0].Token != "spec_REQ-PUMP-996" || r.SimilarIDs[1].Token != "SRS-100_v2" {
		t.Fatal(r)
	}
	md := string(must(t, filepath.Join(work, "report.md")))
	if !strings.Contains(md, "## 비슷한 ID") || !strings.Contains(md, "spec_REQ-PUMP-996") || !strings.Contains(md, "SRS-100_v2") {
		t.Fatal(md)
	}
	c := r.Mismatches[0]
	decision := trace.Decision{ID: c.ID, CandidateSHA256: c.CandidateSHA256, Decision: "reject", By: "검토", Date: "2026-12-31", Reason: "폐기된 요구사항"}
	data, err := yaml.Marshal([]trace.Decision{decision})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "trace-decisions.yaml"), data)
	for _, action := range []string{"check", "make"} {
		r = run(action, 0)
		if r.Findings() || r.Counts["mismatches"] != 0 || len(r.Waived) != 1 || r.Waived[0].ID != c.ID || r.Waived[0].Reason != decision.Reason {
			t.Fatal(r)
		}
	}
	for _, name := range []string{"report.md", "candidates/waived.yaml"} {
		if !strings.Contains(string(must(t, filepath.Join(work, name))), decision.Reason) {
			t.Fatal(name)
		}
	}
	original := doc.Blocks[0].Text
	doc.Blocks[0].Text += " 변경"
	for _, change := range []string{"block", "document"} {
		if change == "document" {
			doc.Blocks[0].Text = original
			doc.Ref.SHA256 = strings.Repeat("b", 64)
		}
		save()
		r = run("make", 1)
		if !r.Findings() || len(r.Waived) != 0 || len(r.Recheck) != 1 || r.Recheck[0] != decision || r.Counts["mismatches"] != 1 ||
			len(r.Mismatches) != 1 || r.Mismatches[0].ID != c.ID || r.Mismatches[0].CandidateSHA256 == c.CandidateSHA256 {
			t.Fatal(change, r)
		}
	}
}

func TestTraceIDBoundaries(t *testing.T) {
	for _, pattern := range []string{`\bSRS-[0-9]{3}\b`, `^SRS-[0-9]{3}$`} {
		t.Run(pattern, func(t *testing.T) {
			similar := []string{
				"REQ-PUMP-001-draft", "REQ-PUMP-001.1", "REQ-PUMP-001~005", "REQ-PUMP-001∼005",
				"REQ-PUMP-999_v2", "spec_REQ-PUMP-999", "XREQ-PUMP-999", "REQ-PUMP-9990",
				"REQ-PUMP-999～005", "REQ-PUMP-999〜005", "REQ-PUMP-999–005", "REQ-PUMP-999‐005",
				"REQ-PUMP-999‑005", "REQ-PUMP-999＿v2", "REQ-PUMP-999．1",
				"SRS-100_v2", "my_SRS-101", "SRS-100.1", "SRS-100-draft", "SRS-100~102",
			}
			text := strings.Join([]string{
				"REQ-PUMP-999: 설명", "**REQ-PUMP-999**", "REQ-PUMP-999…", "REQ-PUMP-999—설명",
				"REQ-PUMP-999를 참조", "REQ-PUMP-999의 설명", "_REQ-PUMP-999_", "__REQ-PUMP-998__",
				"REQ-PUMP-999/REQ-PUMP-998", "SRS-100:", "SRS-100을", "_SRS-100_", "SRS-100/101",
				strings.Join(similar[1:], " "),
			}, "\n")
			r, md := traceIDReport(t, "{kind}-{feature}-{num:03}", pattern, "REQ-PUMP-001", text,
				"// Implements: REQ-PUMP-001: 정지", "// Implements: **REQ-PUMP-001**", "// Implements: "+similar[0])
			if len(r.SimilarIDs) != len(similar) || r.Counts["similar_ids"] != len(similar) ||
				len(r.OrgRefs) != 1 || r.OrgRefs[0].OrgID != "SRS-100" || r.OrgRefs[0].Item != "REQ-PUMP-001" ||
				len(r.Links) != 2 || r.Counts["unsupported_code"] != 1 || r.Counts["broken_reference"] != 2 {
				t.Fatal(r.Counts, r.OrgRefs)
			}
			for i, s := range r.SimilarIDs {
				if s.Token != similar[i] || s.Quote != s.Token || !strings.Contains(md, "`"+s.Token+"`") {
					t.Fatal(i, s)
				}
			}
			for _, c := range r.Links {
				if c.Basis != "fact" || c.Origin != "rule:R1" || c.Ends[1].Item != "REQ-PUMP-001" {
					t.Fatal(c)
				}
			}
			var ids []string
			for _, m := range r.Mentions {
				ids = append(ids, m.ID)
			}
			want := []string{"REQ-PUMP-001", "REQ-PUMP-001",
				"REQ-PUMP-999", "REQ-PUMP-999", "REQ-PUMP-999", "REQ-PUMP-999", "REQ-PUMP-999", "REQ-PUMP-999",
				"REQ-PUMP-999", "REQ-PUMP-998", "REQ-PUMP-999", "REQ-PUMP-998",
				"SRS-100", "SRS-100", "SRS-100", "SRS-100"}
			if !slices.Equal(ids, want) || len(r.AbbreviatedIDs) != 1 || r.AbbreviatedIDs[0].Token != "101" ||
				r.AbbreviatedIDs[0].Quote != "SRS-100/101" || !strings.Contains(md, "SRS-100/101") {
				t.Fatal(ids, r.AbbreviatedIDs)
			}
		})
	}
}

func TestTraceAbbreviatedIDs(t *testing.T) {
	text := "REQ-001/002 REQ-001,002 REQ-001|002 REQ-001/002/003 REQ-001/REQ-002"
	r, md := traceIDReport(t, "{kind}-{num:03}", `\bSRS-[0-9]{3}\b`, "REQ-001", text)
	if len(r.Mentions) != 6 || r.Mentions[5].ID != "REQ-002" || len(r.Mismatches) != 1 ||
		r.Mismatches[0].MissingID != "REQ-002" || len(r.SimilarIDs) != 0 || len(r.AbbreviatedIDs) != 5 ||
		r.Counts["abbreviated_ids"] != 5 || !strings.Contains(md, "## 축약된 ID (abbreviated_ids)") ||
		!strings.Contains(md, "abbreviated_ids 5건") {
		t.Fatal(r, md)
	}
	for i, quote := range []string{"REQ-001/002", "REQ-001,002", "REQ-001|002", "REQ-001/002/003", "REQ-001/002/003"} {
		a := r.AbbreviatedIDs[i]
		want := "002"
		if i == 4 {
			want = "003"
		}
		if !r.Mentions[i].ValidItem || a.Token != want || a.Quote != quote || a.Source != "docs" ||
			a.Path != "합성 문서.md" || a.Loc != "L1-L1" || a.SHA256 != strings.Repeat("a", 64) ||
			!strings.Contains(md, "`"+want+"` (`"+quote+"`) · docs:합성 문서.md L1-L1") {
			t.Fatal(a, md)
		}
	}
}

func traceIDReport(t *testing.T, ids, pattern, id, text string, comments ...string) (trace.Result, string) {
	t.Helper()
	root := t.TempDir()
	cfg, docs, work := filepath.Join(root, "kl.yaml"), filepath.Join(root, "read"), filepath.Join(root, "trace-out")
	config := strings.Split(string(sample(t, "kl.yaml")), "ids:")[0] + fmt.Sprintf(`ids: "%s"
links:
  implements: {from: [code], to: [requirement]}
trace:
  ref_patterns: ['%s']
output: knowledge
templates: templates
`, ids, pattern)
	write(t, cfg, []byte(config))
	hash := strings.Repeat("a", 64)
	item := fmt.Sprintf(`---
id: %s
kind: requirement
title: 정지
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: docs, path: 합성 문서.md, sha256: %s, loc: L1-L1, quote: 정지}
links: []
---
정지
`, id, hash)
	write(t, filepath.Join(root, "knowledge", id+".md"), []byte(item))
	save := func(source, path string, blocks []model.Block) {
		t.Helper()
		doc := model.Document{Ref: model.SourceRef{Source: source, Path: path, SHA256: hash}, Status: "ok", Blocks: blocks}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(docs, source, path+".json"), data)
	}
	save("docs", "합성 문서.md", []model.Block{{Kind: "paragraph", Loc: "L1-L1", Text: "정지 " + text}})
	if len(comments) != 0 {
		var blocks []model.Block
		for i, comment := range comments {
			blocks = append(blocks, model.Block{Kind: "code_function", Loc: fmt.Sprintf("L%d-L%d", 2*i+1, 2*i+2),
				Text: fmt.Sprintf("%s\nvoid f%d() {}", comment, i)})
		}
		save("code", "pump.cpp", blocks)
	}
	if rc, out, stderr := kl("trace", "make", "--config", cfg, "--docs", docs, "--work", work); rc != exitFindings || stderr != "" {
		t.Fatalf("%d %s %s", rc, out, stderr)
	}
	r := readJSON[trace.Result](t, filepath.Join(work, "report.json"))
	if len(r.Skipped) != 0 {
		t.Fatal(r.Skipped)
	}
	return r, string(must(t, filepath.Join(work, "report.md")))
}
