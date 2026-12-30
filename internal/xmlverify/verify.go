package xmlverify

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"unicode/utf8"

	"kl/internal/model"
)

// Decode는 저장한 JSON을 깨진 바이트, 모르는 키, 뒤따르는 내용 없이 읽는다.
func Decode(saved []byte) (model.Document, error) {
	var doc model.Document
	// encoding/json은 깨진 바이트를 U+FFFD로 바꿔 통과시킨다.
	if !utf8.Valid(saved) {
		return doc, errors.New("저장 JSON의 UTF-8 손상")
	}
	dec := json.NewDecoder(bytes.NewReader(saved))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return doc, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return doc, errors.New("JSON 뒤에 다른 내용이 있음")
	}
	return doc, nil
}

// Compare는 저장한 JSON이 원본에서 따로 계산한 기대 문서와 모든 키와 값에서 같은지
// 본다. 배열의 순서도 같아야 한다.
func Compare(saved []byte, want model.Document) error {
	if _, err := Decode(saved); err != nil {
		return err
	}
	expected, err := json.Marshal(want)
	if err != nil {
		return err
	}
	var a, b any
	if err := errors.Join(json.Unmarshal(saved, &a), json.Unmarshal(expected, &b)); err != nil {
		return err
	}
	if !reflect.DeepEqual(a, b) {
		return errors.New("저장 JSON이 원본에서 계산한 기대값과 다름")
	}
	return nil
}

var (
	ErrTooLarge = errors.New("파일 크기 상한 초과")
	ErrNotPlain = errors.New("일반 파일이 아님(링크 포함)")
)

// ReadFile은 확인할 원본을 읽는다. 링크가 아닌 일반 파일만 limit 바이트까지 읽는다.
// 변환기의 읽기(ingest.ReadFile)와 공유하지 않는다.
func ReadFile(path string, limit int64) ([]byte, error) {
	if info, err := os.Lstat(path); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, ErrNotPlain
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, err
}
