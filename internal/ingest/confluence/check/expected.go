package check

// 원본 파일에서 기대 문서를 계산한다.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// expected는 원본에서 나와야 하는 결과를 만든다. error는 원본을 열 수 없을 때만 낸다.
func expected(ctx context.Context, ref model.SourceRef, path string, limit int64, debug bool) (model.Document, error) {
	doc := model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
	// refused는 본문을 만들지 못한 결과다. 메타데이터에서 읽은 식별자는 남는다.
	refused := func(status, reason, detail string) (model.Document, error) {
		return model.Document{Ref: ref, Title: doc.Title, PageID: doc.PageID, SpaceID: doc.SpaceID, SpaceKey: doc.SpaceKey,
			Status: status, Blocks: []model.Block{}, Ignored: map[string]int{},
			Gaps: []model.Gap{{Loc: "document", Reason: reason, Detail: detail}}}, nil
	}
	if !strings.HasSuffix(strings.ToLower(path), ".xhtml") {
		return refused("unsupported", "unsupported", ".xhtml 파일이 아님")
	}
	data, err := load(path, limit)
	switch {
	case errors.Is(err, errBig):
		return refused("rejected", "limit", err.Error())
	case errors.Is(err, errSpecial):
		return refused("rejected", "unsupported", err.Error())
	case err != nil:
		return doc, fmt.Errorf("confluence: %w", err)
	}
	metaGaps, err := metadata(sibling(path, ".meta.json"), limit, &doc)
	if err != nil {
		return refused("rejected", "limit", err.Error())
	}
	root, err := parse(data)
	switch {
	case errors.Is(err, xmlverify.ErrDirective):
		return refused("rejected", "unsupported", "DOCTYPE 등 DTD 선언은 거부")
	case errors.Is(err, xmlverify.ErrDepth):
		return refused("rejected", "limit", "요소 중첩 상한 초과")
	case err != nil:
		return refused("failed", "corrupt", err.Error())
	}
	if root.Comments > 0 {
		doc.Ignored["#comment"] = root.Comments
	}
	d := &deriver{ctx: ctx, doc: &doc, attachments: sibling(path, ".attachments"),
		used: map[string]bool{}, locs: map[*xmlverify.Node]string{}}
	body := &stream{base: "body"}
	d.children(body, root)
	d.close(body)
	if d.err != nil {
		if ctx.Err() != nil {
			return doc, ctx.Err()
		}
		if errors.Is(d.err, errBig) {
			return refused("rejected", "limit", d.err.Error())
		}
		return refused("failed", "corrupt", d.err.Error())
	}
	d.leftovers(root)
	doc.SourceValues = expectation(root).Values
	doc.Trace = xmlverify.Tally(xmlverify.Units(root, skipAttr), doc.Gaps, debug)
	// 처리 지시문은 원본 단위 합계에 넣지 않으므로 합계 뒤에 적어도 된다.
	owners := d.ownerLocs()
	for _, p := range root.Instructions {
		d.report(owners[p.Owner], "unsupported", "처리 지시문: "+p.Value, unit{id: p.ID, kind: xmlverify.PI})
	}
	if len(doc.Blocks) == 0 && len(doc.Gaps) == 0 {
		d.report("document", "empty", "읽을 글이 없음")
	}
	doc.Gaps = append(doc.Gaps, metaGaps...)
	doc.Status = "ok"
	if len(doc.Gaps) > 0 {
		doc.Status = "partial"
	}
	return doc, ctx.Err()
}

// metadata는 식별자를 doc에 채우고 meta.json의 누락 행을 낸다. 크기 초과만 error다.
func metadata(path string, limit int64, doc *model.Document) ([]model.Gap, error) {
	problem := func(reason, detail string) ([]model.Gap, error) {
		return []model.Gap{{Loc: "document", Reason: reason, Detail: "meta.json: " + detail}}, nil
	}
	data, err := load(path, limit)
	switch {
	case errors.Is(err, errBig):
		return nil, fmt.Errorf("meta.json: %w", err)
	case errors.Is(err, fs.ErrNotExist):
		return problem("metadata_missing", "파일 없음")
	case err != nil:
		return problem("metadata_missing", "읽을 수 없음")
	case !utf8.Valid(data):
		return problem("corrupt", "UTF-8이 아닌 바이트가 있음")
	}
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // 큰 ID를 원문 그대로 둔다.
	if err := dec.Decode(&fields); err != nil {
		return problem("corrupt", err.Error())
	}
	if _, err := dec.Token(); err != io.EOF {
		return problem("corrupt", "JSON 뒤에 다른 내용이 있음")
	}
	space, _ := fields["space"].(map[string]any)
	pick := func(candidates ...any) string {
		for _, c := range candidates {
			switch v := c.(type) {
			case string:
				return v
			case json.Number:
				return string(v)
			}
		}
		return ""
	}
	doc.Title = pick(fields["title"])
	doc.PageID = pick(fields["id"], fields["pageId"], fields["page_id"])
	doc.SpaceID = pick(fields["spaceId"], fields["space_id"], space["id"])
	doc.SpaceKey = pick(fields["spaceKey"], fields["space_key"], space["key"], fields["space"])
	version := pick(fields["version"])
	if doc.Ref.Revision == "" {
		doc.Ref.Revision = version
	}
	var missing []string
	for i, v := range []string{doc.PageID, doc.Title, version} {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, []string{"id", "title", "version"}[i])
		}
	}
	if len(missing) > 0 {
		return problem("metadata_missing", "없는 값: "+strings.Join(missing, ", "))
	}
	return nil, nil
}

// unit은 누락 행에 연결할 원본 단위다.
type unit struct{ id, kind, name, value string }

func elementUnit(n *xmlverify.Node) unit { return unit{id: n.ID, kind: xmlverify.Element} }
func textUnit(n *xmlverify.Node) unit    { return unit{id: n.ID, kind: xmlverify.Text, value: n.Text} }
func attrUnit(n *xmlverify.Node, key string) unit {
	return unit{n.ID + "/@" + key, xmlverify.Attribute, key, n.Attrs[key]}
}

func attrKeys(n *xmlverify.Node) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(n.Attrs)), func(k string) bool { return skipAttr(n.Name, k) })
}

// own은 요소와 그 속성, 직접 쓴 글자다.
func own(n *xmlverify.Node) []unit {
	out := []unit{elementUnit(n)}
	for _, k := range attrKeys(n) {
		out = append(out, attrUnit(n, k))
	}
	for _, k := range n.Kids {
		if k.Name == "" {
			out = append(out, textUnit(k))
		}
	}
	return out
}

// subtree는 하위 트리의 모든 원본 단위다.
func subtree(n *xmlverify.Node) []unit {
	if n.Name == "" {
		return []unit{textUnit(n)}
	}
	out := []unit{elementUnit(n)}
	for _, k := range attrKeys(n) {
		out = append(out, attrUnit(n, k))
	}
	for _, k := range n.Kids {
		out = append(out, subtree(k)...)
	}
	return out
}

// words는 하위 글자를 앞뒤 공백을 떼어 원본 순서로 낸다.
func words(n *xmlverify.Node) (out []string) {
	if n.Name == "" {
		if t := strings.TrimSpace(n.Text); t != "" {
			return []string{t}
		}
		return nil
	}
	for _, k := range n.Kids {
		out = append(out, words(k)...)
	}
	return out
}

func labelled(n *xmlverify.Node) string {
	if w := words(n); len(w) > 0 {
		return n.Name + ": " + strings.Join(w, " ")
	}
	return n.Name
}

// attributeList는 모든 속성을 "이름=값"으로 적는다.
func attributeList(n *xmlverify.Node) string {
	parts := []string{n.Name}
	for _, k := range slices.Sorted(maps.Keys(n.Attrs)) {
		parts = append(parts, k+"="+n.Attrs[k])
	}
	return strings.Join(parts, " ")
}
