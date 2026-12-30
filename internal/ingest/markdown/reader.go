// Package markdown은 로컬의 Markdown(.md) 파일을 읽는다.
//
// 네트워크는 쓰지 않으며 외부 링크는 열지 않고 external_ref 누락으로 기록한다.
package markdown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"kl/internal/ingest"
	"kl/internal/model"
)

// DefaultMaxBytes는 계약의 limits.file_mb 예시값(30MB)이다.
const DefaultMaxBytes int64 = 30 << 20

// Reader는 ingest.Reader 계약의 Markdown 구현이다.
type Reader struct {
	MaxBytes int64 // 0 이하면 DefaultMaxBytes
}

// Read는 로컬 Markdown(.md) 파일 1개를 읽어 model.Document로 변환한다.
//
// 원본 내용의 문제(손상, 상한 초과, 심볼릭 링크 등)는 Document의 status와 gaps로 알린다.
// error는 파일을 열 수 없거나 ctx가 끝난 경우처럼 결과를 만들 수 없을 때만 낸다.
func (r Reader) Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc := model.Document{
		Ref:     ref,
		Blocks:  []model.Block{},
		Gaps:    []model.Gap{},
		Ignored: map[string]int{},
	}
	if err := ctx.Err(); err != nil {
		return doc, err
	}
	limit := r.MaxBytes
	if limit <= 0 {
		limit = DefaultMaxBytes
	}
	stop := func(status, reason, detail string) (model.Document, error) {
		doc.Status = status
		doc.Ref = ref
		doc.Blocks = []model.Block{}
		doc.Gaps = []model.Gap{{Loc: "document", Reason: reason, Detail: detail}}
		doc.Ignored = map[string]int{}
		doc.SourceValues = nil
		return doc, nil
	}

	const ext = ".md"
	if len(path) < len(ext) || !strings.EqualFold(path[len(path)-len(ext):], ext) {
		return stop("unsupported", "unsupported", ".md 파일이 아님")
	}

	data, err := ingest.ReadFile(path, limit)
	switch {
	case errors.Is(err, ingest.ErrTooLarge):
		return stop("rejected", "limit", ingest.ErrTooLarge.Error())
	case errors.Is(err, ingest.ErrNotPlain):
		return stop("rejected", "unsupported", ingest.ErrNotPlain.Error())
	case err != nil:
		return doc, fmt.Errorf("markdown: %w", err)
	}

	if !utf8.Valid(data) {
		return stop("failed", "corrupt", "UTF-8이 아닌 바이트가 있음")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return stop("failed", "corrupt", "NUL 바이트가 포함됨")
	}

	if err := parse(ctx, string(data), &doc); err != nil {
		return doc, err
	}

	if len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		doc.Gaps = append(doc.Gaps, model.Gap{
			Loc:    "document",
			Reason: "empty",
			Detail: "읽을 글이 없음",
		})
	}
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	return doc, ctx.Err()
}
