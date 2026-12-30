package task

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	badItem   = strings.NewReplacer("기준 압력", "실패 B", "압력 기준값", "틀린 인용").Replace(goodItem)
	fixedItem = strings.NewReplacer("기준 압력", "수정 B", "압력 기준값", "온도 한계값", "p1", "p2").Replace(goodItem)
	otherItem = strings.NewReplacer("기준 압력", "미정 C", "PUMP", "미분류", "압력 기준값", "압력", "p1", "p3").Replace(goodItem)
)

const withdraw = `{"number":1,"action":"withdraw","reason":"근거 불충분"}`

func TestRetryTransitions(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		first, second                                  []byte
		phase                                          string
		saved, pending, unclassified, withdrawn, extra int
	}{
		{"renamed", answer(goodItem, badItem), resolutions(fix(1, strings.Replace(badItem, "실패 B", "바뀐 제목", 1))), "partial", 1, 1, 0, 0, 0},
		{"missing", answer(goodItem, badItem), resolutions(), "partial", 1, 1, 0, 0, 0},
		{"only fix", answer(goodItem, otherItem, badItem), resolutions(fix(1, fixedItem)), "partial", 2, 0, 1, 0, 0},
		{"broken retry", answer(goodItem, otherItem, badItem), []byte("{"), "partial", 1, 1, 1, 0, 0},
		{"withdraw", answer(goodItem, badItem), resolutions(withdraw), "done", 1, 0, 0, 1, 0},
		{"extra", answer(goodItem, badItem), resolutions(fix(99, otherItem), goodItem, fix(1, fixedItem)), "done", 2, 0, 0, 0, 2},
		{"mixed", answer(badItem), []byte(`{"resolutions":[` + withdraw + `],"items":[` + otherItem + `]}`), "rejected", 0, 1, 0, 0, 1},
		{"broken first", []byte("broken"), answer(goodItem), "done", 1, 0, 0, 0, 0},
		{"fix", answer(goodItem, badItem), resolutions(fix(1, fixedItem)), "done", 2, 0, 0, 0, 0},
		{"fix unclassified", answer(goodItem, badItem), resolutions(fix(1, otherItem)), "partial", 1, 0, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, docs, work := batchExample(t)
			cfg.Task.Retries = 1
			prepareRun(t, cfg, docs, work)
			calls := 0
			candidate := filepath.Join(cfg.BaseDir, cfg.Output, "candidates", "REQ-PUMP-001.md")
			var before []byte
			r := fakeRunner(func(input []byte) ([]byte, error) {
				calls++
				if calls == 1 {
					return tc.first, nil
				}
				if bytes.Contains(tc.first, []byte(goodItem)) {
					before = readFile(t, candidate)
				} else if _, err := os.Stat(candidate); !os.IsNotExist(err) {
					t.Fatal("premature candidate", err)
				}
				retry := string(input)
				if tc.name == "broken first" {
					if strings.Contains(retry, "resolutions") || !strings.Contains(retry, "none_reason") {
						t.Fatal(retry)
					}
				} else if !strings.Contains(retry, `"resolutions"`) || !strings.Contains(retry, `"number":1`) ||
					!strings.Contains(retry, "실패 B") || strings.Contains(retry, "기준 압력") || strings.Contains(retry, "미정 C") {
					t.Fatal(retry)
				}
				return tc.second, nil
			})
			s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
			if err != nil || calls != 2 {
				t.Fatal(err, calls)
			}
			st := s.States[s.Orders[0].ID]
			if st.Phase != tc.phase || len(st.ItemIDs) != tc.saved || len(st.Rejected) != tc.pending ||
				len(st.Unclassified) != tc.unclassified || len(st.Withdrawn) != tc.withdrawn || len(st.Unrequested) != tc.extra ||
				s.Findings(false) != (tc.phase != "done") {
				t.Fatal(st)
			}
			if before != nil && !bytes.Equal(before, readFile(t, candidate)) {
				t.Fatal("first candidate changed")
			}
			if tc.pending > 0 && (st.Rejected[0].Title != "실패 B" || st.Rejected[0].Number != 1) {
				t.Fatal(st)
			}
			if tc.unclassified > 0 && st.Unclassified[0].Title != "미정 C" {
				t.Fatal(st)
			}
			for loc, want := range map[string]bool{"p1": tc.saved > 0, "p2": tc.saved == 2, "p3": tc.unclassified > 0} {
				unused := slices.ContainsFunc(s.UnusedBlocks, func(b UnusedBlock) bool { return b.Loc == loc })
				if slices.Contains(st.UsedLocs, loc) != want || unused == want {
					t.Fatal(loc, st)
				}
			}
		})
	}
}

func TestInvalidResolutionsStayOpen(t *testing.T) {
	cfg, doc, o := example(t)
	for _, entry := range []string{
		withdraw + "," + fix(1, goodItem), fix(1, goodItem) + `,{"number":1}`,
		`{"number":1,"action":"withdraw","reason":"  "}`, `{"number":1,"action":"withdraw","reason":null}`,
		`{"number":1,"action":"withdraw","reason":"ok","item":{}}`,
		`{"number":1,"action":"fix","item":null}`, `{"number":1,"action":"fix","reason":"ok"}`,
		`{"number":1,"action":"skip"}`, strings.Replace(withdraw, "1", `"1"`, 1),
		strings.Replace(withdraw, "1", "1.0", 1), strings.Replace(withdraw, "number", "Number", 1),
		strings.Replace(withdraw, "1", `1,"number":1`, 1),
		fix(1, strings.Replace(goodItem, "본문", `줄\r\n변환`, 1)),
	} {
		var st State
		st.checkAnswer(o, doc, cfg, answer(badItem, badItem))
		d := st.checkAnswer(o, doc, cfg, resolutions(entry))
		if len(d)+len(st.Withdrawn)+len(st.Unclassified) != 0 || len(st.Rejected) != 2 || len(st.Issues) == 0 {
			t.Fatalf("%s: %+v", entry, st)
		}
	}
}

func TestRetryResumeAndIntegrity(t *testing.T) {
	for _, change := range []string{"none", "result-1.txt", "order-3.md", "saving"} {
		t.Run(change, func(t *testing.T) {
			cfg, docs, work := batchExample(t)
			cfg.Task.Scope = "external"
			cfg.Task.AllowExternal = true
			prepareRun(t, cfg, docs, work)
			calls := 0
			r := fakeRunner(func(input []byte) ([]byte, error) {
				calls++
				switch calls {
				case 1:
					return answer(goodItem, badItem, badItem, otherItem), nil
				case 2:
					return resolutions(fix(1, fixedItem), fix(2, strings.Replace(badItem, "PUMP", "invalid", 1))), nil
				}
				if bytes.Contains(input, []byte(`"number":1`)) || !bytes.Contains(input, []byte(`"number":2`)) ||
					!bytes.Contains(input, []byte("unknown feature")) || bytes.Contains(input, []byte("실패 B")) {
					t.Fatal(string(input))
				}
				if calls == 3 {
					return nil, context.DeadlineExceeded
				}
				return resolutions(strings.Replace(withdraw, "1", "2", 1)), nil
			})
			s, err := Run(t.Context(), cfg, docs, work, r, 0, true)
			if err != nil || calls != 3 {
				t.Fatal(err, calls)
			}
			id := s.Orders[0].ID
			dir := filepath.Join(work, id)
			st := s.States[id]
			if st.Phase != "failed" || len(st.ItemIDs) != 2 || len(st.Rejected) != 1 || st.Rejected[0].Number != 2 || len(st.Unclassified) != 1 {
				t.Fatal(st)
			}
			switch change {
			case "saving":
				st.Phase = "saving"
				if err := writeJSON(filepath.Join(dir, "state.json"), st); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(cfg.BaseDir, cfg.Output, "candidates", st.ItemIDs[1]+".md")); err != nil {
					t.Fatal(err)
				}
			case "none":
			default:
				path := filepath.Join(dir, change)
				if err := writeFile(path, append(readFile(t, path), ' ')); err != nil {
					t.Fatal(err)
				}
			}
			s, err = Run(t.Context(), cfg, docs, work, r, 0, true)
			if change == "none" || change == "saving" {
				after := s.States[id]
				if err != nil || calls != 4 || !slices.Equal(after.ItemIDs, st.ItemIDs) || len(after.Rejected) != 0 ||
					len(after.Withdrawn) != 1 || after.Withdrawn[0].Number != 2 || len(after.Unclassified) != 1 || after.Phase != "partial" {
					t.Fatal(err, calls, after)
				}
			} else if err == nil || calls != 3 {
				t.Fatal("altered history", err, calls)
			}
		})
	}
}

func TestResumeSavingWithExhaustedIDs(t *testing.T) {
	cfg, docs, work := batchExample(t)
	prepareRun(t, cfg, docs, work)
	dir := filepath.Join(cfg.BaseDir, cfg.Output, "candidates")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(dir, "REQ-PUMP-998.md"), []byte("keep")); err != nil {
		t.Fatal(err)
	}
	r := fakeRunner(func([]byte) ([]byte, error) { return answer(goodItem, fixedItem), nil })
	s, err := Run(t.Context(), cfg, docs, work, r, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	id := s.Orders[0].ID
	st := s.States[id]
	if st.Phase != "partial" || len(st.ItemIDs) != 1 || len(st.Rejected) != 1 {
		t.Fatal(st)
	}
	st.Phase = "saving"
	if err := writeJSON(filepath.Join(work, id, "state.json"), st); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, st.ItemIDs[0]+".md")); err != nil {
		t.Fatal(err)
	}
	s, err = Run(t.Context(), cfg, docs, work, nil, 0, false)
	after := s.States[id]
	if err != nil || after.Phase != "partial" || !slices.Equal(after.ItemIDs, st.ItemIDs) || !slices.Equal(after.Rejected, st.Rejected) {
		t.Fatal(err, after)
	}
}
