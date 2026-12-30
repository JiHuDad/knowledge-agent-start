package ingest_test

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kl/internal/ingest"
	"kl/internal/ingest/track"
	"kl/internal/model"
	"kl/internal/xmlverify"
)

// 가상의 XML 형식 <n k="..">글</n>을 변환기 쪽(track)과 확인 쪽(xmlverify)이 따로 읽는다.
func convert(t *testing.T, source []byte) model.Document {
	t.Helper()
	doc := model.Document{Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}, Status: "ok"}
	root, _, err := track.Parse(context.Background(), source, doc.Ignored, track.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc.SourceValues = track.Values(root, nil)
	for i, n := range root.Kids {
		loc := "body/p[" + strconv.Itoa(i+1) + "]"
		if n.Name == "n" {
			doc.Blocks = append(doc.Blocks, model.Block{Loc: loc, Kind: "paragraph", Text: n.Kids[0].Text})
		} else {
			track.AddGap(&doc, "body", "unknown_element", n.Name, track.Deep(n, nil)...)
			doc.Status = "partial"
		}
	}
	// 블록에 못 담는 속성은 누락이다.
	track.Sweep(root, "body", nil, doc.Gaps, func(_ *track.Node, loc, shown string, c []track.Claim) {
		track.AddGap(&doc, loc, "unsupported", shown, c...)
		doc.Status = "partial"
	})
	doc.Trace = track.Tally(track.Claims(root, nil), doc.Gaps, true)
	return doc
}

func verify(source, saved []byte) error {
	root, err := xmlverify.Parse(source)
	if err != nil {
		return err
	}
	want := xmlverify.Expectation{Container: map[string]string{"": "body"}, MayHandle: map[string]bool{}}
	for _, n := range root.Kids {
		want.Container[n.ID] = "body"
		for _, k := range n.AttrOrder {
			want.Values = append(want.Values, model.SourceValue{Source: n.ID + "/@" + k, Value: n.Attrs[k]})
		}
		if n.Name == "n" {
			want.MayHandle[n.ID] = true
			want.Emit = append(want.Emit, n.Kids[0].ID)
		}
	}
	none := func(string, string) bool { return false }
	if p := xmlverify.Check(xmlverify.Units(root, none), want, saved); len(p) != 0 {
		return errors.New(strings.Join(p, "; "))
	}
	return nil
}

const synthetic = `<n>C:\폴더 이름\파일 &lt;&amp;&gt;</n><x k="  앞뒤  ">모름</x><n k="둘 ">끝</n>`

func TestWriteAndVerify(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "결과 폴더")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "문서 1.json")
	source := []byte(synthetic)
	doc := convert(t, source)
	if _, err := ingest.Write(out, doc, func(b []byte) error { return verify(source, b) }); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	// 원본 값의 공백과 특수문자, 순서가 저장 바이트에 그대로 남는다.
	got, err := xmlverify.Decode(saved)
	want := []model.SourceValue{{Source: "/x[1]/@k", Value: "  앞뒤  "}, {Source: "/n[2]/@k", Value: "둘 "}}
	if err != nil || !slices.Equal(got.SourceValues, want) || !strings.Contains(string(saved), "<&>") {
		t.Errorf("%v %s", err, saved)
	}
	for name, pair := range map[string][2]string{
		"공백 절단": {`"  앞뒤  "`, `"앞뒤"`}, "특수문자": {"<&>", "<>"}, "합계": {`"total": 3`, `"total": 2`},
		"상태": {`"partial"`, `"ok"`}, "블록": {`"끝"`, `"끗"`},
	} {
		changed := strings.Replace(string(saved), pair[0], pair[1], 1)
		if changed == string(saved) || verify(source, []byte(changed)) == nil {
			t.Errorf("%s: 변조 통과", name)
		}
	}

	// 저장 뒤 확인에 실패하면 파일도 failed가 된다.
	bad := convert(t, source)
	bad.Blocks = bad.Blocks[1:]
	bad, err = ingest.Write(out, bad, func(b []byte) error { return verify(source, b) })
	saved, readErr := os.ReadFile(out)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if got, decodeErr := xmlverify.Decode(saved); err == nil || bad.Status != "failed" || decodeErr != nil || got.Status != "failed" {
		t.Errorf("%v %v %s", err, decodeErr, saved)
	}
	if _, err := ingest.Write(out, doc, nil); err == nil {
		t.Error("확인 없이 저장")
	}
}

func TestReadAndGuard(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "원본 폴더")
	attachments := filepath.Join(dir, "첨부 파일")
	if err := os.MkdirAll(attachments, 0o700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dir, "문서 1.json")
	if err := os.WriteFile(original, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ingest.ReadFile(original, 3); err != nil || string(b) != "abc" {
		t.Error(b, err)
	}
	if _, err := ingest.ReadFile(original, 2); !errors.Is(err, ingest.ErrTooLarge) {
		t.Error(err)
	}
	if _, err := ingest.ReadFile(dir, 3); !errors.Is(err, ingest.ErrNotPlain) {
		t.Error(err)
	}
	files, dirs := []string{original, filepath.Join(dir, "없음")}, []string{attachments, filepath.Join(dir, "없음")}
	for _, out := range []string{original, filepath.Join(attachments, "a.json"), filepath.Join(dir, "a.txt")} {
		if ingest.GuardOutput(out, files, dirs) == nil {
			t.Errorf("%s: 허용", out)
		}
	}
	if err := ingest.GuardOutput(filepath.Join(dir, "결과.json"), files, dirs); err != nil {
		t.Error(err)
	}
	// 링크 출력에 저장해도 링크 대상은 바뀌지 않는다.
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(original, link); err != nil {
		t.Skip("링크를 만들 수 없음:", err)
	}
	if err := ingest.Save(link, model.Document{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(original); err != nil || string(b) != "abc" {
		t.Error("원본이 바뀜", string(b), err)
	}
}

// 변환기 쪽(ingest, track)과 확인 쪽(xmlverify)은 model의 타입만 함께 쓰고, 어느 쪽도
// 특정 형식의 패키지를 모른다.
func TestSharedPackagesIndependent(t *testing.T) {
	for pattern, allowed := range map[string][]string{
		"*.go":              {"kl/internal/model"},
		"track/*.go":        {"kl/internal/model"},
		"../xmlverify/*.go": {"kl/internal/model"},
	} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatal(pattern, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range f.Imports {
				path, _ := strconv.Unquote(spec.Path.Value)
				if strings.HasPrefix(path, "kl/") && !slices.Contains(allowed, path) {
					t.Errorf("%s: %s", file, path)
				}
			}
		}
	}
}
