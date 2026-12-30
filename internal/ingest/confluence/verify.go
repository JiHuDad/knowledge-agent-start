package confluence

// 결과의 저장. 저장과 다시 읽기는 ingest가, 저장한 JSON의 확인은 check 패키지가 한다.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"kl/internal/ingest"
	verifier "kl/internal/ingest/confluence/check"
	"kl/internal/model"
)

func encode(doc model.Document) ([]byte, error) { return ingest.Encode(doc) }

// reconcile은 저장 바이트를 원본 XML과 대사한다. 구현은 읽기와 분리된 check에 있다.
func reconcile(source, saved []byte) []string { return verifier.Source(source, saved) }

// Verify는 저장한 JSON 바이트를 원본과 확인한다. 읽기 코드를 호출하지 않는 check
// 패키지가 원본에서 기대값을 따로 계산한다.
func (r Reader) Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte) error {
	return verifier.Verify(ctx, ref, path, saved, r.MaxBytes)
}

// WriteJSON은 읽은 결과를 out에 저장하고, 저장한 파일을 다시 읽어 Verify한다.
// 확인에 실패하면 out을 failed 결과로 바꾸고 error를 낸다.
func (r Reader) WriteJSON(ctx context.Context, ref model.SourceRef, path, out string) (model.Document, error) {
	if err := guardOutput(path, out); err != nil {
		return model.Document{}, fmt.Errorf("confluence: %w", err)
	}
	doc, err := r.Read(ctx, ref, path)
	if err != nil {
		return doc, err
	}
	doc, err = ingest.Write(out, doc, func(saved []byte) error { return r.Verify(ctx, ref, path, saved) })
	if err != nil {
		return doc, fmt.Errorf("confluence: %w", err)
	}
	return doc, nil
}

// guardOutput은 출력 경로가 원본(본문, 메타데이터, 첨부)을 덮어쓰지 않게 한다.
func guardOutput(path, out string) error {
	if strings.HasSuffix(strings.ToLower(out), ".meta.json") {
		return fmt.Errorf("출력은 .meta.json이 아닌 .json이어야 함: %s", out)
	}
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	return ingest.GuardOutput(out, []string{path, stem + ".meta.json"}, []string{stem + ".attachments"})
}
