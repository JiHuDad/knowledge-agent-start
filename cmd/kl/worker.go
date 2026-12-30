package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"kl/internal/ingest"
	"kl/internal/ingest/code"
	"kl/internal/ingest/confluence"
	"kl/internal/ingest/docx"
	"kl/internal/ingest/markdown"
	"kl/internal/ingest/pptx"
	"kl/internal/ingest/xlsx"
	"kl/internal/isolation"
	"kl/internal/model"
	"kl/internal/source"
)

// workerCommand는 사용법에 내지 않는 내부 명령이다. kl read가 자기 실행 파일을 이
// 명령으로 다시 실행해 문서 하나를 읽는다. 인자는 <사본 경로> <workerRequest JSON>이다.
const workerCommand = "__read-worker"

// workerGrace는 부모가 사라져도 작업자가 남지 않게 하는 자체 종료의 여유 시간이다.
const workerGrace = 5 * time.Second

type workerRequest struct {
	Ref          model.SourceRef `json:"ref"`
	Seconds      int             `json:"seconds"`
	MemoryMB     int             `json:"memory_mb"`
	FileBytes    int64           `json:"file_bytes"`
	UnzipBytes   int64           `json:"unzip_bytes"`
	ZipRatio     int64           `json:"zip_ratio"`
	ZipEntries   int             `json:"zip_entries"`
	IgnoreMacros []string        `json:"ignore_macros,omitempty"`
}

func (r workerRequest) limits() isolation.Limits {
	return isolation.Limits{MemoryBytes: int64(r.MemoryMB) << 20, CPUSeconds: r.Seconds}
}

// fileReader는 plan/design/0.md 1절의 ingest.Reader 계약이다.
type fileReader interface {
	Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error)
}

// runWorker는 사본 하나를 읽어 stdout에 Document JSON만 쓴다.
func runWorker(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var req workerRequest
	if len(args) != 2 || json.Unmarshal([]byte(args[1]), &req) != nil {
		fmt.Fprintln(stderr, "kl: 작업자 인자 오류")
		return exitUsage
	}
	if err := isolation.Apply(req.limits()); err != nil {
		fmt.Fprintf(stderr, "kl: 작업자 상한을 걸 수 없음: %v\n", err)
		return exitUnavailable
	}
	timeout := time.Duration(req.Seconds) * time.Second
	defer time.AfterFunc(timeout+workerGrace, func() { os.Exit(exitUnavailable) }).Stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	data, err := ingest.Encode(readCopy(ctx, req, args[0]))
	if err == nil {
		_, err = stdout.Write(data)
	}
	if err != nil {
		fmt.Fprintf(stderr, "kl: 작업자 출력 실패: %v\n", err)
		return exitUnavailable
	}
	return exitOK
}

// readCopy는 확장자에 맞는 리더로 사본을 읽는다. 리더의 error도 문서 결과로 바꾼다.
func readCopy(ctx context.Context, req workerRequest, local string) model.Document {
	ref := req.Ref
	var reader fileReader
	switch ext := extension(ref.Path); ext {
	case ".csv":
		f, err := os.Open(local)
		if err != nil {
			return readFailure(ref, err)
		}
		defer f.Close()
		// 내용 문제는 doc의 status와 gaps에 담겨 온다.
		doc, err := source.ReadCSVDocument(ctx, ref, f, source.WithCSVMaxBytes(req.FileBytes))
		if ctx.Err() != nil {
			return readFailure(ref, ctx.Err())
		}
		if err != nil && doc.Status == "ok" {
			return readFailure(ref, err)
		}
		return doc
	case ".xhtml":
		reader = confluence.Reader{MaxBytes: req.FileBytes}
	case ".md":
		reader = markdown.Reader{MaxBytes: req.FileBytes}
	case ".docx":
		reader = docx.Reader{Limits: docx.Limits{FileBytes: req.FileBytes, UnzipBytes: req.UnzipBytes,
			ZipRatio: req.ZipRatio, ZipEntries: req.ZipEntries}}
	case ".pptx":
		reader = pptx.Reader{Limits: pptx.Limits{FileBytes: req.FileBytes, UnzipBytes: req.UnzipBytes,
			ZipRatio: req.ZipRatio, ZipEntries: req.ZipEntries}}
	case ".xlsx":
		reader = xlsx.Reader{Limits: xlsx.Limits{FileBytes: req.FileBytes, UnzipBytes: req.UnzipBytes,
			ZipRatio: req.ZipRatio, ZipEntries: req.ZipEntries}}
	default:
		if !code.Supports(ref.Path) {
			return problem(ref, "unsupported", "unsupported", "지원하지 않는 확장자: "+ext)
		}
		// 작업자가 강제 종료돼도 부모가 사본과 함께 Ctags 입력을 정리한다.
		reader = code.Reader{MaxBytes: req.FileBytes, TempDir: filepath.Dir(local), IgnoreMacros: req.IgnoreMacros}
	}
	doc, err := reader.Read(ctx, ref, local)
	if err != nil {
		return readFailure(ref, err)
	}
	return doc
}

// decodeDocument는 작업자 출력이 요청한 원본의 온전한 Document 하나인지 확인한다.
func decodeDocument(data []byte, ref model.SourceRef) (model.Document, error) {
	var doc model.Document
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return doc, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return doc, errors.New("JSON 뒤에 다른 내용이 있음")
	}
	switch doc.Status {
	case "ok", "partial", "failed", "rejected", "unsupported":
	default:
		return doc, fmt.Errorf("알 수 없는 status %q", doc.Status)
	}
	if doc.Blocks == nil || doc.Gaps == nil || doc.Ignored == nil || (doc.Status == "ok") != (len(doc.Gaps) == 0) {
		return doc, errors.New("Document 양식이 아님")
	}
	if doc.Ref.SHA256 != ref.SHA256 {
		return doc, errors.New("다른 원본의 결과")
	}
	// 원본을 가리키는 값은 부모가 아는 값을 쓴다. 리더가 채울 수 있는 것은 revision뿐이다.
	revision := doc.Ref.Revision
	doc.Ref = ref
	if ref.Revision == "" {
		doc.Ref.Revision = revision
	}
	return doc, nil
}
