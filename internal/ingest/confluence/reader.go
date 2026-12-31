// Package confluence는 로컬의 Confluence storage 형식 파일을 읽는다.
//
// 입력은 path(<이름>.xhtml)와 같은 폴더의 <이름>.meta.json, <이름>.attachments/다.
// 네트워크는 쓰지 않으며 첨부는 있는지만 확인하고 열지 않는다.
package confluence

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"

	"kl/internal/ingest"
	"kl/internal/ingest/track"
	"kl/internal/model"
)

const (
	// DefaultMaxBytes는 계약의 limits.file_mb 예시값(30MB)이다.
	DefaultMaxBytes int64 = 30 << 20
	maxDepth              = 256
)

// Reader는 ingest.Reader 계약의 Confluence 구현이다.
type Reader struct {
	MaxBytes int64 // 0 이하면 DefaultMaxBytes
	Debug    bool  // 참이면 trace.units에 원본 단위 전체의 결말을 낸다.
}

var (
	errTooLarge = ingest.ErrTooLarge
	errNotPlain = ingest.ErrNotPlain
	errDTD      = track.ErrDirective
	errDepth    = track.ErrDepth
)

// Read는 결과를 JSON으로 만든 바이트를 원본 XML과 대사한 뒤 돌려준다.
// 어긋나면 status는 failed가 되고 이유를 누락으로 남긴다. 파일로 저장할 때는
// 저장한 바이트까지 다시 읽어 확인하는 WriteJSON을 쓴다.
//
// 원본 내용의 문제(손상, 상한 초과 등)를 Document의 status와 gaps로 알린다.
// error는 파일을 열 수 없거나 ctx가 끝난 경우처럼 결과를 만들 수 없을 때만 낸다.
func (r Reader) Read(ctx context.Context, ref model.SourceRef, path string) (model.Document, error) {
	doc, data, err := r.convert(ctx, ref, path)
	if err != nil || doc.Trace == nil {
		return doc, err
	}
	saved, err := encode(doc)
	if err != nil {
		return doc, fmt.Errorf("confluence: %w", err)
	}
	ingest.Reject(&doc, reconcile(data, saved))
	return doc, ctx.Err()
}

// convert는 대사 전의 결과와 읽은 원본 바이트를 낸다.
func (r Reader) convert(ctx context.Context, ref model.SourceRef, path string) (model.Document, []byte, error) {
	var data []byte
	doc := model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
	if err := ctx.Err(); err != nil {
		return doc, nil, err
	}
	limit := r.MaxBytes
	if limit <= 0 {
		limit = DefaultMaxBytes
	}
	stop := func(status, reason string, err error) (model.Document, []byte, error) {
		doc.Status = status
		doc.Ref = ref
		doc.Cells = nil
		doc.Blocks = []model.Block{}
		doc.Gaps = []model.Gap{{Loc: "document", Reason: reason, Detail: err.Error()}}
		doc.Ignored = map[string]int{}
		doc.Trace = nil
		doc.SourceValues = nil
		return doc, data, nil
	}

	const ext = ".xhtml"
	if len(path) < len(ext) || !strings.EqualFold(path[len(path)-len(ext):], ext) {
		return stop("unsupported", "unsupported", errors.New(".xhtml 파일이 아님"))
	}
	stem := path[:len(path)-len(ext)]

	data, err := ingest.ReadFile(path, limit)
	switch {
	case errors.Is(err, errTooLarge):
		return stop("rejected", "limit", err)
	case errors.Is(err, errNotPlain):
		return stop("rejected", "unsupported", err)
	case err != nil:
		return doc, nil, fmt.Errorf("confluence: %w", err)
	}

	// 본문이 손상돼도 별도 파일에서 확인한 제목과 식별자는 남긴다.
	if err := readMeta(stem+".meta.json", limit, &doc); err != nil {
		return stop("rejected", "limit", err)
	}
	metaGaps := doc.Gaps
	doc.Gaps = []model.Gap{}
	w := &walker{ctx: ctx, doc: &doc, attachments: stem + ".attachments", debug: r.Debug}
	root, instructions, err := track.Parse(ctx, data, doc.Ignored,
		track.Options{MaxDepth: maxDepth, Entity: xml.HTMLEntity, Name: qualified})
	if err == nil {
		doc.SourceValues = originalValues(root)
		w.body(root, instructions)
		err = w.err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return doc, nil, ctxErr
	}
	switch {
	case errors.Is(err, errDTD):
		return stop("rejected", "unsupported", err)
	case errors.Is(err, errDepth), errors.Is(err, errTooLarge):
		return stop("rejected", "limit", err)
	case err != nil:
		return stop("failed", "corrupt", err)
	}

	if len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		w.gap("document", "empty", "읽을 글이 없음")
	}
	doc.Gaps = append(doc.Gaps, metaGaps...)
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	return doc, data, nil
}

// readMeta는 메타데이터 문제를 누락으로 적는다. 크기 초과만 error로 낸다.
func readMeta(path string, limit int64, doc *model.Document) error {
	add := func(reason, detail string) {
		doc.Gaps = append(doc.Gaps, model.Gap{Loc: "document", Reason: reason, Detail: "meta.json: " + detail})
	}
	data, err := ingest.ReadFile(path, limit)
	switch {
	case errors.Is(err, errTooLarge):
		return fmt.Errorf("meta.json: %w", err)
	case errors.Is(err, fs.ErrNotExist):
		add("metadata_missing", "파일 없음")
		return nil
	case err != nil:
		add("metadata_missing", "읽을 수 없음")
		return nil
	}
	// encoding/json은 깨진 바이트를 U+FFFD로 바꿔 통과시킨다.
	if !utf8.Valid(data) {
		add("corrupt", "UTF-8이 아닌 바이트가 있음")
		return nil
	}
	var meta map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&meta); err != nil {
		add("corrupt", err.Error())
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		add("corrupt", "JSON 뒤에 다른 내용이 있음")
		return nil
	}
	// 경계 공백은 필수값 누락 판단에만 사용한다. 큰 ID도 float64를 거치지 않는다.
	first := func(fields ...any) string {
		for _, field := range fields {
			switch v := field.(type) {
			case string:
				return v
			case json.Number:
				return v.String()
			}
		}
		return ""
	}
	space, _ := meta["space"].(map[string]any)
	doc.Title = first(meta["title"])
	doc.PageID = first(meta["id"], meta["pageId"], meta["page_id"])
	doc.SpaceID = first(meta["spaceId"], meta["space_id"], space["id"])
	doc.SpaceKey = first(meta["spaceKey"], meta["space_key"], space["key"], meta["space"])
	version := first(meta["version"])
	var missing []string
	for _, field := range []struct{ key, value string }{{"id", doc.PageID}, {"title", doc.Title}, {"version", version}} {
		if strings.TrimSpace(field.value) == "" {
			missing = append(missing, field.key)
		}
	}
	if len(missing) > 0 {
		add("metadata_missing", "없는 값: "+strings.Join(missing, ", "))
	}
	if doc.Ref.Revision == "" {
		doc.Ref.Revision = version
	}
	return nil
}

// originalValues는 속성과 매크로 인자의 원본 값을 XML 순서대로 보존한다.
// 인자 안에 꾸밈 요소가 있어도 글자 사이에 구분자를 추가하지 않는다.
func originalValues(root *node) []model.SourceValue {
	return track.Values(root, func(name string) bool {
		return strings.HasSuffix(name, ":parameter") || strings.HasSuffix(name, ":default-parameter")
	})
}

// qualified는 XHTML 이름공간을 생략한다. storage 형식의 ac:, ri:는 접두사 그대로다.
func qualified(n xml.Name) string {
	if n.Space == "" || n.Space == "http://www.w3.org/1999/xhtml" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}
