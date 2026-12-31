// Package check는 저장한 Markdown 읽기 결과를 원본과 독립적으로 확인한다.
//
// Markdown을 다시 해석하지 않는다. 저장한 블록·누락·원본 값이 loc이 가리키는 원본 줄에서
// 나올 수 있는지, 원본 줄의 글자가 빠짐없이 결과에 있는지를 본다. 읽기 패키지(markdown)와
// 그 도우미, Markdown 라이브러리를 import하지 않는다.
package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

const defaultMaxBytes int64 = 30 << 20

// Verify는 저장한 JSON 바이트를 원본 Markdown 파일과 대조한다.
// maxBytes가 0 이하면 30MB다.
func Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	got, err := xmlverify.Decode(saved)
	if err != nil {
		return fmt.Errorf("대사: 저장 JSON을 읽을 수 없음: %w", err)
	}
	if err := exactKeys(saved, got); err != nil {
		return fmt.Errorf("대사: %w", err)
	}
	if got.Ref != ref || got.Title != "" || got.PageID != "" || got.SpaceID != "" || got.SpaceKey != "" || got.Trace != nil || len(got.Cells) > 0 {
		return errors.New("대사: 문서 정보가 원본과 다름")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	refused := func(status, reason, detail string) error {
		return xmlverify.Compare(saved, model.Document{Ref: ref, Status: status, Blocks: []model.Block{},
			Gaps: []model.Gap{{Loc: "document", Reason: reason, Detail: detail}}, Ignored: map[string]int{}})
	}
	if !strings.HasSuffix(strings.ToLower(path), ".md") {
		return refused("unsupported", "unsupported", ".md 파일이 아님")
	}
	data, err := xmlverify.ReadFile(path, maxBytes)
	switch {
	case errors.Is(err, xmlverify.ErrTooLarge):
		return refused("rejected", "limit", "파일 크기 상한 초과")
	case errors.Is(err, xmlverify.ErrNotPlain):
		return refused("rejected", "unsupported", "일반 파일이 아님(링크 포함)")
	case err != nil:
		return fmt.Errorf("대사: %w", err)
	case !utf8.Valid(data):
		return refused("failed", "corrupt", "UTF-8이 아닌 바이트가 있음")
	case bytes.IndexByte(data, 0) >= 0:
		return refused("failed", "corrupt", "NUL 바이트가 포함됨")
	}
	if err := checkDocument(newSource(string(data)), got); err != nil {
		return fmt.Errorf("대사: %w", err)
	}
	return ctx.Err()
}

// exactKeys는 모든 객체 계층의 중복 키(대소문자 무시)를 거부하고, 저장한 키와 값이
// 타입이 내는 것과 똑같은지 본다. encoding/json은 대소문자가 다른 키도 받아들인다.
func exactKeys(saved []byte, doc model.Document) error {
	if err := uniqueKeys(json.NewDecoder(bytes.NewReader(saved))); err != nil {
		return err
	}
	again, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	var a, b any
	if err := errors.Join(json.Unmarshal(saved, &a), json.Unmarshal(again, &b)); err != nil {
		return err
	}
	if !reflect.DeepEqual(a, b) {
		return errors.New("저장 JSON의 키나 값이 양식과 다름")
	}
	return nil
}

// uniqueKeys는 다음 JSON 값 하나를 읽으며 모든 객체 계층의 중복 키를 거부한다.
func uniqueKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	open, nested := tok.(json.Delim)
	if !nested {
		return nil
	}
	keys := map[string]bool{}
	for dec.More() {
		if open == '{' {
			tok, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := tok.(string)
			if keys[strings.ToLower(key)] {
				return fmt.Errorf("저장 JSON에 중복 키 %q", key)
			}
			keys[strings.ToLower(key)] = true
		}
		if err := uniqueKeys(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}
