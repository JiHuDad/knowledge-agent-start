// Package check는 저장한 Confluence 읽기 결과를 원본과 확인한다.
//
// 읽기 패키지(confluence)를 import하지 않는다. 읽기와 함께 쓰는 것은 model의 타입뿐이다.
// 파일 읽기·XML 해석·합계·JSON 비교는 확인 쪽 공용 기반(xmlverify)을 쓰고, storage 형식의
// 해석 규칙·요소 분류·위치 규칙은 여기에 둔다.
package check

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

const defaultMaxBytes int64 = 30 << 20

var (
	errBig     = xmlverify.ErrTooLarge
	errSpecial = xmlverify.ErrNotPlain
	load       = xmlverify.ReadFile
)

// parse는 storage 형식의 해석 규칙(XHTML 이름공간 생략, HTML 개체)으로 XML을 읽는다.
func parse(data []byte) (*xmlverify.Node, error) {
	return xmlverify.ParseWith(data, xmlverify.Options{MaxDepth: maxDepth, Entity: xml.HTMLEntity, Name: qualified})
}

func qualified(n xml.Name) string {
	if n.Space == "" || n.Space == "http://www.w3.org/1999/xhtml" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// Verify는 저장한 JSON 바이트를 원본과 확인한다. 두 가지를 본다.
//
//  1. 원본 XML에서 출처·원본 값·순서·블록 글자를 뽑아 직접 대사한다(Source).
//  2. 원본 파일에서 기대 문서 전체를 계산해 모든 값을 비교한다(expected).
//
// maxBytes가 0 이하면 30MB다.
func Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	doc, err := xmlverify.Decode(saved)
	if err != nil {
		return fmt.Errorf("대사: 저장 JSON을 읽을 수 없음: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	debug := doc.Trace != nil && doc.Trace.Units != nil
	want, err := expected(ctx, ref, path, maxBytes, debug)
	if err != nil {
		return err
	}
	if doc.Status == "ok" || doc.Status == "partial" || doc.Trace != nil {
		if doc.Trace == nil {
			return errors.New("대사: 처리 합계가 없음")
		}
		data, err := load(path, maxBytes)
		if err != nil {
			return err
		}
		problems := Source(data, saved)
		if doc.Title != want.Title || doc.PageID != want.PageID || doc.SpaceID != want.SpaceID || doc.SpaceKey != want.SpaceKey {
			problems = append(problems, "원본 메타데이터 제목 또는 식별자 불일치")
		}
		if len(problems) > 0 {
			return fmt.Errorf("대사: %s", strings.Join(problems, "; "))
		}
	}
	if err := xmlverify.Compare(saved, want); err != nil {
		return fmt.Errorf("대사: %w", err)
	}
	return nil
}

func sibling(path, suffix string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + suffix
}
