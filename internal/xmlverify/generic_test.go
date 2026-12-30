package xmlverify_test

// 특정 형식 없이 확인 기반을 시험한다. 원본 단위는 줄 단위 글에서 직접 만든다.

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

const (
	leading = "  앞뒤 공백\t "
	special = `<a b="1">&amp; 'q' C:\폴더 이름\파일 😀` + "\n둘째 줄"
)

// lines는 가상의 줄 단위 원본이다. L1, L2는 블록, L3은 읽지 못하는 줄이다.
func lines() ([]xmlverify.Unit, xmlverify.Expectation, model.Document) {
	units := []xmlverify.Unit{
		{ID: "L1", Kind: xmlverify.Element, Element: "L1"},
		{ID: "L1/text", Kind: xmlverify.Text, Element: "L1", Value: "첫 줄"},
		{ID: "L2", Kind: xmlverify.Element, Element: "L2"},
		{ID: "L2/text", Kind: xmlverify.Text, Element: "L2", Value: "첫 줄"},
		{ID: "L3", Kind: xmlverify.Element, Element: "L3"},
		{ID: "L3/@src", Kind: xmlverify.Attribute, Element: "L3", Value: " 그림 1.png "},
	}
	values := []model.SourceValue{{Source: "L1/@a", Value: leading}, {Source: "L2/@b", Value: special}, {Source: "L3/@src", Value: " 그림 1.png "}}
	want := xmlverify.Expectation{
		Values:    values,
		Container: map[string]string{"L1": "L1", "L2": "L2", "L3": "L3"},
		MayHandle: map[string]bool{"L1": true, "L2": true},
		Emit:      []string{"L1/text", "L2/text"},
	}
	doc := model.Document{
		Status:       "partial",
		SourceValues: slices.Clone(values),
		Blocks:       []model.Block{{Loc: "L1", Kind: "paragraph", Text: "첫 줄"}, {Loc: "L2", Kind: "paragraph", Text: "첫 줄"}},
		Gaps:         []model.Gap{{Loc: "L3", Reason: "image", Detail: " 그림 1.png ", Sources: []string{"L3", "L3/@src"}}},
		Ignored:      map[string]int{},
	}
	doc.Trace = xmlverify.Tally(units, doc.Gaps, true)
	return units, want, doc
}

func marshal(t *testing.T, doc model.Document) []byte {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var tampers = map[string]func(*model.Document){
	"앞 공백 절단":  func(d *model.Document) { d.SourceValues[0].Value = strings.TrimLeft(leading, " ") },
	"뒤 공백 절단":  func(d *model.Document) { d.SourceValues[0].Value = strings.TrimRight(leading, " \t") },
	"특수문자 변경":  func(d *model.Document) { d.SourceValues[1].Value = strings.ReplaceAll(special, "&amp;", "&") },
	"값 순서":     func(d *model.Document) { d.SourceValues[0], d.SourceValues[1] = d.SourceValues[1], d.SourceValues[0] },
	"값 출처":     func(d *model.Document) { d.SourceValues[0].Source = "L2/@a" },
	"값 삭제":     func(d *model.Document) { d.SourceValues = d.SourceValues[1:] },
	"값 추가":     func(d *model.Document) { d.SourceValues = append(d.SourceValues, model.SourceValue{}) },
	"누락 삭제":    func(d *model.Document) { d.Gaps = []model.Gap{} },
	"ok 위장":    func(d *model.Document) { d.Status = "ok" },
	"없는 출처":    func(d *model.Document) { d.Gaps[0].Sources = append(d.Gaps[0].Sources, "L9") },
	"누락 속성 값":  func(d *model.Document) { d.Gaps[0].Detail = "다른 값" },
	"누락 위치":    func(d *model.Document) { d.Gaps[0].Loc = "L2" },
	"블록 삭제":    func(d *model.Document) { d.Blocks = d.Blocks[1:] },
	"블록 글자":    func(d *model.Document) { d.Blocks[0].Text = "첫" },
	"처리 합계":    func(d *model.Document) { d.Trace.Texts.Total++ },
	"단위 목록 순서": func(d *model.Document) { slices.Reverse(d.Trace.Units) },
	"합계 삭제":    func(d *model.Document) { d.Trace = nil },
}

func TestCheckWithoutFormat(t *testing.T) {
	units, want, doc := lines()
	if p := xmlverify.Check(units, want, marshal(t, doc)); len(p) != 0 {
		t.Fatalf("원본 결과 거부: %q", p)
	}
	if doc.Trace.Elements != (model.Count{Total: 3, Handled: 2, Reported: 1}) ||
		doc.Trace.Attributes != (model.Count{Total: 1, Reported: 1}) {
		t.Errorf("합계: %+v", doc.Trace)
	}
	for name, change := range tampers {
		units, want, doc := lines()
		change(&doc)
		if len(xmlverify.Check(units, want, marshal(t, doc))) == 0 {
			t.Errorf("%s: 통과", name)
		}
	}
}

// Compare는 따로 계산한 기대 문서와 하나라도 다르면 거부한다.
func TestCompare(t *testing.T) {
	_, _, want := lines()
	if err := xmlverify.Compare(marshal(t, want), want); err != nil {
		t.Fatal(err)
	}
	for name, change := range tampers {
		_, _, doc := lines()
		change(&doc)
		if xmlverify.Compare(marshal(t, doc), want) == nil {
			t.Errorf("%s: 통과", name)
		}
	}
	good := string(marshal(t, want))
	for name, bad := range map[string]string{
		"빈 파일": "", "잘림": good[:len(good)/2], "뒤 내용": good + "{}", "모르는 키": `{"x":1,` + good[1:],
		"대소문자만 다른 키": strings.Replace(good, `"status"`, `"Status"`, 1),
		"깨진 바이트":     strings.Replace(good, "첫 줄", "첫\xff줄", 1),
	} {
		if xmlverify.Compare([]byte(bad), want) == nil {
			t.Errorf("%s: 통과", name)
		}
	}
}

// samples의 손으로 적은 정답은 엄격한 읽기를 통과하고, 한 곳만 바꿔도 거부된다.
func TestCompareSamples(t *testing.T) {
	files, err := filepath.Glob("../../samples/a/expected/read/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		saved, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want, err := xmlverify.Decode(saved)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if err := xmlverify.Compare(saved, want); err != nil {
			t.Errorf("%s: %v", file, err)
		}
		changed := want
		changed.Ref.Path += " "
		if xmlverify.Compare(saved, changed) == nil {
			t.Errorf("%s: 바뀐 기대값 통과", file)
		}
	}
}

func TestParseOptions(t *testing.T) {
	if _, err := xmlverify.Parse([]byte(`<p>&nbsp;</p>`)); err == nil {
		t.Error("지정하지 않은 개체 허용")
	}
	root, err := xmlverify.ParseWith([]byte(`<x:p xmlns:x="urn:example" k=" v ">&nbsp;</x:p>`),
		xmlverify.Options{Entity: xml.HTMLEntity, Name: func(n xml.Name) string { return n.Local }})
	if err != nil || root.Kids[0].Name != "p" || root.Kids[0].Attrs["k"] != " v " || root.Kids[0].Content != "\u00a0" {
		t.Fatal(root, err)
	}
	if _, err := xmlverify.Parse([]byte(`<!DOCTYPE x><p/>`)); !errors.Is(err, xmlverify.ErrDirective) {
		t.Error(err)
	}
	if _, err := xmlverify.ParseLimited([]byte(`<a><b><c/></b></a>`), 2); !errors.Is(err, xmlverify.ErrDepth) {
		t.Error(err)
	}
}

func TestReadFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "원본 폴더")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "문서 1.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := xmlverify.ReadFile(path, 3); err != nil || string(b) != "abc" {
		t.Error(b, err)
	}
	if _, err := xmlverify.ReadFile(path, 2); !errors.Is(err, xmlverify.ErrTooLarge) {
		t.Error(err)
	}
	if _, err := xmlverify.ReadFile(dir, 3); !errors.Is(err, xmlverify.ErrNotPlain) {
		t.Error(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Skip("링크를 만들 수 없음:", err)
	}
	if _, err := xmlverify.ReadFile(link, 3); !errors.Is(err, xmlverify.ErrNotPlain) {
		t.Error(err)
	}
}
