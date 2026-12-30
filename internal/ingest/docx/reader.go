// Package docx는 로컬의 Word(.docx) 파일을 읽는다.
//
// 압축은 디스크에 풀지 않고 메모리에서 상한을 세며 푼다. 외부 링크는 열지 않는다.
// 글자는 저장된 원본 값이다. 자동 번호·쪽 번호 같은 화면 계산값은 만들지 않는다.
// 결과의 확인은 check 패키지가 한다.
//
// 위치: 본문 body/p[n], body/tbl[n]/r[n]/c[n], 머리글 header[n]/p[n], 바닥글 footer[n]/p[n],
// 각주 footnote[n], 미주 endnote[n], 메모 comment[n], 글상자 <위치>/txbx[n]/p[n].
package docx

import (
	"context"
	"errors"
	"fmt"

	"kl/internal/ingest"
	verifier "kl/internal/ingest/docx/check"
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

// Reader는 ingest.Reader 계약의 Word 구현이다.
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

// Read는 결과를 JSON으로 만든 바이트를 원본과 대사한 뒤 돌려준다. 어긋나면 status는
// failed가 된다. 원본 내용의 문제는 status와 gaps로 알리고, error는 파일을 열 수
// 없거나 ctx가 끝난 경우에만 낸다.
func (r Reader) Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc, err := r.convert(ctx, ref, path)
	if err != nil || doc.Trace == nil {
		return doc, err
	}
	saved, err := ingest.Encode(doc)
	if err != nil {
		return doc, fmt.Errorf("docx: %w", err)
	}
	if err := r.Verify(ctx, ref, path, saved); err != nil {
		if ctx.Err() != nil {
			return doc, ctx.Err()
		}
		ingest.Reject(&doc, []string{err.Error()})
	}
	return doc, ctx.Err()
}

// Verify는 저장한 JSON 바이트를 원본과 확인한다. 읽기 코드를 쓰지 않는다.
func (r Reader) Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte) error {
	return verifier.Verify(ctx, ref, path, saved, verifier.Limits(r.Limits))
}

// WriteJSON은 읽은 결과를 out에 저장하고, 저장한 파일을 다시 읽어 Verify한다.
func (r Reader) WriteJSON(ctx context.Context, ref model.SourceRef, path, out string) (model.Document, error) {
	if err := ingest.GuardOutput(out, []string{path}, nil); err != nil {
		return model.Document{}, fmt.Errorf("docx: %w", err)
	}
	doc, err := r.Read(ctx, ref, path)
	if err != nil {
		return doc, err
	}
	doc, err = ingest.Write(out, doc, func(saved []byte) error { return r.Verify(ctx, ref, path, saved) })
	if err != nil {
		return doc, fmt.Errorf("docx: %w", err)
	}
	return doc, nil
}

func emptyDocument(ref model.SourceRef) model.Document {
	return model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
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
		return emptyDocument(ref), fmt.Errorf("docx: %w", err)
	}
	return doc, nil
}
