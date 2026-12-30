package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/validate"
)

type fakeRunner func([]byte) ([]byte, error)

func (f fakeRunner) Run(_ context.Context, input []byte) ([]byte, error) { return f(input) }

func batchExample(t *testing.T) (*validate.Config, []model.Document, string) {
	t.Helper()
	cfg, doc, _ := example(t)
	cfg.Task.Scope = "internal"
	cfg.Task.Retries = 2
	cfg.Task.Command = []string{"fake"}
	cfg.Task.InputKB = 4
	return cfg, []model.Document{doc}, filepath.Join(cfg.BaseDir, "작업")
}

func prepareRun(t *testing.T, cfg *validate.Config, docs []model.Document, work string) {
	t.Helper()
	if _, err := Make(cfg, docs, work); err != nil {
		t.Fatal(err)
	}
}

func TestRunReconfirmChangedInput(t *testing.T) {
	cfg, docs, work := batchExample(t)
	cfg.Task.Scope = "external"
	cfg.Task.AllowExternal = true
	made, err := Make(cfg, docs, work)
	if err != nil {
		t.Fatal(err)
	}
	id := made.Orders[0].ID
	dir := filepath.Join(work, id)
	if err := writeFile(filepath.Join(dir, "result-1.txt"), answer(goodItem)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	r := fakeRunner(func(data []byte) ([]byte, error) {
		calls++
		if !bytes.Contains(data, []byte("새 자료")) || bytes.Contains(data, []byte("hidden123")) {
			t.Fatal(string(data))
		}
		return answer(goodItem), nil
	})
	docs[0].Blocks[0].Text += " 새 자료"
	s, err := Run(t.Context(), cfg, docs, work, r, 0, true)
	if !errors.Is(err, ErrConfig) || calls != 0 || s.Orders[0].InputSHA256 == made.Orders[0].InputSHA256 {
		t.Fatal(err, calls)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "result-1.txt")), answer(goodItem)) {
		t.Fatal("run replaced the original answer")
	}
	prepareRun(t, cfg, docs, work)
	if _, err := os.Stat(filepath.Join(dir, "result-1.txt")); !os.IsNotExist(err) {
		t.Fatal("stale answer")
	}
	if err := writeFile(filepath.Join(dir, "order-1.md"), []byte("hidden123")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), cfg, docs, work, r, 0, true); !errors.Is(err, ErrConfig) || calls != 0 {
		t.Fatal("unreviewed input")
	}
	if string(readFile(t, filepath.Join(dir, "order-1.md"))) != "hidden123" {
		t.Fatal("run rewrote the edited order")
	}
	prepareRun(t, cfg, docs, work)
	if s, err = Run(t.Context(), cfg, docs, work, r, 0, true); err != nil || calls != 1 || s.States[id].Phase != "done" {
		t.Fatal(err, calls)
	}
	state := readFile(t, filepath.Join(dir, "state.json"))
	docs[0].Blocks[0].Text += " 다른 자료"
	s, err = Run(t.Context(), cfg, docs, work, r, 0, true)
	if !errors.Is(err, ErrConfig) || calls != 1 || s.States[id].Phase != "changed" || !bytes.Equal(state, readFile(t, filepath.Join(dir, "state.json"))) {
		t.Fatal("saved state changed", err)
	}
}

func TestRunSplitFreeze(t *testing.T) {
	cfg, docs, work := batchExample(t)
	cfg.Task.InputKB = 1
	docs[0].Blocks = append(docs[0].Blocks, model.Block{Loc: "p4", Text: strings.Repeat("z", 650)})
	calls := 0
	r := fakeRunner(func([]byte) ([]byte, error) { calls++; return answer(goodItem), nil })
	prepareRun(t, cfg, docs, work)
	s, err := Run(t.Context(), cfg, docs, work, r, 1, false)
	if err != nil || len(s.Orders) < 2 || calls != 1 {
		t.Fatal(s, err)
	}
	docs[0].Blocks = docs[0].Blocks[:1]
	next, err := Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil || len(next.Orders) != len(s.Orders) || calls != 1 {
		t.Fatal(next, err)
	}
	for _, st := range next.States {
		if st.Phase != "changed" {
			t.Fatal(st)
		}
	}
}

func TestRunRetryFailureAndManualRecovery(t *testing.T) {
	cfg, docs, work := batchExample(t)
	calls := 0
	r := fakeRunner(func(input []byte) ([]byte, error) {
		calls++
		if calls == 1 {
			return answer(strings.NewReplacer("p1", "p2", "기준 압력", "a@example.org").Replace(goodItem)), nil
		}
		if bytes.Contains(input, []byte("example.org")) || !bytes.Contains(input, []byte("quote")) {
			t.Fatal(string(input))
		}
		return nil, context.DeadlineExceeded
	})
	prepareRun(t, cfg, docs, work)
	s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
	id := s.Orders[0].ID
	if st := s.States[id]; st.Phase != "failed" || st.Attempts != 1 {
		t.Fatal(st)
	}
	if err := writeFile(filepath.Join(work, id, "result-2.txt"), []byte("broken")); err != nil {
		t.Fatal(err)
	}
	s, err = Run(t.Context(), cfg, docs, work, nil, 0, false)
	if err != nil || s.States[id].Phase != "ready" || s.States[id].Attempts != 2 {
		t.Fatal(s, err)
	}
	r = func(input []byte) ([]byte, error) {
		calls++
		if !bytes.Contains(input, []byte("task.answer")) {
			t.Fatal(string(input))
		}
		return answer(goodItem), nil
	}
	s, err = Run(t.Context(), cfg, docs, work, r, 0, false)
	// A new full answer without a requested number cannot be stored.
	if err != nil || calls != 3 || s.States[id].Phase != "rejected" || len(s.States[id].Unrequested) != 1 || s.States[id].Attempts != 3 ||
		len(s.States[id].Rejected) != 1 || s.States[id].Rejected[0].Title != "a@example.org" {
		t.Fatal(s, err)
	}
}

func TestRunUnclassifiedAndUnused(t *testing.T) {
	cfg, docs, work := batchExample(t)
	other := strings.NewReplacer("p1", "p2", "압력 기준값", "온도 한계값", "PUMP", "미분류", "본문", "기능 미정").Replace(goodItem)
	calls := 0
	r := fakeRunner(func([]byte) ([]byte, error) { calls++; return answer(goodItem, other), nil })
	prepareRun(t, cfg, docs, work)
	s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	id := s.Orders[0].ID
	st := s.States[id]
	if st.Phase != "partial" || len(st.ItemIDs) != 1 || len(st.Unclassified) != 1 || len(st.UnusedBlocks) != 1 ||
		st.UnusedBlocks[0].Loc != "p3" || !reflect.DeepEqual(st.UnusedBlocks, s.UnusedBlocks) {
		t.Fatal(st)
	}
	for _, name := range []string{id + "/state.json", "report.md", "report.json"} {
		data := string(readFile(t, filepath.Join(work, name)))
		for _, want := range []string{"기능 미정", "온도 한계값", "p3", st.Unclassified[0].Reason} {
			if !strings.Contains(data, want) {
				t.Fatalf("%s missing %s", name, want)
			}
		}
	}
}

func TestRunNumberReservations(t *testing.T) {
	for _, tc := range []struct{ disk, state, want int }{{7, 13, 14}, {40, 20, 41}, {999, 0, 0}} {
		t.Run(fmt.Sprint(tc.disk), func(t *testing.T) {
			cfg, docs, work := batchExample(t)
			cfg.IDs = "K2-{num:03}-{kind}-{feature}-7"
			id := func(n int) string { return fmt.Sprintf("K2-%03d-REQ-PUMP-7", n) }
			previous := filepath.Join(work, "another")
			dir := filepath.Join(cfg.BaseDir, cfg.Output, "verified")
			for _, p := range []string{previous, dir} {
				if err := os.MkdirAll(p, 0700); err != nil {
					t.Fatal(err)
				}
			}
			old := filepath.Join(dir, id(tc.disk)+".md")
			if err := writeFile(old, []byte("keep")); err != nil {
				t.Fatal(err)
			}
			if err := writeJSON(filepath.Join(previous, "state.json"), State{Phase: "done", ItemIDs: []string{id(tc.state)}}); err != nil {
				t.Fatal(err)
			}
			r := fakeRunner(func([]byte) ([]byte, error) { return answer(goodItem), nil })
			prepareRun(t, cfg, docs, work)
			s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
			if err != nil || string(readFile(t, old)) != "keep" {
				t.Fatal(err)
			}
			st := s.States[s.Orders[0].ID]
			if tc.want == 0 {
				if st.Phase != "rejected" || len(st.Rejected) != 1 || !strings.Contains(st.Rejected[0].Reason, "overflow") {
					t.Fatal(st)
				}
			} else if st.Phase != "done" || !reflect.DeepEqual(st.ItemIDs, []string{id(tc.want)}) {
				t.Fatal(st)
			}
		})
	}
}

func TestRunLockCancellationAndConflict(t *testing.T) {
	cfg, docs, work := batchExample(t)
	prepareRun(t, cfg, docs, work)
	secondWork := t.TempDir()
	prepareRun(t, cfg, docs, secondWork)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := fakeRunner(func([]byte) ([]byte, error) {
		if _, err := Make(cfg, docs, work); err == nil || !strings.Contains(err.Error(), "잠금") {
			t.Fatal(err)
		}
		if _, err := Run(ctx, cfg, docs, secondWork, nil, 0, false); err == nil || !strings.Contains(err.Error(), "잠금") {
			t.Fatal(err)
		}
		cancel()
		return nil, ctx.Err()
	})
	s, err := Run(ctx, cfg, docs, work, r, 0, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	id := s.Orders[0].ID
	if s.States[id].Phase != "running" {
		t.Fatal(s.States)
	}
	path := filepath.Join(cfg.BaseDir, cfg.Output, "candidates", "REQ-PUMP-001.md")
	r = func([]byte) ([]byte, error) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(path, []byte("keep")); err != nil {
			t.Fatal(err)
		}
		return answer(goodItem), nil
	}
	for range 2 {
		s, err = Run(t.Context(), cfg, docs, work, r, 0, false)
		st := s.States[id]
		if err == nil || st.Phase != "saving" || len(st.ItemIDs) != 0 || len(st.Reservations) != 1 ||
			len(st.Reprocess) != 1 || !strings.Contains(st.Reprocess[0], "SHA-256") || string(readFile(t, path)) != "keep" {
			t.Fatal(s, err)
		}
	}
}

func TestRunDiscardObsoleteUnsavedParts(t *testing.T) {
	cfg, docs, work := batchExample(t)
	cfg.Task.InputKB = 1
	docs[0].Blocks = append(docs[0].Blocks, model.Block{Loc: "p4", Text: strings.Repeat("z", 650)})
	made, err := Make(cfg, docs, work)
	if err != nil || len(made.Orders) < 2 {
		t.Fatal(err, len(made.Orders))
	}
	docs[0].Blocks = docs[0].Blocks[:1]
	calls := 0
	r := fakeRunner(func([]byte) ([]byte, error) { calls++; return answer(goodItem), nil })
	if _, err := Run(t.Context(), cfg, docs, work, r, 0, false); !errors.Is(err, ErrConfig) || calls != 0 {
		t.Fatal("ran obsolete parts", err)
	}
	prepareRun(t, cfg, docs, work)
	for range 2 {
		s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
		if err != nil || calls != 1 || len(s.Orders) != 1 || s.States[s.Orders[0].ID].Phase != "done" {
			t.Fatal(err, s.States)
		}
	}
}

func TestExternalRetryIntegrity(t *testing.T) {
	for _, change := range []string{"none", "masked source", "order-1.md", "order-2.md"} {
		t.Run(change, func(t *testing.T) {
			cfg, docs, work := batchExample(t)
			cfg.Task.Scope = ""
			cfg.Task.AllowExternal = true
			s, err := Make(cfg, docs, work)
			if err != nil {
				t.Fatal(err)
			}
			o := s.Orders[0]
			dir := filepath.Join(work, o.ID)
			calls := 0
			r := fakeRunner(func(input []byte) ([]byte, error) {
				calls++
				if calls == 1 {
					return []byte(`{"items":[],"none_reason":"","새 원문":"임의 값"}`), nil
				}
				if bytes.Contains(input, []byte("새 원문")) || !bytes.Contains(input, []byte("unknown key")) {
					t.Fatal("untrusted answer content in retry")
				}
				if calls == 2 {
					return nil, context.DeadlineExceeded
				}
				return answer(goodItem), nil
			})
			s, err = Run(t.Context(), cfg, docs, work, r, 0, true)
			if err != nil || calls != 2 || s.States[o.ID].Phase != "failed" {
				t.Fatal(err, calls)
			}
			switch change {
			case "masked source":
				docs[0].Blocks[0].Text = strings.ReplaceAll(docs[0].Blocks[0].Text, "hidden123", "anotherValue")
			case "order-1.md", "order-2.md":
				path := filepath.Join(dir, change)
				if err := writeFile(path, append(readFile(t, path), []byte("새 원문")...)); err != nil {
					t.Fatal(err)
				}
			}
			s, err = Run(t.Context(), cfg, docs, work, r, 0, true)
			if change == "none" {
				if err != nil || calls != 3 || s.States[o.ID].Phase != "done" {
					t.Fatal(err, calls)
				}
			} else if !errors.Is(err, ErrConfig) || calls != 2 {
				t.Fatal("unconfirmed retry", err, calls)
			}
		})
	}
}

func resolutions(entries ...string) []byte {
	return []byte(`{"resolutions":[` + strings.Join(entries, ",") + `]}`)
}

func fix(n int, item string) string {
	return fmt.Sprintf(`{"number":%d,"action":"fix","item":%s}`, n, item)
}

func TestOnlyRequestedNumberResolves(t *testing.T) {
	cfg, doc, o := example(t)
	const p1 = `{"loc":"p1","quote":"압력 기준값"}`
	const p2 = `{"loc":"p2","quote":"온도 한계값"}`
	both := func(title, evidence string) string {
		return strings.NewReplacer("기준 압력", title, p1, evidence).Replace(goodItem)
	}
	a := both("A", p1+","+p2)
	b := both("B", p2+","+p1+","+p2)
	bad := func(item string) string { return strings.Replace(item, "온도 한계값", "틀린 인용", 1) }
	var st State
	d := st.checkAnswer(o, doc, cfg, answer(a, bad(b), bad(both("C", p1+","+p2))))
	if len(d) != 1 || len(st.Rejected) != 2 || st.Rejected[0].Number != 1 || st.Rejected[1].Number != 2 {
		t.Fatal(st)
	}
	d = st.checkAnswer(o, doc, cfg, resolutions(fix(2, b), fix(1, a), fix(1, b)))
	if len(d) != 1 || d[0].Title != "B" || len(st.Rejected) != 1 || st.Rejected[0].Number != 1 || st.Rejected[0].Title != "B" {
		t.Fatal(d, st)
	}
	d = st.checkAnswer(o, doc, cfg, resolutions(fix(2, a), fix(1, both("수정한 제목", p1))))
	if len(d) != 1 || d[0].Title != "수정한 제목" || len(st.Rejected) != 0 || len(st.Unrequested) != 1 || st.Unrequested[0].Number != 2 {
		t.Fatal(d, st)
	}
}

func TestExternalRetryHistoryReplay(t *testing.T) {
	cfg, docs, work := batchExample(t)
	cfg.Task.Scope = "external"
	cfg.Task.AllowExternal = true
	prepareRun(t, cfg, docs, work)
	bad := strings.NewReplacer("기준 압력", "누락 항목", "압력 기준값", "틀린 인용").Replace(goodItem)
	calls := 0
	r := fakeRunner(func(input []byte) ([]byte, error) {
		calls++
		if calls == 1 {
			return answer(goodItem, bad), nil
		}
		if strings.Contains(string(input), "누락 항목") || !strings.Contains(string(input), "quote") {
			t.Fatal(string(input))
		}
		if calls == 3 {
			return nil, context.DeadlineExceeded
		}
		return answer(goodItem), nil
	})
	for i, phase := range []string{"failed", "partial"} {
		s, err := Run(t.Context(), cfg, docs, work, r, 0, true)
		if err != nil || calls != 3+i {
			t.Fatal(err, calls)
		}
		st := s.States[s.Orders[0].ID]
		if st.Phase != phase || len(st.Rejected) != 1 || st.Rejected[0].Title != "누락 항목" {
			t.Fatal(st)
		}
	}
}

func TestLegacySavedDigestAndNumberReuse(t *testing.T) {
	cfg, docs, work := batchExample(t)
	prepareRun(t, cfg, docs, work)
	r := fakeRunner(func([]byte) ([]byte, error) { return answer(goodItem), nil })
	s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	id := s.Orders[0].ID
	st := s.States[id]
	st.Reservations = nil // Pre-T170 state with only item_ids and result_sha256.
	if err := writeJSON(filepath.Join(work, id, "state.json"), st); err != nil {
		t.Fatal(err)
	}
	s, err = Run(t.Context(), cfg, docs, work, nil, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	st = s.States[id]
	path := filepath.Join(cfg.BaseDir, cfg.Output, "candidates", "REQ-PUMP-001.md")
	if st.Phase != "done" || len(st.Reservations) != 1 || st.Reservations[0].SHA256 != digest(readFile(t, path)) {
		t.Fatal(st)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s, err = Make(cfg, docs, work)
	if err != nil || len(s.States[id].ItemIDs) != 0 || len(s.States[id].Reprocess) != 1 {
		t.Fatal(s, err)
	}
	other := docs[0]
	other.Ref.Path = "폴더/다른 문서.docx"
	docs = append(docs, other)
	prepareRun(t, cfg, docs, work)
	s, err = Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil || len(s.Orders) != 2 {
		t.Fatal(s, err)
	}
	if got := s.States[s.Orders[1].ID].ItemIDs; !reflect.DeepEqual(got, []string{"REQ-PUMP-002"}) {
		t.Fatal(got)
	}
}

func TestRunExternalOptIn(t *testing.T) {
	for _, scope := range []string{"external", "", "internal"} {
		t.Run("scope-"+scope, func(t *testing.T) {
			cfg, docs, work := batchExample(t)
			cfg.Task.Scope = scope
			prepareRun(t, cfg, docs, work)
			calls := 0
			r := fakeRunner(func([]byte) ([]byte, error) { calls++; return answer(goodItem), nil })
			if scope != "internal" {
				if _, err := Run(t.Context(), cfg, docs, work, r, 0, true); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "allow_external") || calls != 0 {
					t.Fatal("confirmation bypassed external lock", err, calls)
				}
				cfg.Task.AllowExternal = true
				if _, err := Run(t.Context(), cfg, docs, work, r, 0, false); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "--confirm-orders") || calls != 0 {
					t.Fatal("permission bypassed confirmation", err, calls)
				}
			}
			if _, err := Run(t.Context(), cfg, docs, work, r, 0, scope != "internal"); err != nil || calls != 1 {
				t.Fatal("authorized execution", err, calls)
			}
		})
	}
}
