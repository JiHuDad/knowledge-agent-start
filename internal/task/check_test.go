package task

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/validate"
)

const goodItem = `{"kind":"requirement","feature":"PUMP","title":"기준 압력","basis":"fact","evidence":[{"loc":"p1","quote":"압력 기준값"}],"body":"본문"}`

func answer(items ...string) []byte {
	return []byte(`{"items":[` + strings.Join(items, ",") + `],"none_reason":""}`)
}

func example(t *testing.T) (*validate.Config, model.Document, Order) {
	t.Helper()
	cfg := config(t, "{{blocks}}")
	doc := document(
		model.Block{Loc: "p1", Text: "압력 기준값 12.3 bar. Bearer " + "hidden123"},
		model.Block{Loc: "p2", Text: "온도 한계값", Headings: []string{"온도"}, Kind: "paragraph"},
		model.Block{Loc: "p3", Text: "압력"},
	)
	s, _ := makeOrders(t, cfg, doc)
	if len(s.Orders) != 1 {
		t.Fatal(s)
	}
	return cfg, doc, s.Orders[0]
}

func TestCheckPartial(t *testing.T) {
	cfg, doc, o := example(t)
	bad := strings.NewReplacer("p1", "p2", "기준 압력", "실패 항목").Replace(goodItem)
	d, u, r, v := Check(o, doc, cfg, answer(goodItem, bad))
	if len(d) != 1 || len(u) != 0 || len(v) != 1 || len(r) != 1 || r[0].Index != 2 || r[0].Title != "실패 항목" || !strings.Contains(r[0].Reason, "quote") {
		t.Fatalf("drafts=%+v unclassified=%v rejected=%+v issues=%v", d, u, r, v)
	}
	want := []UnusedBlock{
		{doc.Ref.Source, doc.Ref.Path, "p2", "paragraph", "온도 한계값", []string{"온도"}},
		{doc.Ref.Source, doc.Ref.Path, "p3", "", "압력", nil},
	}
	if unused := UnusedBlocks(doc, d, u); !reflect.DeepEqual(unused, want) {
		t.Fatalf("unused %+v", unused)
	}
	id, data, err := d[0].candidate(cfg, doc, 42)
	if err != nil || id != "REQ-PUMP-042" {
		t.Fatalf("candidate %s %v", id, err)
	}
	item, issues := validate.ParseItem(id+".md", data, cfg)
	if len(issues) > 0 || len(item.Links) != 0 || item.VerificationStatus != "unverified_candidate" || item.Evidence[0].SHA256 != doc.Ref.SHA256 ||
		len(validate.ValidateAgainstDocuments([]*validate.Item{item}, []model.Document{doc})) > 0 {
		t.Fatalf("roundtrip %+v %v", item, issues)
	}
}

func TestCheckUnclassified(t *testing.T) {
	cfg, doc, o := example(t)
	cfg.IDs = "{num:999999999}" // unclassified items must not even try to generate an ID.
	d, u, r, v := Check(o, doc, cfg, answer(strings.ReplaceAll(goodItem, "PUMP", "미분류")))
	if len(d) != 0 || len(u) != 1 || len(r) != 0 || len(v) != 0 || u[0].Reason == "" || u[0].Body != "본문" || u[0].Evidence[0].Loc != "p1" {
		t.Fatalf("unexpected %v %+v %v %v", d, u, r, v)
	}
	if len(UnusedBlocks(doc, d, u)) != 2 {
		t.Fatal("lost unclassified citation")
	}
}

func TestCheckInvalidEnvelope(t *testing.T) {
	cfg, doc, o := example(t)
	valid := string(answer(goodItem))
	fence := "```json\n" + valid + "\n```"
	for _, bad := range []string{
		"", "\xff", " ", valid[:len(valid)-1], "답\n" + valid, valid + "\n설명", valid + valid, valid + " null",
		strings.Replace(valid, `"none_reason":""`, `"none_reason":"모순"`, 1),
		string(answer(goodItem, strings.Replace(goodItem, `"title":`, `"title":"중복","title":`, 1))),
		string(answer(goodItem, strings.Replace(goodItem, `"loc":`, `"loc":"absent","l\u006fc":`, 1))),
		string(answer(goodItem, strings.Replace(goodItem, `"quote":`, `"quote":"온도 한계값","quote":`, 1))),
		"null", `{"items":[]}`, `{"items":[],"none_reason":" "}`, `{"items":null,"none_reason":"없음"}`,
		`{"items":[],"none_reason":null}`, `{"items":[],"none_reason":"없음","extra":1}`,
		strings.Replace(valid, `"items"`, `"items":[],"\u0069tems"`, 1),
		strings.Replace(valid, `"items"`, `"ITEMS"`, 1), strings.Replace(valid, "본문", "\xff", 1),
		valid + "\n" + fence, fence + "\n" + valid, fence + "\n" + fence,
		"```\n" + valid + "\n```", "```json\n" + valid, "```json\n" + valid + " text\n```",
	} {
		d, u, _, v := Check(o, doc, cfg, []byte(bad))
		if len(d)+len(u) > 0 || len(v) == 0 {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, good := range []string{valid, fence, "결과\n" + fence + "\n끝", strings.ReplaceAll(fence, "\n", "\r\n")} {
		d, _, _, v := Check(o, doc, cfg, []byte(good))
		if len(d) != 1 || len(v) > 0 {
			t.Errorf("rejected %q: %v", good, v)
		}
	}
	if d, u, r, v := Check(o, doc, cfg, []byte(`{"items":[],"none_reason":"자료 없음"}`)); len(d)+len(u)+len(r)+len(v) != 0 {
		t.Fatal(v)
	}
}

func TestCheckRejectsItemViolations(t *testing.T) {
	cfg, doc, o := example(t)
	for _, tc := range []struct{ old, replacement string }{
		{"p1", "absent"}, {"p1", "p2"}, {"압력 기준값", "온도 한계값"}, {"압력 기준값", "압력 기준갑"},
		{"압력 기준값", "압력  기준값"}, {"압력 기준값", "hidden123"}, {"압력 기준값", "[가림:secret]"},
		{"압력 기준값", "압력"}, {"압력 기준값", "."}, {"압력 기준값", "12.3 "}, {"압력 기준값", ""},
		{"PUMP", "OTHER"}, {"requirement", "invalid"}, {"fact", "verified"}, {"기준 압력", " "},
		{`"title":`, `"Title":`},
		{`"body":"본문"`, `"id":"injected"`}, {`,"body":"본문"`, ``}, {`"본문"`, `null`},
		{`"loc":"p1",`, ``}, {`"loc":`, `"path":"elsewhere","loc":`}, {`"p1"`, `null`},
		{`[{"loc":"p1","quote":"압력 기준값"}]`, `[]`}, {`[{"loc":"p1","quote":"압력 기준값"}]`, `null`},
		{"본문", `줄\r\n변환`}, // ParseItem normalizes CRLF. Round trip must detect the change.
	} {
		bad := strings.Replace(goodItem, tc.old, tc.replacement, 1)
		d, u, r, v := Check(o, doc, cfg, answer(bad))
		if len(d)+len(u) != 0 || len(r) != 1 || r[0].Reason == "" || len(v) == 0 {
			t.Errorf("accepted %q or missing reason: %v %v", bad, r, v)
		}
	}
	o.Blocks = o.Blocks[1:]
	if d, _, r, v := Check(o, doc, cfg, answer(goodItem)); len(d) != 0 || len(r) != 1 || len(v) == 0 {
		t.Fatal("accepted loc outside part")
	}
}

func TestCheckBasisAndQuotes(t *testing.T) {
	cfg, doc, o := example(t)
	noEvidence := strings.Replace(goodItem, `[{"loc":"p1","quote":"압력 기준값"}]`, `[]`, 1)
	unknown := strings.Replace(noEvidence, "fact", "unknown", 1)
	for _, good := range []string{
		strings.NewReplacer("p1", "p3", "압력 기준값", "압력").Replace(goodItem),
		strings.Replace(goodItem, "압력 기준값", "12.3 b", 1),
		strings.Replace(goodItem, "fact", "hypothesis", 1), unknown,
		strings.Replace(goodItem, "기준 압력", `\n---\nid: OTHER\n끝`, 1),
	} {
		d, _, _, v := Check(o, doc, cfg, answer(good))
		if len(d) != 1 || len(v) != 0 {
			t.Errorf("rejected %q: %v", good, v)
		}
	}
	for _, bad := range []string{strings.Replace(unknown, "본문", " ", 1), strings.Replace(noEvidence, "fact", "hypothesis", 1)} {
		if d, _, r, v := Check(o, doc, cfg, answer(bad)); len(d) != 0 || len(r) != 1 || len(v) == 0 {
			t.Error("basis violation accepted")
		}
	}
}

func TestCheckSourceAndRoundTrip(t *testing.T) {
	cfg, doc, o := example(t)
	doc.Ref.SHA256 = strings.Repeat("b", 64)
	if _, _, _, issues := Check(o, doc, cfg, answer(goodItem)); len(issues) == 0 {
		t.Fatal("changed document")
	}
	for _, path := range []string{`C:\원본\파일.md`, "../이탈", "/absolute"} {
		doc.Ref.Path = path
		if d, _, r, v := Check(Order{Blocks: o.Blocks}, doc, cfg, answer(goodItem)); len(d) != 0 || len(r) != 1 || len(v) == 0 {
			t.Errorf("accepted %q", path)
		}
	}
	doc = document(model.Block{Loc: "sheet[mail@example.org]/A1", Text: "압력 기준값 [가림:email]"})
	s, _ := makeOrders(t, cfg, doc)
	raw := strings.Replace(goodItem, "p1", "sheet[[가림:email]]/A1", 1)
	d, _, _, v := Check(s.Orders[0], doc, cfg, answer(raw))
	if len(v) != 0 || len(d) != 1 || d[0].Evidence[0].Loc != doc.Blocks[0].Loc {
		t.Fatalf("masked loc: %v", v)
	}
	bad := strings.Replace(raw, "압력 기준값", "압력 기준값 [가림:email]", 1)
	if _, _, r, _ := Check(s.Orders[0], doc, cfg, answer(bad)); len(r) != 1 {
		t.Fatal("literal marker in both blocks accepted")
	}
}

func TestCheckJSONTypes(t *testing.T) {
	cfg, doc, o := example(t)
	var value map[string]any
	if err := json.Unmarshal([]byte(goodItem), &value); err != nil {
		t.Fatal(err)
	}
	for k := range value {
		original := value[k]
		value[k] = nil
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		d, _, r, v := Check(o, doc, cfg, answer(goodItem, string(data)))
		if len(d) != 1 || len(r) != 1 || len(v) != 1 {
			t.Errorf("null %s affected sibling or accepted", k)
		}
		value[k] = original
	}
}

func TestCheckHorizontalSpaces(t *testing.T) {
	cfg := config(t, "{{blocks}}")
	for _, sep := range []string{"\u00a0", "\u2009", "\u202f", "\u3000", "\t"} {
		original := "압력 10" + sep + "bar 초과"
		doc := document(model.Block{Loc: "p1", Text: "앞\u2002문장 " + original + " 뒷문장"})
		s, _ := makeOrders(t, cfg, doc)
		for _, space := range []string{" ", "  ", "", "\n", "\r", "\u2028", "x"} {
			quote, _ := json.Marshal("압력 10" + space + "bar 초과")
			raw := strings.Replace(goodItem, `"압력 기준값"`, string(quote), 1)
			d, _, r, v := Check(s.Orders[0], doc, cfg, answer(raw))
			if space == " " {
				if len(d) != 1 || len(v) != 0 || d[0].Evidence[0].Quote != original {
					t.Fatalf("separator %q: drafts=%+v issues=%v", sep, d, v)
				}
			} else if len(d) != 0 || len(r) != 1 || !strings.Contains(r[0].Reason, "quote") {
				t.Fatalf("accepted %q instead of %q: %+v", space, sep, d)
			}
		}
	}
}

func TestCheckSpacesStillRequiresUnmaskedMatch(t *testing.T) {
	cfg := config(t, "{{blocks}}")
	cfg.Task.Mask = []string{"10\u00a0bar"}
	doc := document(model.Block{Loc: "p1", Text: "압력 10\u00a0bar 초과"})
	s, _ := makeOrders(t, cfg, doc)
	raw := strings.Replace(goodItem, "압력 기준값", "압력 10 bar 초과", 1)
	if d, _, r, _ := Check(s.Orders[0], doc, cfg, answer(raw)); len(d) != 0 || len(r) != 1 {
		t.Fatal("accepted masked quote", d)
	}
}
