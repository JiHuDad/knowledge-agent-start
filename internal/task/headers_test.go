package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kl/internal/ingest/confluence"
	"kl/internal/ingest/markdown"
	"kl/internal/model"
)

func TestT212NestedOrders(t *testing.T) {
	const body = `<table>
 <tr><th rowspan="2" scope="col">구분</th><th colspan="2">설정</th></tr>
 <tr><th>압력</th><th>온도</th></tr>
 <tr><th scope="row" rowspan="2">기동</th><td colspan="2">
 <ac:structured-macro ac:name="info"><ac:rich-text-body><p>확인</p></ac:rich-text-body></ac:structured-macro>
 <table><tr><th>내부</th></tr><tr><td>값</td></tr></table>
 </td></tr>
 <tr><td>8</td><td>9</td></tr>
 </table>
 <table><tr><td>분류</td><td>단위</td></tr><tr><td>유량</td><td>10</td></tr></table>`
	path := filepath.Join(t.TempDir(), "표 1.xhtml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := (confluence.Reader{}).Read(context.Background(), model.SourceRef{Path: "표 1.xhtml", Source: "docs"}, path)
	if err != nil || len(d.Cells) != 1 {
		t.Fatal(err, d)
	}
	s, _ := makeOrders(t, config(t, "{{blocks}}"), d)
	if len(s.Orders) < 2 || len(s.Skipped) > 0 {
		t.Fatal(s)
	}
	byText := map[string]OrderBlock{}
	for _, o := range s.Orders {
		for _, b := range o.Blocks {
			byText[b.Text] = b
		}
	}
	check := func(refs []HeaderRef, want string) {
		t.Helper()
		var texts []string
		for _, h := range refs {
			if h.Loc == "" {
				t.Fatal(h)
			}
			texts = append(texts, h.Text)
		}
		if strings.Join(texts, "/") != want {
			t.Fatalf("%v want %s", refs, want)
		}
	}
	check(byText["압력"].ColHeaders, "설정")
	check(byText["확인"].ColHeaders, "설정/압력/온도")
	check(byText["값"].ColHeaders, "설정/압력/온도/내부")
	check(byText["값"].RowHeaders, "기동")
	check(byText["9"].RowHeaders, "기동")
	check(byText["8"].ColHeaders, "설정/압력")
	check(byText["10"].FirstRow, "단위")
	check(byText["10"].FirstCol, "유량")
	check(byText["10"].ColHeaders, "")
}

func TestT212ReplacementAndLimit(t *testing.T) {
	cell := func(n, header, text string) model.Block {
		return model.Block{Loc: "body/tbl[1]/r[" + n + "]/c[1]", Kind: "table_cell", Header: header, Text: text}
	}
	d := document(cell("1", "col", "이전"), cell("2", "", "1"), cell("3", "col", "이후"), cell("4", "", "2"))
	cfg := config(t, "{{blocks}}")
	s, _ := makeOrders(t, cfg, d)
	last := s.Orders[len(s.Orders)-1].Blocks
	if h := last[len(last)-1].ColHeaders; len(h) != 1 || h[0].Text != "이후" {
		t.Fatal(last)
	}
	d = document(cell("1", "col", strings.Repeat("h", 390)), cell("2", "", strings.Repeat("v", 390)))
	s, _ = makeOrders(t, cfg, d)
	if len(s.Orders) != 1 || len(s.Orders[0].Blocks) != 1 || len(s.Skipped) != 1 || s.Skipped[0].Loc != d.Blocks[1].Loc || s.Skipped[0].Reason != "limit" {
		t.Fatal(s)
	}
	d.Blocks[0].Text = strings.Repeat("h", 2048)
	s, _ = makeOrders(t, cfg, d)
	if len(s.Orders) != 0 || len(s.Skipped) != 2 || s.Skipped[1].Reason != "limit" {
		t.Fatal(s)
	}
}

func TestT212MarkdownBlankAndSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "표.md")
	if err := os.WriteFile(path, []byte("| 비밀번호 |\n|---|\n| |\n| 제거대상 |\n\n| 공개 |\n|---|\n| 유지 |\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := (markdown.Reader{}).Read(context.Background(), model.SourceRef{Path: "표.md", Source: "docs"}, path)
	if err != nil || len(d.Blocks) != 5 || d.Blocks[2].Table != "L1" || d.Blocks[3].Table != "L6" {
		t.Fatal(err, d)
	}
	cfg := config(t, "{{blocks}}")
	for _, mode := range []string{"omit", "mask"} {
		cfg.Task.Scope, cfg.Task.SecretMode = "internal", mode
		s, inputs := makeOrders(t, cfg, d)
		raw := strings.Join(inputs, "")
		if strings.Contains(raw, "비밀번호") || strings.Contains(raw, "제거대상") || !strings.Contains(raw, "유지") || strings.Count(raw, "공개") != 2 {
			t.Fatal(raw)
		}
		if mode == "omit" && len(s.Skipped) != 3 || mode == "mask" && strings.Count(raw, "[가림:secret]") != 5 {
			t.Fatal(s, raw)
		}
	}
}
