// Package pptx는 로컬 PPTX 사본에서 발표 순서대로 슬라이드와 노트를 읽는다.
// ZIP은 메모리에서만 풀고 외부 대상은 열지 않는다.
package pptx

import (
	"context"
	"errors"
	"fmt"

	"kl/internal/ingest"
	"kl/internal/ingest/pptx/check"
	"kl/internal/model"
)

// Limits는 kl.yaml limits의 Office 관련 항목이다. 0 이하면 예시값을 쓴다.
type Limits struct {
	FileBytes  int64 // 원본 파일 크기(30MB)
	UnzipBytes int64 // 실제로 푼 바이트 합(200MB)
	ZipRatio   int64 // 압축비(100)
	ZipEntries int   // 엔트리 수(5000)
}

func (l Limits) withDefaults() Limits {
	if l.FileBytes <= 0 {
		l.FileBytes = 30 << 20
	}
	if l.UnzipBytes <= 0 {
		l.UnzipBytes = 200 << 20
	}
	if l.ZipRatio <= 0 {
		l.ZipRatio = 100
	}
	if l.ZipEntries <= 0 {
		l.ZipEntries = 5000
	}
	return l
}

// Reader는 ingest.Reader 계약의 PPTX 구현이다.
type Reader struct{ Limits Limits }

// refusal은 본문을 만들지 않는 결과다.
type refusal struct{ status, reason, detail string }

func (r *refusal) Error() string { return r.detail }

func rejected(reason, format string, args ...any) error {
	return &refusal{"rejected", reason, fmt.Sprintf(format, args...)}
}

func corrupt(format string, args ...any) error {
	return &refusal{"failed", "corrupt", fmt.Sprintf(format, args...)}
}

func emptyDocument(ref model.SourceRef) model.Document {
	return model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
}

// Read는 내용 문제를 문서 상태와 누락으로, 파일 접근 실패와 취소를 error로 돌려준다.
func (r Reader) Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc, err := r.convert(ctx, ref, path)
	if err != nil {
		return doc, err
	}
	saved, err := ingest.Encode(doc)
	if err != nil {
		return doc, fmt.Errorf("pptx: %w", err)
	}
	if err := r.Verify(ctx, ref, path, saved); err != nil {
		if ctx.Err() != nil {
			return emptyDocument(ref), ctx.Err()
		}
		ingest.Reject(&doc, []string{err.Error()})
	}
	return doc, ctx.Err()
}

// Verify는 저장한 JSON과 원본 사본을 읽기와 독립적으로 대조한다.
func (r Reader) Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte) error {
	return check.Verify(ctx, ref, path, saved, check.Limits(r.Limits))
}

// WriteJSON은 원본을 보호하고 저장 후 디스크에서 다시 읽은 바이트를 검증한다.
func (r Reader) WriteJSON(ctx context.Context, ref model.SourceRef, path, out string) (model.Document, error) {
	if err := ingest.GuardOutput(out, []string{path}, nil); err != nil {
		return model.Document{}, fmt.Errorf("pptx: %w", err)
	}
	doc, err := r.Read(ctx, ref, path)
	if err != nil {
		return doc, err
	}
	return ingest.Write(out, doc, func(saved []byte) error {
		return r.Verify(ctx, ref, path, saved)
	})
}

func (r Reader) convert(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc := emptyDocument(ref)
	if err := ctx.Err(); err != nil {
		return doc, err
	}
	err := r.parse(ctx, path, &doc)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return emptyDocument(ref), ctxErr
	}
	var no *refusal
	switch {
	case errors.As(err, &no):
		doc = emptyDocument(ref)
		doc.Status = no.status
		doc.Gaps = []model.Gap{{Loc: "document", Reason: no.reason, Detail: no.detail}}
		return doc, nil
	case err != nil:
		return emptyDocument(ref), fmt.Errorf("pptx: %w", err)
	}
	return doc, nil
}
