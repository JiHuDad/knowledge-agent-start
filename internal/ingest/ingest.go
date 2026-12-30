// Package ingest는 형식별 Reader가 함께 쓰는 원본 읽기와 결과 저장을 담는다.
//
// 형식 규칙은 모른다. 원본 요소의 추적은 track 패키지가, 저장한 결과의 확인은
// xmlverify 패키지가 맡는다. 이 패키지는 확인 코드를 import하지 않고 확인 함수를 받는다.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"kl/internal/model"
)

var (
	ErrTooLarge = errors.New("파일 크기 상한 초과")
	ErrNotPlain = errors.New("일반 파일이 아님(링크 포함)")
)

// ReadFile은 링크가 아닌 일반 파일만 limit 바이트까지 읽는다.
func ReadFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotPlain
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

// Encode는 결과를 저장 형식으로 만든다. 원본 값의 <, >, &를 바꿔 쓰지 않는다.
func Encode(doc model.Document) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(doc)
	return b.Bytes(), err
}

// Reject는 대사에 실패한 결과가 ok나 partial로 쓰이지 않게 한다.
func Reject(doc *model.Document, problems []string) {
	for _, p := range problems {
		doc.Status = "failed"
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: "document", Reason: "unsupported", Detail: "대사: " + p})
	}
}

// Write는 doc을 out에 저장하고, 저장한 파일을 다시 읽어 verify로 확인한다.
// 확인에 실패하면 out을 failed 결과로 바꾸고 error를 낸다. out이 원본이 아닌지는
// 호출 전에 GuardOutput으로 확인한다.
func Write(out string, doc model.Document, verify func(saved []byte) error) (model.Document, error) {
	if verify == nil {
		return doc, errors.New("확인 함수가 없음")
	}
	if err := Save(out, doc); err != nil {
		return doc, err
	}
	saved, err := os.ReadFile(out)
	if err != nil {
		return doc, err
	}
	if doc.Status == "failed" && doc.Trace != nil {
		return doc, errors.New("대사 실패. 누락 목록을 확인")
	}
	if err := verify(saved); err != nil {
		Reject(&doc, []string{err.Error()})
		return doc, errors.Join(err, Save(out, doc))
	}
	return doc, nil
}

// GuardOutput은 out이 .json이고 원본 파일이나 원본 폴더 안이 아닌지 확인한다.
// 없는 원본 경로는 건너뛴다.
func GuardOutput(out string, files, dirs []string) error {
	if !strings.HasSuffix(strings.ToLower(out), ".json") {
		return fmt.Errorf("출력은 .json이어야 함: %s", out)
	}
	target, targetErr := os.Stat(out)
	for _, in := range files {
		if info, err := os.Stat(in); err == nil && targetErr == nil && os.SameFile(info, target) {
			return fmt.Errorf("출력이 원본과 같은 파일: %s", out)
		}
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	for _, in := range dirs {
		guarded, err := os.Stat(in)
		if err != nil {
			continue
		}
		for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
			if info, err := os.Stat(dir); err == nil && os.SameFile(info, guarded) {
				return fmt.Errorf("출력이 원본 폴더 안: %s", out)
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return nil
}

// Save는 임시 파일을 거쳐 바꿔치기한다. out이 링크여도 대상 파일은 건드리지 않는다.
func Save(out string, doc model.Document) (err error) {
	data, err := Encode(doc)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(out), ".kl-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	_, werr := f.Write(data)
	if err = errors.Join(werr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), out)
}
