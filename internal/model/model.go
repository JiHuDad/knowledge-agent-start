// Package model은 0단계 설계 계약의 읽기 결과 타입을 담는다.
package model

// SourceRef는 원본 1개를 가리킨다. Source는 kl.yaml의 name이다.
type SourceRef struct {
	Source   string `json:"source"`
	Path     string `json:"path"`
	Revision string `json:"revision"`
	SHA256   string `json:"sha256"`
}

// Block은 위치가 붙은 글 1덩어리다.
type Block struct {
	Header     string   `json:"header,omitempty"`
	Table      string   `json:"table,omitempty"`
	Loc        string   `json:"loc"`
	Kind       string   `json:"kind"`
	Text       string   `json:"text"`
	AttachedTo []string `json:"attached_to,omitempty"`
	Headings   []string `json:"headings,omitempty"`
	RowSpan    int      `json:"row_span,omitempty"`
	ColSpan    int      `json:"col_span,omitempty"`
	Hidden     bool     `json:"hidden,omitempty"`
	ListDepth  int      `json:"list_depth,omitempty"` // 첫 목록 항목은 1
	// 표 칸은 여러 문단을 하나로 합치므로 문단별 깊이도 보존한다.
	ParagraphDepths []int `json:"paragraph_depths,omitempty"`
	// Language는 코드 매크로에 지정한 언어의 원본 값이다.
	Language string `json:"language,omitempty"`
}

// SourceValue는 표시용 글자와 별개인 XML 속성 또는 설정의 원본 값이다.
type SourceValue struct {
	Source string `json:"source"`
	Value  string `json:"value"`
}

// Gap은 읽지 못한 것이다. 문서 전체 문제면 Loc = "document".
type Gap struct {
	After  string `json:"after,omitempty"`
	Loc    string `json:"loc"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	// Sources는 이 행이 보고하는 원본 단위(요소·글자·속성)의 위치 ID다.
	Sources []string `json:"sources,omitempty"`
}

// Count는 원본 단위 한 종류의 처리 합계다. Total = Handled + Reported.
type Count struct {
	Total    int `json:"total"`
	Handled  int `json:"handled"`
	Reported int `json:"reported"`
}

// Unit은 디버그 출력에서만 내는 원본 단위 하나의 결말이다.
type Unit struct {
	ID       string `json:"id"`
	Reported bool   `json:"reported"`
}

// Trace는 원본 추적 내역이다. Units는 디버그 옵션에서만 채운다.
type Trace struct {
	Elements   Count  `json:"elements"`
	Texts      Count  `json:"texts"`
	Attributes Count  `json:"attributes"`
	Units      []Unit `json:"units,omitempty"`
}

// Cell preserves the geometry of a cell without a text block.
type Cell struct {
	Loc     string `json:"loc"`
	RowSpan int    `json:"row_span,omitempty"`
	ColSpan int    `json:"col_span,omitempty"`
	Header  string `json:"header,omitempty"`
}

// Document는 원본 1개의 읽기 결과다.
type Document struct {
	Cells        []Cell         `json:"cells,omitempty"`
	Ref          SourceRef      `json:"ref"`
	Title        string         `json:"title,omitempty"`
	PageID       string         `json:"page_id,omitempty"`
	SpaceID      string         `json:"space_id,omitempty"`
	SpaceKey     string         `json:"space_key,omitempty"`
	SourceValues []SourceValue  `json:"source_values,omitempty"`
	Status       string         `json:"status"`
	Blocks       []Block        `json:"blocks"`
	Gaps         []Gap          `json:"gaps"`
	Ignored      map[string]int `json:"ignored"`
	Trace        *Trace         `json:"trace,omitempty"` // 원본을 파싱하지 못하면 없다.
}

// Report는 kl read의 문서별 결과와 원본 조회 실패를 기록한다.
type Report struct {
	ToolVersion  string     `json:"tool_version"`
	ConfigSHA256 string     `json:"config_sha256"`
	DurationMS   int64      `json:"duration_ms"`
	Documents    []Document `json:"documents"`
	SourceErrors []Gap      `json:"source_errors"`
}
