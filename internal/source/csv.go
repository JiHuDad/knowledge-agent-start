package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"kl/internal/model"
)

// CSVOption은 CSVSource 및 CSV 읽기 동작을 설정한다.
type CSVOption func(*csvConfig)

type csvConfig struct {
	maxBytes int64
}

// WithCSVMaxBytes는 CSV 어댑터의 단일 파일 크기 상한을 지정한다.
func WithCSVMaxBytes(n int64) CSVOption {
	return func(c *csvConfig) {
		c.maxBytes = n
	}
}

// CSVSource는 단일 CSV 파일 또는 디렉터리 내 CSV 파일들을 읽기 전용으로 열거·열기한다.
type CSVSource struct {
	name     string
	root     string
	single   bool
	baseName string
	maxBytes int64
}

// NewCSV는 단일 CSV 파일 또는 디렉터리 경로 target으로 CSVSource를 생성한다.
func NewCSV(name, target string, opts ...CSVOption) (*CSVSource, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: source name is empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(target) == "" {
		return nil, fmt.Errorf("%w: target path is empty", ErrInvalidConfig)
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	info, err := os.Lstat(absTarget)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: target %q", ErrSymlink, target)
	}
	cfg := csvConfig{maxBytes: DefaultMaxFileBytes}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if info.IsDir() {
		return &CSVSource{
			name:     name,
			root:     absTarget,
			single:   false,
			maxBytes: cfg.maxBytes,
		}, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: target %q", ErrNonRegular, target)
	}
	base := filepath.Base(absTarget)
	if _, err := ValidateRelPath(base); err != nil {
		return nil, err
	}
	return &CSVSource{
		name:     name,
		root:     absTarget,
		single:   true,
		baseName: base,
		maxBytes: cfg.maxBytes,
	}, nil
}

// List는 CSV 원본 목록을 결정적 순서로 반환한다.
func (s *CSVSource) List(ctx context.Context) ([]model.SourceRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.single {
		info, err := os.Lstat(s.root)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlink, s.baseName)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrNonRegular, s.baseName)
		}
		if s.maxBytes > 0 && info.Size() > s.maxBytes {
			return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, s.baseName, info.Size())
		}
		sum, err := hashFile(ctx, s.root, s.maxBytes)
		if err != nil {
			return nil, err
		}
		return []model.SourceRef{{
			Source:   s.name,
			Path:     s.baseName,
			Revision: info.ModTime().UTC().Format(time.RFC3339Nano),
			SHA256:   sum,
		}}, nil
	}
	var refs []model.SourceRef
	if err := s.walkCSVDir(ctx, s.root, "", &refs); err != nil {
		return nil, err
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].Path < refs[j].Path
	})
	return refs, nil
}

func (s *CSVSource) walkCSVDir(ctx context.Context, absDir, relDir string, refs *[]model.SourceRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		fullPath := filepath.Join(absDir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s", ErrSymlink, joinSlash(relDir, name))
		}
		if info.IsDir() {
			if isIgnoredMetaDir(name) {
				continue
			}
			if err := s.walkCSVDir(ctx, fullPath, joinSlash(relDir, name), refs); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %s", ErrNonRegular, joinSlash(relDir, name))
		}
		if isIgnoredMetaFile(name) {
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".csv") {
			continue
		}
		relPath := joinSlash(relDir, name)
		if _, err := ValidateRelPath(relPath); err != nil {
			return err
		}
		if s.maxBytes > 0 && info.Size() > s.maxBytes {
			return fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, relPath, info.Size())
		}
		sum, err := hashFile(ctx, fullPath, s.maxBytes)
		if err != nil {
			return err
		}
		*refs = append(*refs, model.SourceRef{
			Source:   s.name,
			Path:     relPath,
			Revision: info.ModTime().UTC().Format(time.RFC3339Nano),
			SHA256:   sum,
		})
	}
	return nil
}

// Open은 ref가 가리키는 CSV 파일을 읽기 전용으로 연다.
func (s *CSVSource) Open(ctx context.Context, ref model.SourceRef) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ref.Source != "" && ref.Source != s.name {
		return nil, fmt.Errorf("%w: source mismatch %q != %q", ErrInvalidPath, ref.Source, s.name)
	}
	if _, err := ValidateRelPath(ref.Path); err != nil {
		return nil, err
	}
	if s.single {
		if ref.Path != s.baseName {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, ref.Path)
		}
		info, err := os.Lstat(s.root)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlink, ref.Path)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrNonRegular, ref.Path)
		}
		if s.maxBytes > 0 && info.Size() > s.maxBytes {
			return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, ref.Path, info.Size())
		}
		return os.Open(s.root)
	}
	fullPath, info, err := resolveSafeFile(s.root, ref.Path)
	if err != nil {
		return nil, err
	}
	if s.maxBytes > 0 && info.Size() > s.maxBytes {
		return nil, fmt.Errorf("%w: %s (%d bytes)", ErrLimitExceeded, ref.Path, info.Size())
	}
	return os.Open(fullPath)
}

// ReadDocument는 ref가 가리키는 CSV를 열어 행 단위 위치(row[1], row[2], ...)를 보존한 model.Document로 변환한다.
// ref.SHA256이 지정되어 있으면 실제 읽은 바이트의 SHA256과 대조해 불일치 시 실패로 보고한다.
func (s *CSVSource) ReadDocument(ctx context.Context, ref model.SourceRef) (model.Document, error) {
	rc, err := s.Open(ctx, ref)
	if err != nil {
		status := "failed"
		reason := "corrupt"
		if errors.Is(err, ErrLimitExceeded) {
			status = "rejected"
			reason = "limit"
		}
		return model.Document{
			Ref:     ref,
			Status:  status,
			Blocks:  []model.Block{},
			Gaps:    []model.Gap{{Loc: "document", Reason: reason, Detail: err.Error()}},
			Ignored: map[string]int{},
		}, err
	}
	defer rc.Close()

	raw, err := readAllWithLimit(ctx, rc, s.maxBytes)
	if err != nil {
		status := "failed"
		reason := "corrupt"
		if errors.Is(err, ErrLimitExceeded) {
			status = "rejected"
			reason = "limit"
		}
		return model.Document{
			Ref:     ref,
			Status:  status,
			Blocks:  []model.Block{},
			Gaps:    []model.Gap{{Loc: "document", Reason: reason, Detail: err.Error()}},
			Ignored: map[string]int{},
		}, err
	}
	if ref.SHA256 != "" {
		sum := sha256.Sum256(raw)
		actual := hex.EncodeToString(sum[:])
		if !strings.EqualFold(ref.SHA256, actual) {
			mismatchErr := fmt.Errorf("%w: %s (expected %s, got %s)", ErrHashMismatch, ref.Path, ref.SHA256, actual)
			return model.Document{
				Ref:     ref,
				Status:  "failed",
				Blocks:  []model.Block{},
				Gaps:    []model.Gap{{Loc: "document", Reason: "corrupt", Detail: mismatchErr.Error()}},
				Ignored: map[string]int{},
			}, mismatchErr
		}
	}
	return ReadCSVDocument(ctx, ref, bytes.NewReader(raw), WithCSVMaxBytes(s.maxBytes))
}

// CSVRow는 행 번호(1부터)와 원본 공백을 보존한 필드 목록이다.
type CSVRow struct {
	Row    int
	Loc    string
	Fields []string
}

// ReadCSVRows는 Go 표준 라이브러리 encoding/csv로 CSV를 읽어 행 목록을 반환한다.
// UTF-8 검증, NUL 바이트 거부, BOM 제거, CR/CRLF 줄바꿈 정규화, 크기 상한,
// 실제 파일 줄 번호 추적, 앞뒤 공백 보존, 열 수 불일치 및 구문 오류 보고를 강제한다.
func ReadCSVRows(ctx context.Context, r io.Reader, opts ...CSVOption) ([]CSVRow, error) {
	rows, _, err := readCSVRowsWithMeta(ctx, r, opts...)
	return rows, err
}

func readCSVRowsWithMeta(ctx context.Context, r io.Reader, opts ...CSVOption) ([]CSVRow, int, error) {
	cfg := csvConfig{maxBytes: DefaultMaxFileBytes}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	raw, err := readAllWithLimit(ctx, r, cfg.maxBytes)
	if err != nil {
		return nil, 0, err
	}
	if !utf8.Valid(raw) {
		return nil, 0, errors.New("csv: invalid UTF-8 encoding")
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, 0, errors.New("csv: NUL byte not allowed")
	}
	// UTF-8 BOM 제거
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(raw) == 0 {
		return nil, 0, nil
	}
	// CR/CRLF 줄바꿈을 LF로 정규화하여 단독 CR 줄바꿈이 1행으로 합쳐지지 않게 한다.
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	raw = bytes.ReplaceAll(raw, []byte("\r"), []byte("\n"))

	cr := csv.NewReader(bytes.NewReader(raw))
	cr.FieldsPerRecord = 0 // 첫 행의 열 수와 일치해야 함
	cr.LazyQuotes = false
	cr.TrimLeadingSpace = false

	var rows []CSVRow
	blankLines := 0
	prevEndLine := 1
	nextRow := 1
	var prevEndOffset int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, blankLines, err
		}
		rec, err := cr.Read()
		if err == io.EOF {
			if prevEndOffset < int64(len(raw)) {
				blankLines += bytes.Count(raw[prevEndOffset:], []byte("\n"))
			}
			break
		}
		if err != nil {
			errRow := nextRow
			var pe *csv.ParseError
			if errors.As(err, &pe) && pe.StartLine > prevEndLine {
				skipped := pe.StartLine - prevEndLine
				blankLines += skipped
				errRow = nextRow + skipped
			}
			return nil, blankLines, fmt.Errorf("row[%d]: %w", errRow, err)
		}
		startLine, _ := cr.FieldPos(0)
		if startLine <= 0 {
			startLine = prevEndLine
		}
		skipped := 0
		if startLine > prevEndLine {
			skipped = startLine - prevEndLine
			blankLines += skipped
		}
		rowNum := nextRow + skipped
		nextRow = rowNum + 1

		endOffset := cr.InputOffset()
		if endOffset > int64(len(raw)) {
			endOffset = int64(len(raw))
		}
		if endOffset > prevEndOffset {
			prevEndLine += bytes.Count(raw[prevEndOffset:endOffset], []byte("\n"))
			prevEndOffset = endOffset
		}

		fields := make([]string, len(rec))
		copy(fields, rec)
		rows = append(rows, CSVRow{
			Row:    rowNum,
			Loc:    fmt.Sprintf("row[%d]", rowNum),
			Fields: fields,
		})
	}
	return rows, blankLines, nil
}

// ReadCSVDocument는 CSV 스트림을 model.Document로 변환한다.
// 빈 CSV는 status="partial", gap reason="empty"로 보고하며,
// 손상·열 수 불일치·UTF-8 오류·NUL 바이트는 status="failed", gap reason="corrupt",
// 크기 상한 초과는 status="rejected", gap reason="limit"로 보고한다.
// 건너뛴 빈 줄은 Ignored["blank_line"]에 기록한다.
func ReadCSVDocument(ctx context.Context, ref model.SourceRef, r io.Reader, opts ...CSVOption) (model.Document, error) {
	doc := model.Document{
		Ref:     ref,
		Status:  "ok",
		Blocks:  []model.Block{},
		Gaps:    []model.Gap{},
		Ignored: map[string]int{},
	}
	rows, blankLines, err := readCSVRowsWithMeta(ctx, r, opts...)
	if blankLines > 0 {
		doc.Ignored["blank_line"] = blankLines
	}
	if err != nil {
		if errors.Is(err, ErrLimitExceeded) {
			doc.Status = "rejected"
			doc.Gaps = append(doc.Gaps, model.Gap{
				Loc:    "document",
				Reason: "limit",
				Detail: err.Error(),
			})
			return doc, err
		}
		doc.Status = "failed"
		loc := "document"
		if strings.HasPrefix(err.Error(), "row[") {
			if idx := strings.Index(err.Error(), ":"); idx > 0 {
				loc = err.Error()[:idx]
			}
		}
		doc.Gaps = append(doc.Gaps, model.Gap{
			Loc:    loc,
			Reason: "corrupt",
			Detail: err.Error(),
		})
		return doc, err
	}
	if len(rows) == 0 {
		doc.Status = "partial"
		doc.Gaps = append(doc.Gaps, model.Gap{
			Loc:    "document",
			Reason: "empty",
			Detail: "empty CSV document",
		})
		return doc, nil
	}

	header := make([]string, len(rows[0].Fields))
	copy(header, rows[0].Fields)

	for i, row := range rows {
		kind := "row"
		var headings []string
		if i == 0 {
			kind = "header"
		} else {
			headings = make([]string, len(header))
			copy(headings, header)
		}
		doc.Blocks = append(doc.Blocks, model.Block{
			Loc:      row.Loc,
			Kind:     kind,
			Text:     strings.Join(row.Fields, "\t"),
			Headings: headings,
		})
	}
	return doc, nil
}

func readAllWithLimit(ctx context.Context, r io.Reader, maxBytes int64) ([]byte, error) {
	var buf bytes.Buffer
	tmp := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := r.Read(tmp)
		if n > 0 {
			total += int64(n)
			if maxBytes > 0 && total > maxBytes {
				return nil, fmt.Errorf("%w: exceeds %d bytes", ErrLimitExceeded, maxBytes)
			}
			buf.Write(tmp[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
