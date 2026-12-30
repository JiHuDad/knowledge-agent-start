package confluence

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	norm2 "golang.org/x/text/unicode/norm"

	"kl/internal/model"
)

const samples = "../../../samples/a"

var fixtures = []string{"pump-overview.xhtml", "펌프 운전 절차.xhtml", "broken.xhtml",
	"blog-link-empty-child.xhtml", "blog-attachment-child.xhtml",
	"trace-repeat.xhtml", "trace-attribute.xhtml",
	"t112-instruction.xhtml", "t112-code-language.xhtml", "t112-verify.xhtml"}

// diff는 계약 5절의 여섯 수와 status·ignored·ref 일치 여부다.
type diff struct {
	Missing, Extra, Text, Loc, Unreported, Wrong int
	Status, Ignored, Ref                         bool
}

var (
	newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	spaces   = regexp.MustCompile(`[ \t]+`)
)

// norm은 계약 5절대로 NFC, LF, 연속 공백 1칸만 맞춘다. 앞뒤 공백은 지우지 않는다.
func norm(s string) string {
	return spaces.ReplaceAllString(newlines.Replace(norm2.NFC.String(s)), " ")
}

func same(a, b model.Block) bool {
	return a.Kind == b.Kind && norm(a.Text) == norm(b.Text) && a.RowSpan == b.RowSpan &&
		a.ColSpan == b.ColSpan && a.Hidden == b.Hidden && a.Language == b.Language && slices.EqualFunc(a.Headings, b.Headings,
		func(x, y string) bool { return norm(x) == norm(y) })
}

func compare(want, got model.Document) diff {
	d := diff{
		Status:  want.Status == got.Status,
		Ignored: reflect.DeepEqual(want.Ignored, got.Ignored),
		Ref:     want.Ref == got.Ref,
	}
	gotAt := map[string]model.Block{}
	for _, b := range got.Blocks {
		if _, dup := gotAt[b.Loc]; dup {
			d.Extra++
		}
		gotAt[b.Loc] = b
	}
	var lost []model.Block
	var order []string
	wantAt := map[string]bool{}
	for _, b := range want.Blocks {
		wantAt[b.Loc] = true
		g, ok := gotAt[b.Loc]
		if !ok {
			lost = append(lost, b)
			continue
		}
		order = append(order, b.Loc)
		if !same(b, g) {
			d.Text++
		}
	}
	i := 0
	for _, g := range got.Blocks {
		if wantAt[g.Loc] {
			if i < len(order) && order[i] != g.Loc {
				d.Loc++
			}
			i++
			continue
		}
		if j := slices.IndexFunc(lost, func(b model.Block) bool { return same(b, g) }); j >= 0 {
			lost = slices.Delete(lost, j, j+1)
			d.Loc++
		} else {
			d.Extra++
		}
	}
	d.Missing = len(lost)
	gaps := map[[2]string]int{}
	for _, g := range want.Gaps {
		gaps[[2]string{g.Loc, g.Reason}]++
	}
	for _, g := range got.Gaps {
		gaps[[2]string{g.Loc, g.Reason}]--
	}
	for _, n := range gaps {
		if n > 0 {
			d.Unreported += n
		} else {
			d.Wrong -= n
		}
	}
	return d
}

var pass = diff{Status: true, Ignored: true, Ref: true}

func load(t *testing.T, name string) model.Document {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(samples, "expected/read/wiki", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc model.Document
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func readSample(t *testing.T, name string) model.Document {
	t.Helper()
	path := filepath.Join(samples, "wiki", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	doc, err := Reader{}.Read(context.Background(),
		model.SourceRef{Source: "wiki", Path: name, SHA256: hex.EncodeToString(sum[:])}, path)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSamples(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			got := readSample(t, name)
			if d := compare(load(t, name), got); d != pass {
				out, _ := json.MarshalIndent(got, "", "  ")
				t.Errorf("빠짐 %d / 더 나옴 %d / 글자 다름 %d / 위치 다름 %d / 보고 안 된 누락 %d / 잘못된 누락 %d; status=%v ignored=%v ref=%v\n%s",
					d.Missing, d.Extra, d.Text, d.Loc, d.Unreported, d.Wrong, d.Status, d.Ignored, d.Ref, out)
			}
			if again := readSample(t, name); !reflect.DeepEqual(got, again) {
				t.Error("같은 입력의 결과가 다름")
			}
		})
	}
}

func TestComparatorCatchesChanges(t *testing.T) {
	name := "펌프 운전 절차.xhtml"
	for label, mutate := range map[string]func(*model.Document){
		"블록 삭제": func(d *model.Document) { d.Blocks = d.Blocks[1:] },
		"글자 변경": func(d *model.Document) { d.Blocks[0].Text += "x" },
		"누락 삭제": func(d *model.Document) { d.Gaps = d.Gaps[1:] },
		"위치 변경": func(d *model.Document) { d.Blocks[0].Loc = "body/p[99]" },
		"순서 변경": func(d *model.Document) { d.Blocks[0], d.Blocks[1] = d.Blocks[1], d.Blocks[0] },
	} {
		got := load(t, name)
		mutate(&got)
		if compare(load(t, name), got) == pass {
			t.Errorf("%s을 잡지 못함", label)
		}
	}
}

// 계약 5.5: 원본의 모든 글자 노드는 블록이나 누락 Detail에 있어야 한다.
func TestEveryTextNodeAccounted(t *testing.T) {
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	for _, name := range fixtures {
		if name == "broken.xhtml" {
			continue // XML이 깨져 글자 노드를 모을 수 없다.
		}
		var all strings.Builder
		doc := readSample(t, name)
		for _, b := range doc.Blocks {
			all.WriteString(squash(b.Text) + "|" + squash(b.Language) + "|")
		}
		for _, g := range doc.Gaps {
			all.WriteString(squash(g.Detail) + "|")
		}
		data, err := os.ReadFile(filepath.Join(samples, "wiki", name))
		if err != nil {
			t.Fatal(err)
		}
		dec := xml.NewDecoder(bytes.NewReader(data))
		dec.Entity = xml.HTMLEntity
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if c, ok := tok.(xml.CharData); ok && !strings.Contains(all.String(), squash(string(c))) {
				t.Errorf("%s: 사라진 글자 %q", name, c)
			}
		}
	}
}

const meta = `{"id":"1","title":"t","version":1}`

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readString(t *testing.T, r Reader, body string) model.Document {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "한글 폴더")
	write(t, filepath.Join(dir, "a b.xhtml"), body)
	write(t, filepath.Join(dir, "a b.meta.json"), meta)
	doc, err := r.Read(context.Background(), model.SourceRef{}, filepath.Join(dir, "a b.xhtml"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func reasons(d model.Document) string {
	var s []string
	for _, g := range d.Gaps {
		s = append(s, g.Reason)
	}
	return strings.Join(s, ",")
}

func TestStatuses(t *testing.T) {
	deep := strings.Repeat("<div>", maxDepth+1) + strings.Repeat("</div>", maxDepth+1)
	for _, c := range []struct {
		name, body, status, reasons string
		r                           Reader
	}{
		{"빈 파일", "", "partial", "empty", Reader{}},
		{"빈 문단만", "<p/><p> </p>", "partial", "empty", Reader{}},
		{"DOCTYPE", `<!DOCTYPE p [<!ENTITY x SYSTEM "file:///etc/passwd">]><p>&x;</p>`, "rejected", "unsupported", Reader{}},
		{"본문 안 선언", `<p><!ENTITY x "y"></p>`, "rejected", "unsupported", Reader{}},
		{"정의 안 된 엔티티", `<p>&nope;</p>`, "failed", "corrupt", Reader{}},
		{"짝 안 맞음", `<p><b></p></b>`, "failed", "corrupt", Reader{}},
		{"잘못된 UTF-8", "<p>\xff</p>", "failed", "corrupt", Reader{}},
		{"잘못된 병합", `<table><tr><td colspan="0">x</td></tr></table>`, "failed", "corrupt", Reader{}},
		{"거대 병합", `<table><tr><td colspan="1000" rowspan="10000">x</td></tr></table>`, "rejected", "limit", Reader{}},
		{"깊은 중첩", deep, "rejected", "limit", Reader{}},
		{"크기 초과", "<p>0123456789</p>", "rejected", "limit", Reader{MaxBytes: 10}},
		{"BOM", "\ufeff<p>x</p>", "ok", "", Reader{}},
	} {
		d := readString(t, c.r, c.body)
		if d.Status != c.status || reasons(d) != c.reasons {
			t.Errorf("%s: %s [%s], 기대 %s [%s]", c.name, d.Status, reasons(d), c.status, c.reasons)
		}
		if (c.status == "failed" || c.status == "rejected") && len(d.Blocks) != 0 {
			t.Errorf("%s: 실패 문서에 블록이 남음", c.name)
		}
	}
}

func TestNumberingNotShiftedByBareElements(t *testing.T) {
	d := readString(t, Reader{}, `<p>a</p><ac:image/><x-unknown/><p>b</p><ul><li><ac:image/></li><li>c</li></ul>`)
	var locs []string
	for _, b := range d.Blocks {
		locs = append(locs, b.Loc)
	}
	for _, g := range d.Gaps {
		locs = append(locs, g.Loc+" "+g.Reason)
	}
	want := []string{"body/p[1]", "body/p[2]", "body/p[4]",
		"body image", "body unknown_element", "body/p[3] image"}
	if !slices.Equal(locs, want) {
		t.Errorf("%q, 기대 %q", locs, want)
	}
}

func TestLargeDocumentNotTruncated(t *testing.T) {
	long := strings.Repeat("긴 글 ", 200000)
	d := readString(t, Reader{}, "<p>"+long+"</p>")
	if len(d.Blocks) != 1 || d.Blocks[0].Text != strings.TrimSpace(long) {
		t.Fatal("긴 글이 잘림")
	}
}

func TestAttachmentEscapeBlocked(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "secret.txt"), "secret")
	write(t, filepath.Join(dir, "d.meta.json"), meta)
	write(t, filepath.Join(dir, "d.attachments", "ok.txt"), "ok")
	if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "d.attachments", "link.txt")); err != nil {
		t.Skipf("심볼릭 링크를 만들 수 없음: %v", err)
	}
	names := []string{"../secret.txt", `..\secret.txt`, filepath.Join(dir, "secret.txt"), "C:x", "..", "link.txt", "ok.txt"}
	body := ""
	for _, n := range names {
		body += `<p><ac:link><ri:attachment ri:filename="` + n + `"/></ac:link></p>`
	}
	write(t, filepath.Join(dir, "d.xhtml"), body)
	d, err := Reader{}.Read(context.Background(), model.SourceRef{}, filepath.Join(dir, "d.xhtml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Gaps) != len(names)-1 {
		t.Fatalf("ok.txt만 통과해야 함: %+v", d.Gaps)
	}
	for _, g := range d.Gaps {
		if g.Reason != "attachment_missing" {
			t.Errorf("%+v", g)
		}
	}
}

func TestLinkedInputsRejected(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "real.xhtml"), "<p>x</p>")
	write(t, filepath.Join(dir, "real.json"), meta)
	if err := os.Symlink(filepath.Join(dir, "real.xhtml"), filepath.Join(dir, "l.xhtml")); err != nil {
		t.Skipf("심볼릭 링크를 만들 수 없음: %v", err)
	}
	d, err := Reader{}.Read(context.Background(), model.SourceRef{}, filepath.Join(dir, "l.xhtml"))
	if err != nil || d.Status != "rejected" {
		t.Fatalf("원본 링크: %s %v", d.Status, err)
	}
	if err := os.Symlink(filepath.Join(dir, "real.json"), filepath.Join(dir, "real.meta.json")); err != nil {
		t.Fatal(err)
	}
	d, err = Reader{}.Read(context.Background(), model.SourceRef{}, filepath.Join(dir, "real.xhtml"))
	if err != nil || reasons(d) != "metadata_missing" {
		t.Fatalf("메타 링크: %s %v", reasons(d), err)
	}
}

func TestMetadata(t *testing.T) {
	for _, c := range []struct{ content, reasons, status string }{
		{"", "metadata_missing", "partial"}, // 파일 없음
		{"{", "corrupt", "partial"},
		{meta + "x", "corrupt", "partial"},
		{`{"id":"1"}`, "metadata_missing", "partial"},
		{`{"id":"1","title":"` + strings.Repeat("a", 200) + `","version":1}`, "limit", "rejected"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "m.xhtml"), "<p>x</p>")
		if c.content != "" {
			write(t, filepath.Join(dir, "m.meta.json"), c.content)
		}
		d, err := Reader{MaxBytes: 100}.Read(context.Background(), model.SourceRef{}, filepath.Join(dir, "m.xhtml"))
		if err != nil || d.Status != c.status || reasons(d) != c.reasons {
			t.Errorf("%q: %s [%s] %v", c.content, d.Status, reasons(d), err)
		}
	}
}

func TestErrors(t *testing.T) {
	if _, err := (Reader{}).Read(context.Background(), model.SourceRef{}, filepath.Join(t.TempDir(), "no.xhtml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("없는 파일: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Reader{}).Read(ctx, model.SourceRef{}, "x.xhtml"); !errors.Is(err, context.Canceled) {
		t.Errorf("취소: %v", err)
	}
	d, err := Reader{}.Read(context.Background(), model.SourceRef{}, "x.html")
	if err != nil || d.Status != "unsupported" {
		t.Errorf("확장자: %s %v", d.Status, err)
	}
}
