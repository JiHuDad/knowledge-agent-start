package task

import (
	"testing"

	"kl/internal/model"
	"kl/internal/validate"
)

func TestExcludeCodeBySourceOrBlockKinds(t *testing.T) {
	cfg := config(t, "{{blocks}}")
	cfg.Sources = append(cfg.Sources, validate.SourceConfig{Name: "src", Format: "code", Path: "src"})
	plain := model.Block{Loc: "L1-L1", Kind: "paragraph", Text: "설명"}
	code := model.Block{Loc: "L2-L2", Kind: "code_function", Text: "int sample();"}
	bySource := document(plain)
	bySource.Ref.Source = "src"
	byKind := document(code, model.Block{Loc: "L3-L3", Kind: "code_other", Text: "// end"})
	byKind.Ref.Path = "old.json"
	mixed := document(plain, code)
	s, inputs := makeOrders(t, cfg, bySource, byKind, mixed)
	if len(inputs) != 1 || s.Orders[0].Ref != mixed.Ref || len(s.Skipped) != 2 || s.Statistics().States["skipped"] != 2 {
		t.Fatal(s)
	}
	for i, doc := range []model.Document{bySource, byKind} {
		if s.Skipped[i] != (Skipped{doc.Ref, "document", "not_applicable"}) {
			t.Error(s.Skipped)
		}
	}
}

func TestAmbiguousMacroStatistics(t *testing.T) {
	doc := model.Document{Ref: model.SourceRef{Path: "src/a.cpp"}, Status: "partial",
		Gaps: []model.Gap{{Loc: "L1-L2", Reason: "ambiguous_macro"}}}
	s := Summary{Read: CountRead(model.Report{Documents: []model.Document{doc}})}
	if stats := s.Statistics(); len(stats.Gaps) != 1 || stats.Gaps["ambiguous_macro"] != 1 {
		t.Fatal(stats.Gaps)
	}
}
