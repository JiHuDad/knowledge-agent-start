// Package check는 PPTX 사본을 다시 열어 읽기 결과 JSON 전체를 대사한다.
package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// Limits는 원본 바이트, 해제 바이트, 압축비, ZIP 항목 수의 상한이다.
type Limits struct {
	FileBytes, UnzipBytes, ZipRatio int64
	ZipEntries                      int
}

type stop struct{ status, reason, detail string }

func (s *stop) Error() string { return s.detail }

func invalid(format string, args ...any) error {
	return &stop{"failed", "corrupt", fmt.Sprintf(format, args...)}
}

func deny(reason, format string, args ...any) error {
	return &stop{"rejected", reason, fmt.Sprintf(format, args...)}
}

// Verify는 JSON의 내용을 근거로 읽을 부품이나 검증 범위를 정하지 않는다.
func Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte, limits Limits) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 재귀적으로 키를 확인하기 전에 표준 디코더의 중첩 제한을 적용한다.
	if !json.Valid(saved) {
		return errors.New("pptx: 잘못된 JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(saved))
	dec.UseNumber()
	if err := distinct(dec); err != nil {
		return fmt.Errorf("pptx JSON: %w", err)
	}
	d := &audit{ctx: ctx, doc: model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}}
	err := d.derive(path, limits)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var s *stop
	if errors.As(err, &s) {
		// 어느 단계에서 중단됐든 부분 결과나 처리 합계는 허용하지 않는다.
		d.doc = model.Document{Ref: ref, Status: s.status, Blocks: []model.Block{}, Ignored: map[string]int{},
			Gaps: []model.Gap{{Loc: "document", Reason: s.reason, Detail: s.detail}}}
	} else if err != nil {
		return fmt.Errorf("pptx 원본: %w", err)
	}
	if err := xmlverify.Compare(saved, d.doc); err != nil {
		return fmt.Errorf("pptx: %w", err)
	}
	return ctx.Err()
}

// Compare가 객체로 디코딩하기 전에 같은 계층의 키를 확인한다.
// JSON 이스케이프가 풀린 키를 비교하며 배열 원소 사이에는 키를 공유하지 않는다.
func distinct(dec *json.Decoder) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("객체 키가 문자열이 아님")
			}
			folded := strings.ToUpper(name)
			if seen[folded] {
				return fmt.Errorf("중복 키 %q", name)
			}
			seen[folded] = true
			if err := distinct(dec); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for dec.More() {
			if err := distinct(dec); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token()
	return err
}
