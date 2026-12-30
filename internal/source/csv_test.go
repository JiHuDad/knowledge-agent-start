package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"kl/internal/model"
)

func TestCSVSource_NormalQuotesNewlinesSpacesAndBOM(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "현장 이슈", "결함 목록.csv")
	// UTF-8 BOM + 따옴표 내 쉼표/줄바꿈 + 앞뒤 공백 보존
	raw := "\xEF\xBB\xBFid,title,note\r\n" +
		"DEF-001,\"과압, 정지 지연\",\"첫째 줄\n둘째 줄\"\r\n" +
		"DEF-002,\"  앞공백\",\"뒤공백  \"\r\n"
	mustWriteFile(t, csvPath, []byte(raw))
	beforeHash := sha256Hex([]byte(raw))

	src, err := NewCSV("defects", dir)
	if err != nil {
		t.Fatalf("NewCSV: %v", err)
	}
	var _ Source = src

	ctx := context.Background()
	refs, err := src.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 {
		t.Fatalf("len(refs) = %d, want 1", len(refs))
	}
	ref := refs[0]
	if ref.Source != "defects" || ref.Path != "현장 이슈/결함 목록.csv" || ref.Revision == "" || ref.SHA256 != beforeHash {
		t.Fatalf("unexpected ref: %+v", ref)
	}

	doc, err := src.ReadDocument(ctx, ref)
	if err != nil {
		t.Fatalf("ReadDocument: %v", err)
	}
	if doc.Status != "ok" || len(doc.Gaps) != 0 {
		t.Fatalf("status=%q gaps=%+v, want ok with 0 gaps", doc.Status, doc.Gaps)
	}
	if len(doc.Blocks) != 3 {
		t.Fatalf("len(Blocks) = %d, want 3", len(doc.Blocks))
	}
	if doc.Blocks[0].Loc != "row[1]" || doc.Blocks[0].Kind != "header" || doc.Blocks[0].Text != "id\ttitle\tnote" {
		t.Errorf("row[1] = %+v", doc.Blocks[0])
	}
	if doc.Blocks[1].Loc != "row[2]" || doc.Blocks[1].Kind != "row" {
		t.Errorf("row[2] loc/kind = %+v", doc.Blocks[1])
	}
	wantRow2 := "DEF-001\t과압, 정지 지연\t첫째 줄\n둘째 줄"
	if doc.Blocks[1].Text != wantRow2 {
		t.Errorf("row[2].Text = %q, want %q", doc.Blocks[1].Text, wantRow2)
	}
	// 앞뒤 공백 보존 확인
	wantRow3 := "DEF-002\t  앞공백\t뒤공백  "
	if doc.Blocks[2].Text != wantRow3 {
		t.Errorf("row[3].Text = %q, want %q", doc.Blocks[2].Text, wantRow3)
	}

	// 원본 불변 확인
	afterBytes, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatalf("ReadFile after: %v", err)
	}
	if sha256Hex(afterBytes) != beforeHash {
		t.Fatalf("original CSV file was modified")
	}
}

func TestCSVSource_EmptyCorruptUTF8AndLimit(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "sample.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	// 1. 빈 CSV 및 BOM만 있는 CSV -> partial + empty
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", []byte{}},
		{"bom_only", []byte{0xEF, 0xBB, 0xBF}},
	} {
		doc, err := ReadCSVDocument(ctx, ref, bytes.NewReader(tc.data))
		if err != nil {
			t.Errorf("%s: unexpected err: %v", tc.name, err)
		}
		if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "empty" {
			t.Errorf("%s: got status=%q gaps=%+v, want partial+empty", tc.name, doc.Status, doc.Gaps)
		}
	}

	// 2. 열 수 불일치 -> failed + corrupt + error
	doc, err := ReadCSVDocument(ctx, ref, strings.NewReader("a,b\n1,2,3\n"))
	if err == nil {
		t.Fatalf("expected error on field count mismatch")
	}
	if doc.Status != "failed" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" || doc.Gaps[0].Loc != "row[2]" {
		t.Errorf("field mismatch doc = status:%q gaps:%+v", doc.Status, doc.Gaps)
	}

	// 3. 닫히지 않은 따옴표(손상 CSV) -> failed + corrupt + error
	doc, err = ReadCSVDocument(ctx, ref, strings.NewReader("a,b\n\"unclosed,val\n"))
	if err == nil {
		t.Fatalf("expected error on unclosed quote")
	}
	if doc.Status != "failed" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" {
		t.Errorf("unclosed quote doc = status:%q gaps:%+v", doc.Status, doc.Gaps)
	}

	// 4. 잘못된 UTF-8 -> failed + corrupt + error
	doc, err = ReadCSVDocument(ctx, ref, bytes.NewReader([]byte{0xff, 0xfe, 0x00}))
	if err == nil {
		t.Fatalf("expected error on invalid UTF-8")
	}
	if doc.Status != "failed" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" {
		t.Errorf("invalid utf8 doc = status:%q gaps:%+v", doc.Status, doc.Gaps)
	}

	// 5. 크기 상한 초과 -> rejected + limit + ErrLimitExceeded
	doc, err = ReadCSVDocument(ctx, ref, strings.NewReader("a,b\n1,2\n3,4\n"), WithCSVMaxBytes(4))
	if !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("limit err = %v, want ErrLimitExceeded", err)
	}
	if doc.Status != "rejected" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "limit" {
		t.Errorf("limit doc = status:%q gaps:%+v", doc.Status, doc.Gaps)
	}
}

func TestCSVSource_SingleFileAndSecurity(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "issues.csv")
	mustWriteFile(t, csvPath, []byte("id,desc\n1,ok\n"))

	single, err := NewCSV("single", csvPath)
	if err != nil {
		t.Fatalf("NewCSV single: %v", err)
	}
	ctx := context.Background()
	refs, err := single.List(ctx)
	if err != nil || len(refs) != 1 || refs[0].Path != "issues.csv" {
		t.Fatalf("single List = %+v, err=%v", refs, err)
	}
	if _, err := single.Open(ctx, model.SourceRef{Source: "single", Path: "../issues.csv"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Open traversal err = %v, want ErrInvalidPath", err)
	}

	if runtime.GOOS != "windows" {
		linkPath := filepath.Join(dir, "link.csv")
		if err := os.Symlink(csvPath, linkPath); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		if _, err := NewCSV("link", linkPath); !errors.Is(err, ErrSymlink) {
			t.Fatalf("NewCSV symlink err = %v, want ErrSymlink", err)
		}
	}
}

func TestCSVSource_BlankLinesAndLineNumbers(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "blank.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	// 1. 중간 빈 줄: row[1], row[3], row[6] 및 Ignored["blank_line"] == 3
	doc, err := ReadCSVDocument(ctx, ref, strings.NewReader("id,title\n\nD1,a\n\n\nD2,b\n"))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if doc.Status != "ok" || len(doc.Blocks) != 3 {
		t.Fatalf("status=%q len(blocks)=%d", doc.Status, len(doc.Blocks))
	}
	if doc.Blocks[0].Loc != "row[1]" || doc.Blocks[1].Loc != "row[3]" || doc.Blocks[2].Loc != "row[6]" {
		t.Fatalf("locs = [%s, %s, %s], want [row[1], row[3], row[6]]", doc.Blocks[0].Loc, doc.Blocks[1].Loc, doc.Blocks[2].Loc)
	}
	if doc.Ignored["blank_line"] != 3 {
		t.Fatalf("Ignored[blank_line] = %d, want 3", doc.Ignored["blank_line"])
	}

	// 2. 선행 빈 줄: 머리글이 row[3]
	doc2, err := ReadCSVDocument(ctx, ref, strings.NewReader("\n\nid,title\nD1,a\n"))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(doc2.Blocks) != 2 || doc2.Blocks[0].Loc != "row[3]" || doc2.Blocks[1].Loc != "row[4]" {
		t.Fatalf("leading blank blocks = %+v", doc2.Blocks)
	}
	if doc2.Ignored["blank_line"] != 2 {
		t.Fatalf("leading Ignored[blank_line] = %d, want 2", doc2.Ignored["blank_line"])
	}

	// 3. 1열 CSV의 빈 줄: row[4] 위치 보존 + Ignored["blank_line"] == 1
	doc3, err := ReadCSVDocument(ctx, ref, strings.NewReader("id\nA\n\nB\n"))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(doc3.Blocks) != 3 || doc3.Blocks[0].Loc != "row[1]" || doc3.Blocks[1].Loc != "row[2]" || doc3.Blocks[2].Loc != "row[4]" {
		t.Fatalf("1-col blocks = %+v", doc3.Blocks)
	}
	if doc3.Ignored["blank_line"] != 1 {
		t.Fatalf("1-col Ignored[blank_line] = %d, want 1", doc3.Ignored["blank_line"])
	}
}

func TestCSVSource_BareCRLineEndings(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "cr.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	doc, err := ReadCSVDocument(ctx, ref, strings.NewReader("id,title\rD1,a\rD2,b\r"))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if doc.Status != "ok" || len(doc.Blocks) != 3 {
		t.Fatalf("status=%q blocks=%+v, want ok with 3 blocks", doc.Status, doc.Blocks)
	}
	if doc.Blocks[0].Loc != "row[1]" || doc.Blocks[0].Text != "id\ttitle" ||
		doc.Blocks[1].Loc != "row[2]" || doc.Blocks[1].Text != "D1\ta" ||
		doc.Blocks[2].Loc != "row[3]" || doc.Blocks[2].Text != "D2\tb" {
		t.Fatalf("unexpected CR blocks: %+v", doc.Blocks)
	}
}

func TestCSVSource_HashMismatchAfterList(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "issues.csv")
	mustWriteFile(t, csvPath, []byte("id,v\n1,old\n"))

	src, err := NewCSV("defects", csvPath)
	if err != nil {
		t.Fatalf("NewCSV: %v", err)
	}
	ctx := context.Background()
	refs, err := src.List(ctx)
	if err != nil || len(refs) != 1 {
		t.Fatalf("List: %v, refs=%+v", err, refs)
	}

	// List 이후 파일 내용 변경
	mustWriteFile(t, csvPath, []byte("id,v\n1,NEW\n"))

	doc, err := src.ReadDocument(ctx, refs[0])
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("ReadDocument err = %v, want ErrHashMismatch", err)
	}
	if doc.Status != "failed" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" {
		t.Fatalf("ReadDocument doc = status:%q gaps:%+v, want failed+corrupt", doc.Status, doc.Gaps)
	}
}

func TestCSVSource_NULBytesRejected(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "nul.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	for _, tc := range []struct {
		name string
		data string
	}{
		{"all_nul", strings.Repeat("\x00", 64)},
		{"embedded_nul", "a,b\n1,\x002\n"},
	} {
		doc, err := ReadCSVDocument(ctx, ref, strings.NewReader(tc.data))
		if err == nil {
			t.Errorf("%s: expected error for NUL bytes", tc.name)
		}
		if doc.Status != "failed" || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "corrupt" {
			t.Errorf("%s: got status=%q gaps=%+v, want failed+corrupt", tc.name, doc.Status, doc.Gaps)
		}
	}
}

func TestCSVSource_ExcelRowNumbersWithMultilineAndBlanks(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "excel_rows.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	// 1. 여러 줄 필드 뒤 행 번호
	doc1, err := ReadCSVDocument(ctx, ref, strings.NewReader("id,desc\n1,\"l1\nl2\nl3\"\n2,x\n"))
	if err != nil {
		t.Fatalf("case1 unexpected err: %v", err)
	}
	if doc1.Status != "ok" || len(doc1.Gaps) != 0 || len(doc1.Ignored) != 0 {
		t.Fatalf("case1 status=%q gaps=%+v ignored=%+v", doc1.Status, doc1.Gaps, doc1.Ignored)
	}
	want1 := []struct {
		loc  string
		text string
	}{
		{"row[1]", "id\tdesc"},
		{"row[2]", "1\tl1\nl2\nl3"},
		{"row[3]", "2\tx"},
	}
	if len(doc1.Blocks) != len(want1) {
		t.Fatalf("case1 len(blocks)=%d, want %d", len(doc1.Blocks), len(want1))
	}
	for i, w := range want1 {
		if doc1.Blocks[i].Loc != w.loc || doc1.Blocks[i].Text != w.text {
			t.Errorf("case1 block[%d] = (%q, %q), want (%q, %q)", i, doc1.Blocks[i].Loc, doc1.Blocks[i].Text, w.loc, w.text)
		}
	}

	// 2. 중간 빈 줄 + 여러 줄 필드 혼합
	doc2, err := ReadCSVDocument(ctx, ref, strings.NewReader("id,desc\n\n1,\"a\nb\"\n\n2,c\n"))
	if err != nil {
		t.Fatalf("case2 unexpected err: %v", err)
	}
	if doc2.Status != "ok" || len(doc2.Gaps) != 0 || doc2.Ignored["blank_line"] != 2 {
		t.Fatalf("case2 status=%q gaps=%+v ignored=%+v", doc2.Status, doc2.Gaps, doc2.Ignored)
	}
	want2 := []struct {
		loc  string
		text string
	}{
		{"row[1]", "id\tdesc"},
		{"row[3]", "1\ta\nb"},
		{"row[5]", "2\tc"},
	}
	if len(doc2.Blocks) != len(want2) {
		t.Fatalf("case2 len(blocks)=%d, want %d", len(doc2.Blocks), len(want2))
	}
	for i, w := range want2 {
		if doc2.Blocks[i].Loc != w.loc || doc2.Blocks[i].Text != w.text {
			t.Errorf("case2 block[%d] = (%q, %q), want (%q, %q)", i, doc2.Blocks[i].Loc, doc2.Blocks[i].Text, w.loc, w.text)
		}
	}

	// 3. 선행 빈 줄 + 1열 CSV 빈 줄
	doc3, err := ReadCSVDocument(ctx, ref, strings.NewReader("\n\nid\nA\n\nB\n"))
	if err != nil {
		t.Fatalf("case3 unexpected err: %v", err)
	}
	if doc3.Status != "ok" || len(doc3.Gaps) != 0 || doc3.Ignored["blank_line"] != 3 {
		t.Fatalf("case3 status=%q gaps=%+v ignored=%+v", doc3.Status, doc3.Gaps, doc3.Ignored)
	}
	want3 := []struct {
		loc  string
		text string
	}{
		{"row[3]", "id"},
		{"row[4]", "A"},
		{"row[6]", "B"},
	}
	if len(doc3.Blocks) != len(want3) {
		t.Fatalf("case3 len(blocks)=%d, want %d", len(doc3.Blocks), len(want3))
	}
	for i, w := range want3 {
		if doc3.Blocks[i].Loc != w.loc || doc3.Blocks[i].Text != w.text {
			t.Errorf("case3 block[%d] = (%q, %q), want (%q, %q)", i, doc3.Blocks[i].Loc, doc3.Blocks[i].Text, w.loc, w.text)
		}
	}
}

func TestCSVSource_Large30MBPerformance(t *testing.T) {
	ctx := context.Background()
	ref := model.SourceRef{Source: "defects", Path: "large_30mb.csv", Revision: "r1", SHA256: strings.Repeat("0", 64)}

	const targetBytes = 30 * 1024 * 1024
	var buf bytes.Buffer
	buf.Grow(targetBytes + 1024)
	buf.WriteString("id,title,detail\n")
	// 약 48바이트 행을 반복해 ~30MB 합성 CSV 생성
	const line = "DEF-0001,pump-overpressure-check,steady-state-ok\n"
	expectedRows := 1
	for buf.Len()+len(line) <= targetBytes {
		buf.WriteString(line)
		expectedRows++
	}

	start := time.Now()
	doc, err := ReadCSVDocument(ctx, ref, bytes.NewReader(buf.Bytes()))
	elapsed := time.Since(start)
	t.Logf("30MB CSV (%d bytes, %d rows) read in %v", buf.Len(), expectedRows, elapsed)

	if err != nil {
		t.Fatalf("ReadCSVDocument 30MB err: %v", err)
	}
	if doc.Status != "ok" || len(doc.Gaps) != 0 {
		t.Fatalf("status=%q gaps=%+v, want ok with 0 gaps", doc.Status, doc.Gaps)
	}
	if len(doc.Blocks) != expectedRows {
		t.Fatalf("len(blocks)=%d, want %d", len(doc.Blocks), expectedRows)
	}
	for i, b := range doc.Blocks {
		wantLoc := fmt.Sprintf("row[%d]", i+1)
		if b.Loc != wantLoc {
			t.Fatalf("block[%d].Loc = %q, want %q", i, b.Loc, wantLoc)
		}
	}
	if elapsed >= 10*time.Second {
		t.Fatalf("30MB CSV took %v, want < 10s", elapsed)
	}
}
