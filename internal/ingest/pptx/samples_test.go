package pptx_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"kl/internal/ingest"
	"kl/internal/ingest/pptx"
	"kl/internal/model"
)

// difference는 설계 5절의 여섯 수다.
type difference struct{ missing, extra, text, place, unreported, wrong int }

func normalize(s string) string {
	s = norm.NFC.String(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' && space {
			continue
		}
		space = r == ' '
		b.WriteRune(r)
	}
	return b.String()
}

func compare(want, got model.Document) (d difference) {
	position := map[string]int{}
	for i, b := range got.Blocks {
		position[b.Loc] = i
	}
	matched := map[string]bool{}
	last := -1
	for _, w := range want.Blocks {
		i, ok := position[w.Loc]
		if !ok || matched[w.Loc] {
			d.missing++
			continue
		}
		matched[w.Loc] = true
		g := got.Blocks[i]
		if normalize(g.Text) != normalize(w.Text) || g.Kind != w.Kind || g.Language != w.Language || !slices.EqualFunc(g.Headings, w.Headings, func(x, y string) bool { return normalize(x) == normalize(y) }) {
			d.text++
		}
		if i < last || g.RowSpan != w.RowSpan || g.ColSpan != w.ColSpan || g.Hidden != w.Hidden ||
			g.ListDepth != w.ListDepth || !slices.Equal(g.ParagraphDepths, w.ParagraphDepths) {
			d.place++
		}
		last = i
	}
	d.extra = len(got.Blocks) - len(matched)
	open := map[string]int{}
	for _, g := range got.Gaps {
		open[g.Loc+"\x00"+g.Reason]++
	}
	for _, w := range want.Gaps {
		if key := w.Loc + "\x00" + w.Reason; open[key] > 0 {
			open[key]--
		} else {
			d.unreported++
		}
	}
	for _, n := range open {
		d.wrong += n
	}
	return d
}

func expected(t *testing.T, name string) model.Document {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + " 발표.json")
	if err != nil {
		t.Fatal(err)
	}
	var d model.Document
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSamples(t *testing.T) {
	for name, makeParts := range map[string]func() map[string]string{"정상": ordered, "복합": mixed, "손상": broken} {
		t.Run(name, func(t *testing.T) {
			path := "testdata/" + name + " 발표.pptx"
			want := expected(t, name)
			doc, err := (pptx.Reader{}).Read(context.Background(), model.SourceRef{Source: "docs", Path: path}, path)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := ingest.Encode(doc)
			if err != nil {
				t.Fatal(err)
			}
			var got model.Document
			if err := json.Unmarshal(saved, &got); err != nil {
				t.Fatal(err)
			}
			diff := compare(want, got)
			t.Logf("빠짐 / 더 나옴 / 글자 다름 / 위치 다름 / 보고 안 된 누락 / 잘못된 누락 = %+v", diff)
			if diff != (difference{}) || got.Status != want.Status || !maps.Equal(got.Ignored, want.Ignored) || got.Title != want.Title ||
				!slices.Equal(got.SourceValues, want.SourceValues) || got.Ref != doc.Ref {
				t.Fatalf("%s", saved)
			}
			if want.Trace == nil && got.Trace != nil || want.Trace != nil && (got.Trace == nil || got.Trace.Elements != want.Trace.Elements || got.Trace.Texts != want.Trace.Texts || got.Trace.Attributes != want.Trace.Attributes) {
				t.Fatalf("trace=%+v", got.Trace)
			}
			for i, b := range want.Blocks {
				if b.Text != got.Blocks[i].Text {
					t.Fatal("원문 공백", got.Blocks[i])
				}
			}
			for _, w := range want.Gaps {
				if !slices.ContainsFunc(got.Gaps, func(g model.Gap) bool {
					return w.Loc == g.Loc && w.Reason == g.Reason && (g.Detail == w.Detail || w.Reason == "corrupt" && strings.HasPrefix(g.Detail, w.Detail))
				}) {
					t.Fatalf("누락 원문 %+v / %+v", w, got.Gaps)
				}
			}
			if got.Status != "failed" {
				everyText(t, path, got)
			}
			if diff := compare(want, read(t, makeParts())); diff != (difference{}) {
				t.Fatal("합성 입력", diff)
			}
		})
	}
}

// 변환기·추적 코드와 별개로 원본 a:t를 모두 읽고 저장된 본문 또는 누락에서 한 번씩 소진한다.
func everyText(t *testing.T, path string, d model.Document) {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var output []string
	for _, b := range d.Blocks {
		output = append(output, b.Text)
	}
	for _, g := range d.Gaps {
		output = append(output, g.Detail)
	}
	count := 0
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		dec := xml.NewDecoder(r)
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			start, ok := tok.(xml.StartElement)
			if !ok || start.Name.Local != "t" || start.Name.Space != "http://schemas.openxmlformats.org/drawingml/2006/main" {
				continue
			}
			var value string
			if err := dec.DecodeElement(&value, &start); err != nil {
				t.Fatal(err)
			}
			count++
			found := false
			for i, s := range output {
				if before, after, ok := strings.Cut(s, value); ok {
					output[i] = before + "\x00" + after
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: 보존되지 않은 a:t %q", f.Name, value)
			}
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if count == 0 {
		t.Fatal("대조 대상 없음")
	}
}

func TestComparatorRejects(t *testing.T) {
	want := expected(t, "복합")
	for name, change := range map[string]func(*model.Document){
		"블록 삭제": func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"글자 변경": func(d *model.Document) { d.Blocks[0].Text = "점갑" },
		"누락 삭제": func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"위치 변경": func(d *model.Document) { d.Blocks[1].Loc = "slide[1]" },
		"순서 변경": func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
		"숨김 변경": func(d *model.Document) { d.Blocks[0].Hidden = true },
		"앞 공백":  func(d *model.Document) { d.Blocks[1].Text = "링크 글 " },
	} {
		got := expected(t, "복합")
		change(&got)
		if compare(want, got) == (difference{}) {
			t.Error(name)
		}
	}
	if normalize("  가\r\n나\r") != " 가\n나\n" {
		t.Error("정규화")
	}
}
