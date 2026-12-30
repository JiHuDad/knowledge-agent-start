package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
)

func TestOmitAcrossParts(t *testing.T) {
	cfg := config(t, "{{blocks}}")
	cfg.Task.Mask = []string{"사번-[0-9]+"}
	cfg.Task.Scope = "internal"
	cfg.Task.SecretMode = "omit"
	cfg.Task.Retries = 1
	marker := "합성" + "제외값"
	doc := document()
	doc.Ref.Path = "목록.xlsx"
	for row := 1; row <= 20; row++ {
		value := marker
		if row == 17 {
			value = "**ＰＡＳＳ**ＷＯＲＤ"
		}
		doc.Blocks = append(doc.Blocks,
			model.Block{Loc: fmt.Sprintf("sheet[별도]/A%d", row), Kind: "cell", Text: strings.Repeat("안전", 12)},
			model.Block{Loc: fmt.Sprintf("sheet[목록]/A%d", row), Kind: "cell", Text: strings.Repeat("공개", 12)},
			model.Block{Loc: fmt.Sprintf("sheet[목록]/AA%d", row), Kind: "cell", Text: value})
	}
	doc.Blocks = append(doc.Blocks,
		model.Block{Loc: "sheet[별도]/AA17", Kind: "cell", Text: "별도", Headings: []string{"공개 제목", marker, "사번-123456", "pri_vate\u3000key"}},
		model.Block{Loc: "oversize", Text: strings.Repeat("한", 10000)})
	before, _ := documentHash(doc)
	work := filepath.Join(cfg.BaseDir, "작업")
	docs := []model.Document{doc}
	made, err := Make(cfg, docs, work)
	if err != nil || len(made.Orders) < 2 || len(made.Skipped) != 41 || made.Skipped[40].Loc != "oversize" {
		t.Fatal("incorrect split/omission/limit", err)
	}
	calls := 0
	runner := fakeRunner(func(input []byte) ([]byte, error) {
		calls++
		if bytes.Contains(input, []byte(marker)) || bytes.Contains(input, []byte("sheet[목록]")) {
			t.Fatal("secret sheet in prompt")
		}
		return []byte(`{"items":[],"none_reason":"없음"}`), nil
	})
	s, err := Run(t.Context(), cfg, docs, work, runner, 0, false)
	if err != nil || calls != len(made.Orders) || !s.Findings(false) || s.UnusedCount != 22 || s.UnusedBlocks[21].Loc != "oversize" {
		t.Fatal("wrong coverage", calls, err)
	}
	for _, st := range s.States {
		if st.Phase != "partial" {
			t.Fatal(st.Phase)
		}
	}
	if !slices.Equal(s.UnusedBlocks[20].Headings, []string{"공개 제목", "[가림:custom]"}) {
		t.Fatal("unsafe unused headings")
	}
	data, _ := json.Marshal(s)
	if bytes.Contains(data, []byte(marker)) {
		t.Fatal("secret sheet in summary")
	}
	if after, _ := documentHash(doc); before != after {
		t.Fatal("document mutated")
	}
}

func TestCSVWholeFileAndHeadings(t *testing.T) {
	cfg := config(t, "{{blocks}}")
	marker := "가상" + "비공개"
	header := []string{"대상", "열 이름"}
	doc := document(
		model.Block{Loc: "row[2]", Kind: "header", Text: strings.Join(header, "\t")},
		model.Block{Loc: "row[3]", Kind: "row", Text: marker + "\t공개", Headings: header},
		model.Block{Loc: "row[6]", Kind: "row", Text: "API Token\t" + marker, Headings: header},
		model.Block{Loc: "row[8]", Kind: "row", Text: marker + "\t유지", Headings: header})
	doc.Ref.Path = "목록.csv"
	s, _ := makeOrders(t, cfg, doc)
	if len(s.Orders) != 0 || len(s.Skipped) != 4 || len(s.UnusedBlocks) != 0 || s.UnusedCount != 0 || s.States[orderID(doc.Ref, 0)].Phase != "partial" {
		t.Fatal("expected a partial document without orders")
	}
	for i, sk := range s.Skipped {
		if sk.Loc != doc.Blocks[i].Loc || sk.Reason != "secret" {
			t.Fatal("incorrect CSV exclusion")
		}
	}
	raw, err := json.Marshal(s.Skipped[0])
	if err != nil || bytes.Contains(raw, []byte("sha256")) || bytes.Contains(raw, []byte("revision")) {
		t.Fatal("unexpected metadata in secret report", string(raw), err)
	}
	if !reflect.DeepEqual(UnusedBlocks(doc, nil, nil), s.UnusedBlocks) {
		t.Fatal("inconsistent coverage")
	}
	doc.Blocks[1].Text = "탭\t" + doc.Blocks[1].Text
	s, _ = makeOrders(t, cfg, doc)
	if len(s.Orders) != 0 || len(s.Skipped) != len(doc.Blocks) || s.UnusedCount != 0 {
		t.Fatal("ambiguous CSV exposed")
	}
	doc = document(
		model.Block{Loc: "row[1]", Kind: "header", Text: "id\tprivate\tkey"},
		model.Block{Loc: "row[2]", Kind: "row", Text: "admin\t" + marker, Headings: []string{"id", "private\tkey"}})
	if len(UnusedBlocks(doc, nil, nil)) != 0 {
		t.Fatal("literal tab inside sensitive CSV heading")
	}
}

func TestSecretOmissionAndSuccessfulAnswer(t *testing.T) {
	cfg, docs, work := batchExample(t)
	marker := "가상" + "제외값"
	docs[0].Blocks = append(docs[0].Blocks,
		model.Block{Loc: "p4", Kind: "list", Text: "passwd " + marker},
		model.Block{Loc: "p5", Text: "-----BEGIN " + "PRIVATE KEY-----"},
		model.Block{Loc: "p6", Text: marker},
		model.Block{Loc: "p7", Text: "-----END " + "PRIVATE KEY-----"})
	prepareRun(t, cfg, docs, work)
	s, err := Run(t.Context(), cfg, docs, work, fakeRunner(func(input []byte) ([]byte, error) {
		if bytes.Contains(input, []byte(marker)) {
			t.Fatal("PEM or list leak")
		}
		return answer(goodItem), nil
	}), 0, false)
	if err != nil || len(s.Orders) != 1 || len(s.Skipped) != 3 {
		t.Fatal("expected three omitted blocks", err)
	}
	st := s.States[s.Orders[0].ID]
	if st.Phase != "partial" || len(st.ItemIDs) != 1 || len(st.Issues) != 0 || len(st.UnusedBlocks) != 3 || st.UnusedBlocks[2].Text != "[가림:secret]" {
		t.Fatal("missing partial after successful save")
	}
	cfg.Task.SecretMode = "mask"
	cfg.Task.Scope = "external"
	if _, err = Make(cfg, docs, work); !errors.Is(err, ErrConfig) {
		t.Fatal("invalid direct config", err)
	}
}

func TestWholeContainerOmission(t *testing.T) {
	marker := "가상" + "병합값"
	for _, tc := range []struct {
		ext, before, label, after, safe string
	}{
		{"docx", "body/tbl[1]/r[1]/c[1]", "body/tbl[1]/r[2]/c[1]/tbl[2]/r[1]/c[1]", "body/tbl[1]/r[3]/c[3]", "body/tbl[10]/r[1]/c[1]"},
		{"xhtml", "body/tbl[1]/r[1]/c[1]/tbl[2]/r[1]/c[1]", "body/tbl[1]/r[2]/c[1]", "body/tbl[1]/r[3]/c[1]/tbl[3]/r[1]/c[1]", "body/tbl[2]/r[1]/c[1]"},
		{"pptx", "slide[1]/shape[1]/r[1]/c[1]", "slide[1]/shape[1]/r[2]/c[1]", "slide[1]/shape[1]/r[3]/c[3]", "slide[2]/shape[1]/r[1]/c[1]"},
		{"md", "L3-L3/c[1]", "L5-L5/c[2]", "L6-L6/c[3]", "L8-L8/c[1]"},
		{"xlsx", "sheet[표]/A1", "sheet[표]/B2", "sheet[표]/ZZ99", "sheet[표2]/B2"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			cfg := config(t, "{{blocks}}")
			for _, label := range []string{"API\nKey", "Private\nKey", "API<br>Key", "API<br/>Key", "비밀 번호", "pass\u00adword", "pass\u2060word", "비밀번호"} {
				doc := document(
					model.Block{Loc: tc.before, Text: marker},
					model.Block{Loc: tc.label, Text: label, RowSpan: 2, ColSpan: 2},
					model.Block{Loc: tc.after, Text: marker},
					model.Block{Loc: tc.safe, Text: "유지", Headings: []string{marker, label, "공개"}},
					model.Block{Loc: "body/p[1]", Text: "문단"},
				)
				doc.Ref.Path = "문서." + tc.ext
				s, inputs := makeOrders(t, cfg, doc)
				if len(s.Skipped) != 3 || len(inputs) != 1 || strings.Contains(inputs[0], marker) || s.UnusedCount != 2 || !reflect.DeepEqual(s.UnusedBlocks, UnusedBlocks(doc, nil, nil)) {
					t.Fatalf("wrong scope or leak for %q", label)
				}
				kept := s.Orders[0].Blocks
				if len(kept) != 2 || kept[0].Loc != tc.safe || kept[0].Text != "유지" || !slices.Equal(kept[0].Headings, []string{"공개"}) || kept[1].Text != "문단" {
					t.Fatalf("unrelated content changed for %q", label)
				}
			}
		})
	}
}

func TestCSVBySourceOrExtension(t *testing.T) {
	for _, path := range []string{"견본.CSV", "자료.txt"} {
		cfg := config(t, "{{blocks}}")
		if path == "자료.txt" {
			cfg.Sources[0].Type = "csv"
		}
		doc := document(model.Block{Loc: "first", Text: "가상" + "자료"}, model.Block{Loc: "second", Text: "private\nkey"})
		doc.Ref.Path = path
		s, _ := makeOrders(t, cfg, doc)
		if len(s.Orders) != 0 || s.UnusedCount != 0 || len(s.Skipped) != 2 || s.States[orderID(doc.Ref, 0)].Phase != "partial" {
			t.Fatal("incomplete CSV omission")
		}
	}
}
