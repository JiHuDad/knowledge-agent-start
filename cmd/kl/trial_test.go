package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/task"
	"kl/internal/validate"
)

func TestOpenCodeLocalExample(t *testing.T) {
	const file = "../../config/kl.opencode-local.yaml"
	cfg, issues := validate.LoadConfig(file)
	if len(issues) != 0 || cfg == nil || cfg.Task.Scope != "internal" || cfg.Task.InputKB <= 0 || cfg.Task.Seconds <= 0 ||
		!slices.Contains(cfg.Task.Env, "KL_API_KEY") ||
		!slices.Equal(cfg.Task.Command, []string{"opencode", "run", "--model", "local/<LOCAL_MODEL_NAME>", "--format", "default"}) {
		t.Fatalf("config %v: %v", cfg, issues)
	}
	if code, out, diag := kl("validate", "--config", file, "--items", "../../samples/a/expected/items"); code != 0 {
		t.Fatal(code, out, diag)
	}
	var c struct {
		Model    string
		Enabled  []string `json:"enabled_providers"`
		Provider map[string]struct {
			NPM     string
			Options map[string]string
			Models  map[string]struct{ Name string }
		}
		Permission map[string]string
		Tools      map[string]bool
	}
	if err := json.Unmarshal(taskBytes(t, "../../config/opencode.local.json"), &c); err != nil {
		t.Fatal(err)
	}
	p := c.Provider["local"]
	const modelName = "<LOCAL_MODEL_NAME>"
	if !reflect.DeepEqual(c.Enabled, []string{"local"}) || c.Model != "local/"+modelName || p.NPM != "@ai-sdk/openai-compatible" ||
		p.Models[modelName].Name != modelName || p.Options["baseURL"] != "http://<LOCAL_LLM_HOST>:<PORT>/v1" ||
		p.Options["apiKey"] != "{env:KL_API_KEY}" ||
		!reflect.DeepEqual(c.Permission, map[string]string{"*": "deny"}) || !reflect.DeepEqual(c.Tools, map[string]bool{"*": false}) {
		t.Fatal("expected only local provider and blanket tool denial")
	}
}

func TestTrialFileNamesAndSummary(t *testing.T) {
	x := taskSample(t, 0)
	x.configure(t, "internal", "A")
	read := filepath.Join(x.root, "read-out")
	x.docs = filepath.Join(read, "read")
	src := filepath.Join(x.root, "docs")
	const name = "정비 절차서.docx"
	const secret = "password_notes.md"
	write(t, filepath.Join(src, "한글 하위", name), sample(t, "docs/"+name))
	write(t, filepath.Join(src, secret), []byte("누출금지 본문"))
	if code, out, diag := kl("read", src, "--out", read); code != 1 {
		t.Fatal(code, out, diag)
	}
	x.invoke(t, 1, "make")
	s := x.summary(t)
	if len(s.Skipped) != 1 || s.Skipped[0].Loc != "filename" || len(s.Orders) != 1 || len(s.States) != 2 {
		t.Fatalf("%+v", s.Skipped)
	}
	dir := filepath.Join(x.work, s.Orders[0].ID)
	write(t, filepath.Join(dir, "result-1.txt"), []byte("invalid"))
	x.invoke(t, 1, "check")
	x.calls(t, "")
	for _, f := range []string{"order-1.md", "order-2.md"} {
		raw := string(taskBytes(t, filepath.Join(dir, f)))
		if !strings.Contains(raw, name) || strings.Contains(raw, "한글 하위") || strings.Count(raw, `"attached_to":["body/p[7]"]`) != 2 || strings.Contains(raw, secret) {
			t.Fatal(f, raw)
		}
	}
	for _, file := range []string{filepath.Join(read, "report.json"), filepath.Join(read, "gaps.md"), filepath.Join(x.work, "report.json"), filepath.Join(x.work, "report.md")} {
		if data := string(taskBytes(t, file)); strings.Contains(data, secret) || strings.Contains(data, "누출금지") {
			t.Fatal("secret in", file)
		}
	}
	auto := filepath.Join(x.work, "summary.json")
	stats := readJSON[task.Statistics](t, auto)
	if stats.ReadMS <= 0 || stats.Documents["docx"]["ok"] != 1 || stats.Documents["md"]["partial"] != 1 ||
		stats.States["partial"] != 1 || stats.Failures["secret_omitted"] != 1 || stats.Failures["invalid_json"] != 1 {
		t.Fatalf("%+v", stats)
	}
	code, out, diag := kl("summary", "--task", x.work)
	if code != 0 || strings.TrimSpace(out) != string(taskBytes(t, auto)) {
		t.Fatal(code, out, diag)
	}
	path := filepath.Join(x.root, "공유 요약.json")
	if code, _, diag := kl("summary", "--task", x.work, "--read", read, "--out", path); code != 0 || !bytes.Equal(taskBytes(t, path), taskBytes(t, auto)) {
		t.Fatal(code, diag)
	}
	for _, text := range []string{name, secret, "한글 하위", "body/p[7]", "펌프 정비", "각주 본문", "기준값은", "제조사 권장값"} {
		if strings.Contains(out, text) {
			t.Fatal("leak", text)
		}
	}
	if err := os.Remove(filepath.Join(src, secret)); err != nil {
		t.Fatal(err)
	}
	if code, _, diag := kl("read", src, "--out", read); code != 0 {
		t.Fatal(diag)
	}
	if docs, issues := validate.LoadDocumentsDir(x.docs); len(docs) != 1 || len(issues) > 0 {
		t.Fatal("stale read", issues)
	}
}

func TestTrialSummaryRunAndCheck(t *testing.T) {
	x := taskSample(t, 1)
	x.configure(t, "internal", "bad")
	x.invoke(t, 0, "make")
	x.invoke(t, 1, "run")
	file := filepath.Join(x.work, "summary.json")
	s := readJSON[task.Statistics](t, file)
	if s.Saved != 1 || s.FailedItems != 1 || s.States["partial"] != 1 || s.Failures["quote_mismatch"] != 1 || s.CLIMS <= 0 || s.TaskMS < s.CLIMS {
		t.Fatalf("%+v", s)
	}
	x.invoke(t, 1, "check")
	if again := readJSON[task.Statistics](t, file); again.CLIMS != s.CLIMS || again.Saved != 1 {
		t.Fatal("replay", again)
	}
	x.calls(t, "badbadbad")
}

func TestSummaryUntrustedReports(t *testing.T) {
	work, read := t.TempDir(), t.TempDir()
	const poison = "DO_NOT_SHARE"
	put := func(dir string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "report.json"), data)
	}
	s := task.Summary{DurationMS: 123, States: map[string]task.State{
		poison: {Phase: poison, Failure: poison, DurationMS: 21, ItemIDs: []string{poison}, Rejected: []task.RejectedItem{{Title: poison, Reason: poison}},
			Unclassified: []task.UnclassifiedItem{{Title: poison, Body: poison, Evidence: []validate.Evidence{{Quote: poison, Loc: poison}}}},
			Withdrawn:    []task.WithdrawnItem{{Title: poison, Reason: poison}},
			Issues:       []validate.Issue{{Code: poison, Message: poison}, {Code: "task.answer", Message: poison}}},
		"2": {Phase: "failed", Failure: "CLI timeout", DurationMS: 20},
	}, Read: task.ReadStats{Documents: map[string]map[string]int{poison: {poison: 1}}, Gaps: map[string]int{poison: 1}},
		Skipped: []task.Skipped{{Reason: poison}, {Reason: "limit"}, {Reason: "secret"}}}
	put(work, s)
	r := model.Report{DurationMS: 70}
	for i, ext := range []string{"DOCX", "xlsx", "pptx", "md", "xhtml", "csv", poison} {
		r.Documents = append(r.Documents, model.Document{Ref: model.SourceRef{Source: poison, Path: poison + "." + ext}, Title: poison,
			Status: []string{"ok", "partial", "rejected", "failed", "unsupported", "ok", poison}[i],
			Blocks: []model.Block{{Loc: poison, Text: poison, Headings: []string{poison}}},
			Gaps:   []model.Gap{{Reason: "image", Detail: poison}, {Reason: poison, Loc: poison}}})
	}
	put(read, r)
	for _, extra := range [][]string{nil, {"--read", read}} {
		code, out, diag := kl(append([]string{"summary", "--task", work}, extra...)...)
		if code != 0 || strings.Contains(out+diag, poison) {
			t.Fatal(code, out, diag)
		}
		var stats task.Statistics
		dec := json.NewDecoder(strings.NewReader(out))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&stats); err != nil {
			t.Fatal(err)
		}
		if stats.Saved != 1 || stats.Unclassified != 1 || stats.FailedItems != 1 || stats.Withdrawn != 1 || stats.TaskMS != 123 || stats.CLIMS != 41 {
			t.Fatal(out)
		}
		for _, reason := range []string{"invalid_json", "cli_timeout", "cli_crash", "limit", "secret_omitted"} {
			if stats.Failures[reason] != 1 {
				t.Fatal(reason, out)
			}
		}
		if extra != nil && (stats.ReadMS != 70 || len(stats.Documents) != 7 || stats.Documents["confluence"]["unsupported"] != 1 || stats.Gaps["image"] != 7 || stats.Gaps["unknown"] != 7) {
			t.Fatal(out)
		}
	}
	if code, _, _ := kl("summary", "--task", work, "--out", filepath.Join(work, "report.json")); code != 2 {
		t.Fatal(code)
	}
	original := filepath.Join(t.TempDir(), "원본.md")
	write(t, original, []byte(poison))
	if code, _, _ := kl("summary", "--task", work, "--out", original); code != 2 || string(taskBytes(t, original)) != poison {
		t.Fatal("unsafe summary destination")
	}
	if code, _, _ := kl("summary"); code != 2 {
		t.Fatal(code)
	}
}
