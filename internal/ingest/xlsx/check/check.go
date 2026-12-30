// Package check는 저장한 Excel 읽기 결과를 원본과 확인한다.
//
// 읽기 패키지(xlsx)와 그 도우미(ingest, ingest/track)를 import하지 않는다. 함께 쓰는 것은
// model의 타입과 확인 쪽 공용 기반(xmlverify)뿐이다. ZIP 열기, 상한, 시트 해석 규칙,
// 위치 규칙은 여기에 따로 구현한다.
//
// 누락 행의 안내 문구는 읽기의 자유다. 위치, 이유, 원본 단위 목록이 같아야 하고 빠진
// 원본 값이 Detail에 원문 그대로 있어야 한다. 그 밖의 모든 키와 값은 완전히 같아야 한다.
package check

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kl/internal/model"
	"kl/internal/xmlverify"
)

// Limits는 읽을 때와 같은 상한이다. 0 이하면 30MB, 200MB, 100, 5000이다.
type Limits struct {
	FileBytes  int64
	UnzipBytes int64
	ZipRatio   int64
	ZipEntries int
}

// refusal은 본문 없이 끝나야 하는 원본이다.
type refusal struct{ status, reason string }

func (r refusal) Error() string { return r.status + "/" + r.reason }

var (
	errMacro     = refusal{"rejected", "macro"}
	errLimit     = refusal{"rejected", "limit"}
	errUnsafe    = refusal{"rejected", "unsupported"}
	errEncrypted = refusal{"rejected", "encrypted"}
	errOther     = refusal{"unsupported", "unsupported"}
	errCorrupt   = refusal{"failed", "corrupt"}
)

// wanted는 원본에 있어야 하는 누락 행이다.
type wanted struct {
	loc, reason string
	sources     []string
	values      []string // Detail에 원문 그대로 있어야 하는 값
}

// Verify는 저장한 JSON 바이트를 원본에서 따로 계산한 기대와 확인한다.
func Verify(ctx context.Context, ref model.SourceRef, path string, saved []byte, limits Limits) error {
	got, err := xmlverify.Decode(saved)
	if err != nil {
		return fmt.Errorf("대사: 저장 JSON을 읽을 수 없음: %w", err)
	}
	want := model.Document{Ref: ref, Blocks: []model.Block{}, Gaps: []model.Gap{}, Ignored: map[string]int{}}
	d, err := derive(ctx, path, limits)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var no refusal
	switch {
	case errors.As(err, &no):
		want.Status = no.status
		detail := ""
		if len(got.Gaps) == 1 {
			detail = got.Gaps[0].Detail
		}
		if detail == "" {
			return fmt.Errorf("대사: %v 결과에는 이유를 적은 누락 1건이 있어야 함", no)
		}
		want.Gaps = []model.Gap{{Loc: "document", Reason: no.reason, Detail: detail}}
	case err != nil:
		return fmt.Errorf("대사: %w", err)
	default:
		if problems := matchGaps(d.gaps, got.Gaps); len(problems) > 0 {
			return fmt.Errorf("대사: %s", strings.Join(problems, "; "))
		}
		if problems := xmlverify.DiffValues(d.values, got.SourceValues); len(problems) > 0 {
			return fmt.Errorf("대사: %s", strings.Join(problems, "; "))
		}
		if problems := diffBlocks(d.blocks, got.Blocks); len(problems) > 0 {
			return fmt.Errorf("대사: %s", strings.Join(problems, "; "))
		}
		want.Title, want.SourceValues, want.Blocks = d.title, d.values, d.blocks
		want.Gaps, want.Ignored = got.Gaps, d.ignored
		want.Status = "ok"
		if len(d.gaps) > 0 {
			want.Status = "partial"
		}
		want.Trace = xmlverify.Tally(d.units, got.Gaps, got.Trace != nil && got.Trace.Units != nil)
	}
	if err := xmlverify.Compare(saved, want); err != nil {
		return fmt.Errorf("대사: %w", err)
	}
	return nil
}

func diffBlocks(want, got []model.Block) []string {
	if len(want) != len(got) {
		return []string{fmt.Sprintf("블록 수가 다름: 원본 %d, 결과 %d", len(want), len(got))}
	}
	for i, w := range want {
		g := got[i]
		if g.Loc != w.Loc || g.Kind != w.Kind || g.Text != w.Text || g.RowSpan != w.RowSpan || g.ColSpan != w.ColSpan || g.Hidden != w.Hidden {
			return []string{fmt.Sprintf("blocks[%d] %s가 원본과 다름", i, w.Loc)}
		}
	}
	return nil
}

// matchGaps는 기대 누락과 저장된 누락을 하나씩 짝짓는다.
func matchGaps(want []wanted, got []model.Gap) (problems []string) {
	key := func(loc, reason string, sources []string) string {
		s := slices.Clone(sources)
		slices.Sort(s)
		return loc + "\x00" + reason + "\x00" + strings.Join(s, "\x00")
	}
	open := map[string][]string{}
	for _, g := range got {
		k := key(g.Loc, g.Reason, g.Sources)
		open[k] = append(open[k], g.Detail)
	}
	holds := func(detail string, values []string) bool {
		for _, v := range values {
			if !strings.Contains(detail, v) {
				return false
			}
		}
		return true
	}
	// 값이 많은 행부터 짝지어야 같은 위치·이유의 행이 서로를 가로채지 않는다.
	size := func(w wanted) (n int) {
		for _, v := range w.values {
			n += len(v)
		}
		return n
	}
	want = slices.Clone(want)
	slices.SortStableFunc(want, func(a, b wanted) int { return size(b) - size(a) })
	for _, w := range want {
		k := key(w.loc, w.reason, w.sources)
		i := slices.IndexFunc(open[k], func(detail string) bool { return holds(detail, w.values) })
		if i < 0 {
			problems = append(problems, fmt.Sprintf("누락 보고가 없거나 내용이 다름: %s %s %q", w.loc, w.reason, w.values))
			continue
		}
		open[k] = slices.Delete(open[k], i, i+1)
	}
	if len(got) != len(want) {
		problems = append(problems, fmt.Sprintf("누락 수가 다름: 원본 %d, 결과 %d", len(want), len(got)))
	}
	return problems
}
