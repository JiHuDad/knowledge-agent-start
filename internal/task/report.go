package task

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"kl/internal/model"
)

// Findings reports incomplete or unsuccessful work. A deliberate --limit
// leaves ready orders for a later run, which is not a failed extraction.
func (s Summary) Findings(checkOnly bool) bool {
	if len(s.Skipped) > 0 {
		return true
	}
	for _, st := range s.States {
		if st.Phase == "done" {
			continue
		}
		if st.Phase != "ready" || checkOnly || len(st.Issues) > 0 {
			return true
		}
	}
	return false
}

// Compute coverage once per source. Attribute each unused block only to the first owning part.
func (b *batch) coverage(docs []model.Document) error {
	s := &b.summary
	parts := make(map[model.SourceRef][]Order)
	for _, o := range s.Orders {
		if s.States[o.ID].Phase != "changed" {
			parts[o.Ref] = append(parts[o.Ref], o)
		}
	}
	for _, doc := range docs {
		orders := parts[doc.Ref]
		if len(orders) == 0 {
			continue
		}
		m, err := documentMask(b.cfg, doc.Ref)
		if err != nil {
			return err
		}
		owner := map[string]string{}
		used := map[string]bool{}
		for _, o := range orders {
			st := s.States[o.ID]
			for _, block := range o.Blocks {
				if owner[block.Loc] == "" {
					owner[block.Loc] = o.ID
				}
			}
			for _, loc := range st.UsedLocs {
				used[loc] = true
			}
			for _, u := range st.Unclassified {
				for _, e := range u.Evidence {
					used[e.Loc] = true
				}
			}
		}
		unused := unusedByLoc(doc.Ref, b.prepared[doc.Ref].blocks, used)
		s.UnusedBlocks = append(s.UnusedBlocks, unused...)
		perOrder := map[string][]UnusedBlock{}
		for _, block := range unused {
			loc, _ := m.Text(block.Loc)
			id := owner[loc]
			perOrder[id] = append(perOrder[id], block)
		}
		for _, o := range orders {
			st := s.States[o.ID]
			if !reflect.DeepEqual(st.UnusedBlocks, perOrder[o.ID]) {
				st.UnusedBlocks = perOrder[o.ID]
				if err := b.record(o.ID, st); err != nil {
					return err
				}
			}
		}
	}
	s.UnusedCount = len(s.UnusedBlocks)
	return nil
}

func (b *batch) report(docs []model.Document) error {
	if err := b.verifySaved(docs); err != nil {
		return err
	}
	if err := b.coverage(docs); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(b.work, "report.json"), b.summary); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(b.work, "report.md"), []byte(b.summary.markdown())); err != nil {
		return err
	}
	return writeJSON(filepath.Join(b.work, "summary.json"), b.summary.Statistics())
}

// A changed source cannot be used to recreate an interrupted write. Check
// against the bytes reserved before publication, including on subsequent runs.
func (b *batch) verifySaved(docs []model.Document) error {
	dir := filepath.Join(configPath(b.cfg, b.cfg.Output), "candidates")
	for _, o := range b.summary.Orders {
		st := b.summary.States[o.ID]
		if len(st.Reservations) == 0 {
			continue
		}
		legacy := slices.ContainsFunc(st.Reservations, func(r reservation) bool { return r.SHA256 == "" })
		if legacy && st.Phase != "changed" {
			b.recoverDigests(o, &st, docs)
		}
		var ids, reasons []string
		for _, r := range st.Reservations {
			if reason := r.problem(dir); reason != "" {
				if b.changed[key(o.Ref)] {
					reason += " (원본 또는 지시서 변경)"
				}
				reasons = append(reasons, r.ID+" "+reason)
			} else {
				ids = append(ids, r.ID)
			}
		}
		if !legacy && slices.Equal(ids, st.ItemIDs) && slices.Equal(reasons, st.Reprocess) {
			continue
		}
		st.ItemIDs, st.Reprocess = ids, reasons
		if len(reasons) > 0 && st.Phase != "saving" {
			st.Phase = "changed"
		}
		if err := b.record(o.ID, st); err != nil {
			return err
		}
	}
	return nil
}

func (r reservation) problem(dir string) string {
	if !filepath.IsLocal(r.ID) || strings.ContainsAny(r.ID, "/\\\x00") {
		return "잘못된 후보 ID"
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "후보 폴더 누락"
	}
	if err != nil || !info.IsDir() {
		return "후보 폴더 확인 실패"
	}
	data, err := readRegular(filepath.Join(dir, r.ID+".md"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "후보 파일 누락"
	case err != nil:
		return "후보 파일 확인 실패"
	case r.SHA256 == "":
		return "기준 해시 확인 불가"
	case digest(data) != r.SHA256:
		return "후보 파일 변경 (SHA-256 불일치)"
	}
	return ""
}

// Indented code keeps arbitrary document and answer text inert in Markdown.
func (s Summary) markdown() string {
	var out strings.Builder
	line := func(format string, args ...any) {
		v := strings.ReplaceAll(fmt.Sprintf(format, args...), "\r", "\n")
		fmt.Fprintf(&out, "    %s\n", strings.ReplaceAll(v, "\n", "\n    "))
	}
	out.WriteString("# 작업 보고서\n\n## 가림\n\n")
	for _, k := range slices.Sorted(maps.Keys(s.Masked)) {
		line("%s %d", k, s.Masked[k])
	}
	out.WriteString("\n## 건너뛴 원본\n\n")
	reported := make(map[string]bool)
	for _, skip := range s.Skipped {
		if id := orderID(skip.Ref, 0); s.States[id].Phase == "partial" && !reported[id] {
			line("%s/%s · partial", skip.Ref.Source, skip.Ref.Path)
			reported[id] = true
		}
		reason := skip.Reason
		if reason == "not_applicable" {
			reason += " (대상 아님)"
		}
		line("%s/%s %s %s", skip.Ref.Source, skip.Ref.Path, skip.Loc, reason)
	}
	for _, o := range s.Orders {
		st := s.States[o.ID]
		fmt.Fprintf(&out, "\n## %s · %s\n\n", o.ID, st.Phase)
		line("%s/%s (%d/%d) · 검사 %d회", o.Ref.Source, o.Ref.Path, o.Part, o.Parts, st.Attempts)
		if len(st.ItemIDs) > 0 {
			line("저장 ID %s", strings.Join(st.ItemIDs, ", "))
		}
		for _, reason := range st.Reprocess {
			line("재처리 필요 %s", reason)
		}
		if st.Failure != "" {
			line("CLI 실패 %s", st.Failure)
		}
		for _, v := range st.Issues {
			line("위반 %s %s", v.Code, v.Message)
		}
		for _, r := range st.Rejected {
			line("실패 항목 번호 %d (items[%d]) %s (%s/%s) %s", r.Number, r.Index, r.Title, r.Kind, r.Feature, r.Reason)
		}
		for _, w := range st.Withdrawn {
			line("철회 번호 %d %s %s", w.Number, w.Title, w.Reason)
		}
		for _, u := range st.Unrequested {
			line("번호 외 항목 (시도 %d, 항목 %d, 번호 %d) %s %s", u.Attempt, u.Index, u.Number, u.Title, u.Reason)
		}
		for _, u := range st.Unclassified {
			line("미분류 %s (%s/%s) %s\n%s", u.Title, u.Kind, u.Basis, u.Reason, u.Body)
			for _, e := range u.Evidence {
				line("근거 %s/%s %s %s %s", e.Source, e.Path, e.SHA256, e.Loc, e.Quote)
			}
		}
	}
	fmt.Fprintf(&out, "\n## 미사용 원문 조각 %d개\n\n", s.UnusedCount)
	for _, v := range s.UnusedBlocks {
		line("%s/%s %s [%s] %s\n%s", v.Source, v.Path, v.Loc, v.Kind, strings.Join(v.Headings, " > "), v.Text)
	}
	return out.String()
}
