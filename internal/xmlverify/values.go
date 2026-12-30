package xmlverify

import (
	"fmt"

	"kl/internal/model"
)

// DiffValues는 원본 값의 개수·순서·출처·값을 대조한다. 공백 제거, 유니코드 정규화,
// 부분 문자열 검색을 하지 않는다. 처음 어긋난 자리 하나만 낸다.
func DiffValues(want, got []model.SourceValue) (problems []string) {
	if len(got) != len(want) {
		problems = append(problems, fmt.Sprintf("원본 값 개수 불일치: XML %d, JSON %d", len(want), len(got)))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			return append(problems, fmt.Sprintf("원본 값 또는 순서 불일치: source_values[%d] %s", i, want[i].Source))
		}
	}
	return problems
}
