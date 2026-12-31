package trace

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Files returns the complete deterministic snapshot. The CLI owns path guards
// and atomic replacement. Even an empty candidate list is a YAML sequence.
func (r Result) Files() (map[string][]byte, error) {
	files := map[string][]byte{}
	for name, list := range map[string]any{"groups": r.Groups, "links": r.Links, "mismatches": r.Mismatches, "mentions": r.Mentions, "waived": r.Waived} {
		data, err := yaml.Marshal(list)
		if err != nil {
			return nil, err
		}
		files["candidates/"+name+".yaml"] = data
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	files["report.json"] = append(data, '\n')
	files["report.md"] = []byte(r.markdown())
	return files, nil
}

func (r Result) markdown() string {
	var b strings.Builder
	fmt.Fprintln(&b, "# 규칙 기반 추적 보고서")
	for _, key := range slices.Sorted(maps.Keys(r.Counts)) {
		fmt.Fprintf(&b, "\n- %s %d건", key, r.Counts[key])
	}
	section := func(title string) { fmt.Fprintf(&b, "\n\n## %s\n", title) }
	candidates := func(title string, list []Candidate) {
		section(title)
		for _, c := range list {
			var ends []string
			for _, end := range c.Ends {
				ends = append(ends, end.String())
			}
			fmt.Fprintf(&b, "\n- [%s] %s %s · %s · %s", c.Basis, c.ID, c.Type, strings.Join(ends, " → "), c.Reason)
			for _, ev := range c.Evidence {
				fmt.Fprintf(&b, " · %s:%s %s", ev.Source, ev.Path, ev.Loc)
			}
		}
	}
	section("원문 언급 (mentions)")
	for _, m := range r.Mentions {
		fmt.Fprintf(&b, "\n- %s %s · %s:%s %s · %s %s", m.IDType, m.ID, m.Source, m.Path, m.Loc, m.Context, m.Symbol)
	}
	section("비슷한 ID (similar_ids)")
	for _, s := range r.SimilarIDs {
		fmt.Fprintf(&b, "\n- `%s` · %s:%s %s", s.Token, s.Source, s.Path, s.Loc)
	}
	section("축약된 ID (abbreviated_ids)")
	for _, a := range r.AbbreviatedIDs {
		fmt.Fprintf(&b, "\n- `%s` (`%s`) · %s:%s %s", a.Token, a.Quote, a.Source, a.Path, a.Loc)
	}
	section("표 행 (table_rows)")
	for _, row := range r.TableRows {
		fmt.Fprintf(&b, "\n- %s:%s %s · %s", row.Source, row.Path, row.Loc, strings.Join(row.RowIDs, ", "))
	}
	section("조직 ID 인용 (org_refs)")
	for _, ref := range r.OrgRefs {
		fmt.Fprintf(&b, "\n- %s → %s · %s:%s %s", ref.Item, ref.OrgID, ref.Source, ref.Path, ref.Loc)
	}
	section("경고 (warnings)")
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "\n- %s · %s · %s", w.Type, w.Item, w.ID)
	}
	candidates("묶기", r.Groups)
	candidates("연결", r.Links)
	candidates("불일치 (근거 없는 코드 · 구현 없는 요구사항 포함)", r.Mismatches)
	candidates("예외로 확인됨 (waived)", r.Waived)
	section("미결정")
	for _, q := range r.Questions {
		fmt.Fprintf(&b, "\n- %s → %s (%s)", q.From, q.To, strings.Join(q.Choices, ", "))
	}
	audit := func(status string, decisions []Decision) {
		section("사람 확인 · " + status)
		for _, d := range decisions {
			fmt.Fprintf(&b, "\n- %s %s · %s · %s", d.ID, d.Decision, d.By, d.Date)
			if d.Reason != "" {
				fmt.Fprintf(&b, " · %s", d.Reason)
			}
		}
	}
	audit("accepted", r.Accepted)
	audit("rejected", r.Rejected)
	audit("recheck", r.Recheck)
	section("기능 미분류 (code_features)")
	for _, s := range r.Unmatched {
		fmt.Fprintf(&b, "\n- %s", s)
	}
	section("판정 안 함")
	for _, s := range r.NotEvaluated {
		fmt.Fprintf(&b, "\n- %s", s)
	}
	section("제외 항목")
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "\n- %s · %s", s.File, s.Reason)
	}
	return b.String() + "\n"
}
