package markdown_test

// T140의 차단 결함 B1~B9, A1~A3 회귀 시험. 기대값은 원본에서 직접 적었다.
// readAndVerify는 모든 입력에서 독립 검증기까지 통과하는지 본다.

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kl/internal/ingest/markdown"
	"kl/internal/ingest/markdown/check"
	"kl/internal/model"
)

type want struct {
	blocks []string // "loc kind[:깊이] 글"
	gaps   []string // "loc reason detail"
	values []string // "source value"
}

func read(t *testing.T, src string) model.Document {
	t.Helper()
	path := writeTempMD(t, "회귀 입력.md", []byte(src))
	return readAndVerify(t, markdown.Reader{}, model.SourceRef{Source: "docs", Path: "회귀 입력.md"}, path)
}

func check1(t *testing.T, src string, w want) model.Document {
	t.Helper()
	doc := read(t, src)
	var got want
	for _, b := range doc.Blocks {
		kind := b.Kind
		if b.ListDepth > 0 {
			kind += ":" + string(rune('0'+b.ListDepth))
		}
		got.blocks = append(got.blocks, b.Loc+" "+kind+" "+b.Text)
	}
	for _, g := range doc.Gaps {
		got.gaps = append(got.gaps, g.Loc+" "+g.Reason+" "+g.Detail)
	}
	for _, v := range doc.SourceValues {
		got.values = append(got.values, v.Source+" "+v.Value)
	}
	for _, c := range []struct {
		name      string
		got, want []string
	}{{"blocks", got.blocks, w.blocks}, {"gaps", got.gaps, w.gaps}, {"source_values", got.values, w.values}} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("입력 %q\n%s:\n got  %q\n want %q", src, c.name, c.got, c.want)
		}
	}
	status := "ok"
	if len(w.gaps) > 0 {
		status = "partial"
	}
	if doc.Status != status {
		t.Errorf("입력 %q: status %q, want %q", src, doc.Status, status)
	}
	return doc
}

func list(s ...string) []string { return s }

func TestT149ContainerComments(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		blocks    []model.Block
	}{
		{"quote", "> <!-- 안 닫힘\n<!-- 메모 --> **본문**\n", []model.Block{
			{Loc: "L1-L2", Kind: "quote", Text: "안 닫힘\n**본문**"},
		}},
		{"list", "- <!-- 할 일\n\n<!-- 메모 -->> 인용\n", []model.Block{
			{Loc: "L1-L1", Kind: "list_item", Text: "할 일", ListDepth: 1},
			{Loc: "L3-L3", Kind: "quote", Text: "인용"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// B1은 읽기 결과를 직접 대조한다. 주석 뒤 인용의 검증 거부는 MD-N8이다.
			ref := model.SourceRef{Source: "docs", Path: "주석 시험.md"}
			path := writeTempMD(t, ref.Path, []byte(tc.src))
			doc, err := (markdown.Reader{}).Read(context.Background(), ref, path)
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(tc.src, "\n")
			if doc.Status != "partial" || len(doc.Gaps) != 1 || doc.Gaps[0].Loc != "L1-L1" ||
				doc.Gaps[0].Reason != "corrupt" || doc.Gaps[0].Detail != "닫히지 않은 HTML 주석: "+first ||
				doc.Ignored["#comment"] != 1 {
				t.Fatalf("주석 보고 오류: %+v", doc)
			}
			if !reflect.DeepEqual(doc.Blocks, tc.blocks) {
				t.Errorf("주석 앞뒤 블록이 다름: %+v", doc.Blocks)
			}
		})
	}
}

func TestT149AdjacentComments(t *testing.T) {
	doc := check1(t, "<!-- 하나 --> <!-- 둘\n이어짐 --> 뒤\n", want{
		blocks: list("L2-L2 paragraph 뒤"),
	})
	if doc.Ignored["#comment"] != 2 {
		t.Fatalf("주석 수 오류: %v", doc.Ignored)
	}
}

func TestT149RejectTextDeletion(t *testing.T) {
	for _, tc := range []struct{ name, src, original, tampered string }{
		{"punctuation", "주의 (필수) \"규정\" [스펙](https://example.invalid/spec)!\n", "주의 (필수) \"규정\" 스펙!", "주의 필수 규정 스펙"},
		{"linkSpaces", "참고 [스펙](https://example.invalid/spec) 문서 확인\n", "참고 스펙 문서 확인", "참고스펙문서확인"},
		{"angles", "조건 x<y 이고 z>0 [스펙](https://example.invalid/spec)\n", "조건 x<y 이고 z>0 스펙", "조건 xy 이고 z0 스펙"},
		{"commentSpaces", "<!-- memo --> 첫째 둘째 셋째\n", "첫째 둘째 셋째", "첫째둘째셋째"},
		{"inlineComment", "앞 <!-- 메모 --> 뒤\n", "앞  뒤", "앞 뒤"},
		{"trailingComment", "앞\t뒤 <!-- 메모 -->\n", "앞\t뒤", "앞뒤"},
		{"label", "[안 [필수] (값)!](<경로 공백> '제목')\n", "안 [필수] (값)!", "안 필수 (값)!"},
		{"sameTitle", "제목 [설명](url \"제목\") 끝\n", "제목 설명 끝", "설명 끝"},
		{"auto", "참고 <https://example.invalid/x>!\n", "참고 https://example.invalid/x!", "참고 https://example.invalid/x"},
		{"reference", "[참고][id] '필수'\n\n[id]: local\n", "참고 '필수'", "참고 필수"},
		{"image", "![설명](a) [보기](a) !\n", "설명 보기 !", "설명 보기 "},
		{"code", "예시 `[x](a)` [보기](a)\n", "예시 `[x](a)` 보기", "예시 `x` 보기"},
		{"lineBreak", "앞 [설명](a)\n다음 줄\n", "앞 설명\n다음 줄", "앞 설명다음 줄"},
		{"shortcut", "[x] 내용\n\n[x]: url\n", "x 내용", "x내용"},
		{"bracketInComment", "설명 [링크 <!-- ] --> 표시](url) 뒤\n", "설명 링크  표시 뒤", "설명 링크 표시 뒤"},
		{"unclosed", "참고 `<!--` <!-- 열림\n", "참고 `<!--` <!-- 열림", "참고 `!--` <!-- 열림"},
		{"escaped", "앞 [설명](url) 뒤 \\<https://example.invalid>\n", "앞 설명 뒤 \\<https://example.invalid>", "앞 설명 뒤 \\https://example.invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := model.SourceRef{Source: "docs", Path: "변조 시험.md"}
			path := writeTempMD(t, ref.Path, []byte(tc.src))
			doc := readAndVerify(t, markdown.Reader{}, ref, path)
			if len(doc.Blocks) != 1 || doc.Blocks[0].Text != tc.original {
				t.Fatalf("원래 블록 글이 다름: %+v", doc.Blocks)
			}
			doc.Blocks[0].Text = tc.tampered
			saved, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if err := check.Verify(context.Background(), ref, path, saved, 0); err == nil {
				t.Errorf("변조 통과: %q", tc.tampered)
			}
		})
	}
}

func TestT153RejectTextDeletion(t *testing.T) {
	const table = "|항목|내용|\n|---|---|\n|공백 확인|또 하나|\n"
	for _, tc := range []struct {
		name, src, loc, original, tampered string
	}{
		{"MD-R1", table, "L3-L3/c[1]", "공백 확인", "공백확인"},
		{"MD-R1-second", table, "L3-L3/c[2]", "또 하나", "또하나"},
		{"MD-R1-tab", "| 항목\t내용 |\n|---|\n", "L1-L1/c[1]", "항목\t내용", "항목내용"},
		{"MD-R2", "# 보기 필수#\n", "L1-L1", "보기 필수#", "보기 필수"},
		{"MD-R2-closing", "## 보기 필수## ###  \n", "L1-L1", "보기 필수##", "보기 필수#"},
		{"MD-R2-setext", "제목 #\n===\n", "L1-L2", "제목 #", "제목"},
		{"MD-R3", "- [x] 확인 보기\n", "L1-L1", "[x] 확인 보기", "x] 확인 보기"},
		{"MD-R3-empty", "- [ ] 확인 보기\n", "L1-L1", "[ ] 확인 보기", "확인 보기"},
		{"MD-R3-upper", "1. [X] 확인 보기\n", "L1-L1", "[X] 확인 보기", "[X 확인 보기"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := model.SourceRef{Source: "docs", Path: "한글 경로/검증 시험.md"}
			path := writeTempMD(t, "검증 시험.md", []byte(tc.src))
			doc := readAndVerify(t, markdown.Reader{}, ref, path)
			for i, b := range doc.Blocks {
				if b.Loc != tc.loc {
					continue
				}
				if doc.Status != "ok" || b.Text != tc.original {
					t.Fatalf("원래 결과가 다름: %+v", doc)
				}
				doc.Blocks[i].Text = tc.tampered
				saved, err := json.Marshal(doc)
				if err != nil {
					t.Fatal(err)
				}
				if check.Verify(context.Background(), ref, path, saved, 0) == nil {
					t.Errorf("%s: 변조 통과: %q", tc.loc, tc.tampered)
				}
				return
			}
			t.Fatalf("%s 블록 없음: %+v", tc.loc, doc.Blocks)
		})
	}
}

func TestT153LinkMarkup(t *testing.T) {
	check1(t, "[세부 규칙](./rules.md)\n", want{
		blocks: list("L1-L1 paragraph 세부 규칙"),
		values: list("L1-L1/link ./rules.md", "L1-L1/link_markup [세부 규칙](./rules.md)"),
	})
	// 값 정렬 순서와 등장 순서가 달라도 표시 글과 주소의 짝이 남는다.
	check1(t, "[가](z.md) [나](a.md) [가](z.md)\n", want{
		blocks: list("L1-L1 paragraph 가 나 가"),
		values: list("L1-L1/link a.md", "L1-L1/link z.md", "L1-L1/link z.md",
			"L1-L1/link_markup [가](z.md)", "L1-L1/link_markup [가](z.md)", "L1-L1/link_markup [나](a.md)"),
	})
	check1(t, "| 규칙 |\n|---|\n| [보기](<..\\한글 경로\\규칙.md>) |\n", want{
		blocks: list("L1-L1/c[1] table_cell 규칙", "L3-L3/c[1] table_cell 보기"),
		values: list("L3-L3/c[1]/link ..\\한글 경로\\규칙.md", "L3-L3/c[1]/link_markup [보기](<..\\한글 경로\\규칙.md>)"),
	})
	check1(t, "[세부 규칙][규정]\n\n[규정]: ./rules.md\n", want{
		blocks: list("L1-L1 paragraph 세부 규칙"),
		values: list("L1-L1/link ./rules.md", "L1-L1/link_ref [세부 규칙][규정]", "L3-L3/link_def [규정]: ./rules.md"),
	})
}

// B1·B2: 주석
func TestRegressionComments(t *testing.T) {
	check1(t, "# 절차\n\n<!-- TODO --> 전원을 먼저 차단한다\n\n끝\n", want{
		blocks: list("L1-L1 heading 절차", "L3-L3 paragraph 전원을 먼저 차단한다", "L5-L5 paragraph 끝"),
	})
	check1(t, "앞\n<!--\n메모\n--> 뒤 본문\n끝\n", want{
		blocks: list("L1-L1 paragraph 앞", "L4-L5 paragraph 뒤 본문\n끝"),
	})
	check1(t, "<!-- a --> 중요한 경고\n", want{blocks: list("L1-L1 paragraph 중요한 경고")})
	check1(t, "<!-- a --><!-- b --> 둘 뒤\n", want{blocks: list("L1-L1 paragraph 둘 뒤")})
	check1(t, "앞 <!-- 중간 --> 뒤\n", want{blocks: list("L1-L1 paragraph 앞  뒤")})
	check1(t, "앞\n\n<!-- 안 닫힘\n\n# 제목\n본문\n", want{
		blocks: list("L1-L1 paragraph 앞", "L3-L3 paragraph 안 닫힘", "L5-L5 heading 제목", "L6-L6 paragraph 본문"),
		gaps:   list("L3-L3 corrupt 닫히지 않은 HTML 주석: <!-- 안 닫힘"),
	})
	check1(t, "글 <!-- 안 닫힘\n", want{
		blocks: list("L1-L1 paragraph 글 <!-- 안 닫힘"),
		gaps:   list("L1-L1 corrupt 닫히지 않은 HTML 주석: 글 <!-- 안 닫힘"),
	})
	doc := check1(t, "<!-- 주석뿐 -->\n", want{gaps: list("document empty 읽을 글이 없음")})
	if doc.Ignored["#comment"] != 1 {
		t.Errorf("ignored = %v", doc.Ignored)
	}
}

// B3: 코드 안의 글은 그대로 둔다.
func TestRegressionCodeProtection(t *testing.T) {
	check1(t, "주석은 `<!-- 이렇게 -->` 쓴다\n", want{blocks: list("L1-L1 paragraph 주석은 `<!-- 이렇게 -->` 쓴다")})
	check1(t, "호출 `handlers[i](ctx)` 한다\n", want{blocks: list("L1-L1 paragraph 호출 `handlers[i](ctx)` 한다")})
	check1(t, "타입은 `List<String>` 이다\n", want{blocks: list("L1-L1 paragraph 타입은 `List<String>` 이다")})
	check1(t, "여는 `<!--` 기호\n", want{blocks: list("L1-L1 paragraph 여는 `<!--` 기호")})
	check1(t, "    <!-- keep -->\n    x = 1\n", want{blocks: list("L1-L2 code <!-- keep -->\nx = 1")})
	check1(t, "> ```xml\n> <!-- 설정 -->\n> ```\n", want{blocks: list("L1-L3 code <!-- 설정 -->")})
	check1(t, "```\n\n  [a](b) x<y  \n\n```\n", want{blocks: list("L1-L5 code \n  [a](b) x<y  \n")})
	check1(t, "조건 x<y 이고 z>0\n", want{blocks: list("L1-L1 paragraph 조건 x<y 이고 z>0")})
}

// B4·B5·A1: 링크와 그림
func TestRegressionLinksAndImages(t *testing.T) {
	check1(t, "[![build](badge.png)](https://example.invalid/ci)\n", want{
		blocks: list("L1-L1 paragraph build"),
		gaps: list("L1-L1 external_ref 외부 링크: https://example.invalid/ci",
			"L1-L1 image 이미지: ![build](badge.png)"),
		values: list("L1-L1/image ![build](badge.png)", "L1-L1/link https://example.invalid/ci",
			"L1-L1/link_markup [![build](badge.png)](https://example.invalid/ci)"),
	})
	check1(t, "![구성도][d]\n\n[d]: https://example.invalid/a.png\n", want{
		blocks: list("L1-L1 paragraph 구성도"),
		gaps:   list("L1-L1 image 이미지: ![구성도][d]"),
		values: list("L1-L1/image ![구성도][d]", "L1-L1/image_url https://example.invalid/a.png",
			"L3-L3/link_def [d]: https://example.invalid/a.png"),
	})
	check1(t, "[문서][r]\n\n[r]: https://example.invalid/d\n", want{
		blocks: list("L1-L1 paragraph 문서"),
		gaps:   list("L1-L1 external_ref 외부 링크: https://example.invalid/d"),
		values: list("L1-L1/link https://example.invalid/d", "L1-L1/link_ref [문서][r]",
			"L3-L3/link_def [r]: https://example.invalid/d"),
	})
	check1(t, "[a [b] c](https://example.invalid/x)\n", want{
		blocks: list("L1-L1 paragraph a [b] c"),
		gaps:   list("L1-L1 external_ref 외부 링크: https://example.invalid/x"),
		values: list("L1-L1/link https://example.invalid/x", "L1-L1/link_markup [a [b] c](https://example.invalid/x)"),
	})
	check1(t, "[설계](./설계_(v2).md)\n", want{
		blocks: list("L1-L1 paragraph 설계"),
		values: list("L1-L1/link ./설계_(v2).md", "L1-L1/link_markup [설계](./설계_(v2).md)"),
	})
	check1(t, "[설계](<./설계 (v2).md> \"제목\") 와 [앵커](#절)\n", want{
		blocks: list("L1-L1 paragraph 설계 와 앵커"),
		values: list("L1-L1/link #절", "L1-L1/link ./설계 (v2).md",
			"L1-L1/link_markup [설계](<./설계 (v2).md> \"제목\")", "L1-L1/link_markup [앵커](#절)", "L1-L1/link_title 제목"),
	})
	check1(t, "보기 <https://example.invalid/a> 와 https://example.invalid/b.\n", want{
		blocks: list("L1-L1 paragraph 보기 https://example.invalid/a 와 https://example.invalid/b."),
		gaps: list("L1-L1 external_ref 외부 링크: https://example.invalid/a",
			"L1-L1 external_ref 외부 링크: https://example.invalid/b"),
		values: list("L1-L1/link https://example.invalid/a", "L1-L1/link https://example.invalid/b"),
	})
}

// B6과 추가 누락: 표
func TestRegressionTables(t *testing.T) {
	check1(t, "| 식 | 뜻 |\n|---|---|\n| a \\| b | 또는 |\n", want{
		blocks: list("L1-L1/c[1] table_cell 식", "L1-L1/c[2] table_cell 뜻",
			"L3-L3/c[1] table_cell a \\| b", "L3-L3/c[2] table_cell 또는"),
	})
	doc := check1(t, "| a |\n|---|\n| 1 |\n# 제목 | 부\n본문\n", want{
		blocks: list("L1-L1/c[1] table_cell a", "L3-L3/c[1] table_cell 1", "L4-L4 heading 제목 | 부", "L5-L5 paragraph 본문"),
	})
	if h := doc.Blocks[3].Headings; !reflect.DeepEqual(h, list("제목 | 부")) {
		t.Errorf("headings = %q", h)
	}
	check1(t, "| a | b |\n|---|---|\n| 1 | 2 | 넘침 | [x](y) |\n| 3 |\n", want{
		blocks: list("L1-L1/c[1] table_cell a", "L1-L1/c[2] table_cell b",
			"L3-L3/c[1] table_cell 1", "L3-L3/c[2] table_cell 2", "L4-L4/c[1] table_cell 3"),
		gaps: list("L3-L3/c[3] unsupported 표의 열 수를 넘는 칸: 넘침",
			"L3-L3/c[4] unsupported 표의 열 수를 넘는 칸: [x](y)"),
	})
	check1(t, "| 식 | 뜻 |\n|---|---|\n| `a|b` | 설명 |\n", want{
		blocks: list("L1-L1/c[1] table_cell 식", "L1-L1/c[2] table_cell 뜻",
			"L3-L3/c[1] table_cell `a", "L3-L3/c[2] table_cell b`"),
		gaps: list("L3-L3/c[1] unsupported 표 안 코드의 | 뒤쪽: | `a|b` | 설명 |",
			"L3-L3/c[3] unsupported 표의 열 수를 넘는 칸: 설명"),
	})
	check1(t, "> | a |\n> |---|\n> | `x\\|y` |\n", want{
		blocks: list("L1-L1/c[1] table_cell a", "L3-L3/c[1] table_cell `x\\|y`"),
	})
}

// B7·A2·A3: BOM, CR, 첫 줄 수평선
func TestRegressionBOMAndLineEndings(t *testing.T) {
	doc := check1(t, "\ufeff# A\n## B\n본문\n", want{
		blocks: list("L1-L1 heading A", "L2-L2 heading B", "L3-L3 paragraph 본문"),
	})
	if h := doc.Blocks[2].Headings; !reflect.DeepEqual(h, list("A", "B")) {
		t.Errorf("headings = %q", h)
	}
	check1(t, "\ufeff---\ntitle: x\n---\n\n# 제목\n", want{
		blocks: list("L1-L3 frontmatter title: x", "L5-L5 heading 제목"),
	})
	check1(t, "# 제목\r\r본문\r", want{blocks: list("L1-L1 heading 제목", "L3-L3 paragraph 본문")})
	check1(t, "# 제목\r\n\r\n본문\r\n둘\r\n", want{blocks: list("L1-L1 heading 제목", "L3-L4 paragraph 본문\n둘")})
	for _, src := range []string{
		"---\n\n# 제목\n![그림](a.png)\n\n---\n",
		"---\n# 제목\n![그림](a.png)\n\n---\n",
	} {
		doc := read(t, src)
		if doc.Ignored["hr"] != 2 || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != "image" ||
			doc.Blocks[0].Kind != "heading" || doc.Blocks[0].Text != "제목" {
			t.Errorf("%q: %+v", src, doc)
		}
	}
}

// B8: 목록 깊이는 AST의 중첩을 따른다.
func TestRegressionListDepth(t *testing.T) {
	for _, src := range []string{
		"- a\n    - b\n        - c\n",
		"- a\n\t- b\n\t\t- c\n",
		"1. a\n   1. b\n      1. c\n",
	} {
		check1(t, src, want{blocks: list("L1-L1 list_item:1 a", "L2-L2 list_item:2 b", "L3-L3 list_item:3 c")})
	}
	check1(t, "- 첫 줄\n  이어지는 줄\n\n  둘째 문단\n- [x] 끝\n", want{
		blocks: list("L1-L2 list_item:1 첫 줄\n이어지는 줄", "L4-L4 paragraph 둘째 문단", "L5-L5 list_item:1 [x] 끝"),
	})
}

// B9: 목록 안 4칸 들여쓰기 코드 펜스
func TestRegressionFenceInList(t *testing.T) {
	doc := check1(t, "1. 실행\n\n    ```yaml\n    - name: x\n    <!-- y -->\n    ```\n", want{
		blocks: list("L1-L1 list_item:1 실행", "L3-L6 code - name: x\n<!-- y -->"),
	})
	if doc.Blocks[1].Language != "yaml" {
		t.Errorf("language = %q", doc.Blocks[1].Language)
	}
}

func TestRegressionUnusedDefinitions(t *testing.T) {
	check1(t, "본문\n\n[^a]: 안 쓴 각주 [링크](u)\n    둘째 줄\n\n[b]: ./b.md\n[c]: https://example.invalid/c \"이름\"\n", want{
		blocks: list("L1-L1 paragraph 본문"),
		gaps: list("L3-L4 unsupported 쓰이지 않은 각주 정의: [^a]: 안 쓴 각주 [링크](u)\n    둘째 줄",
			"L6-L6 unsupported 쓰이지 않은 링크 참조 정의: [b]: ./b.md",
			"L7-L7 external_ref 쓰이지 않은 링크 참조 정의: [c]: https://example.invalid/c \"이름\""),
	})
	check1(t, "본문[^a]\n\n[^a]: 쓴 각주\n", want{
		blocks: list("L1-L1 paragraph 본문[^a]", "L3-L3 footnote 쓴 각주"),
		values: list("L3-L3/footnote [^a]:"),
	})
}

// 흔하지 않지만 정상인 구문이 거짓 누락이나 검증 거부가 되면 안 된다.
func TestRegressionEdgeSyntax(t *testing.T) {
	check1(t, "[자리]() 링크\n", want{
		blocks: list("L1-L1 paragraph 자리 링크"),
		values: list("L1-L1/link_ref [자리]()"),
	})
	check1(t, "- > 인용\n", want{blocks: list("L1-L1 quote 인용")})
	check1(t, "1.\n-\n", want{gaps: list("document empty 읽을 글이 없음")})
	check1(t, "<!--> 뒤\n", want{blocks: list("L1-L1 paragraph 뒤")})
	check1(t, "\t> 코드\n", want{blocks: list("L1-L1 code > 코드")})
	check1(t, "본문[^a]\n\n[^a]: 예시:\n\n    ```\n    x = 1\n    ```\n", want{
		blocks: list("L1-L1 paragraph 본문[^a]", "L3-L3 footnote 예시:", "L5-L7 code x = 1"),
		values: list("L3-L3/footnote [^a]:"),
	})
}

func TestRegressionSetextAndHTMLBlock(t *testing.T) {
	doc := check1(t, "제목\n===\n\n둘\n---\n\n본문\n", want{
		blocks: list("L1-L2 heading 제목", "L4-L5 heading 둘", "L7-L7 paragraph 본문"),
	})
	if h := doc.Blocks[2].Headings; !reflect.DeepEqual(h, list("제목", "둘")) {
		t.Errorf("headings = %q", h)
	}
	check1(t, "<div>\n숨은 본문\n</div>\n", want{
		gaps:   list("L1-L3 unsupported Raw HTML: <div>\n숨은 본문\n</div>"),
		values: list("L1-L3/html <div>\n숨은 본문\n</div>"),
	})
}

// 크거나 한글·공백이 든 문서도 검증까지 통과한다.
func TestLargeDocument(t *testing.T) {
	src := strings.Repeat("## 절\n\n본문 [링크](./a.md) 글\n\n- 항목\n\n| a |\n|---|\n| 1 |\n\n", 2000)
	if doc := read(t, src); doc.Status != "ok" || len(doc.Blocks) != 10000 {
		t.Fatalf("status=%s blocks=%d", doc.Status, len(doc.Blocks))
	}
}

// 흔한 설치 문서: 배지, 목록 안 코드, 인용 안 목록·코드, 표, HTML, 각주 안 코드.
// 읽은 결과가 빠짐없이 검증까지 통과해야 한다.
func TestRealisticDocument(t *testing.T) {
	doc := read(t, `# 설치 안내

[![CI](https://img.example.invalid/b.svg)](https://ci.example.invalid) [![라이선스][lic-img]][lic]

## 절차

1. 저장소를 받는다

    `+"```"+`bash
    git clone <URL> && cd app   # <!-- 그대로 -->
    `+"```"+`

2. 설정한다:
   - `+"`config[0].name`"+` 을 바꾼다
   - [ ] 확인 (자세히는 [문서](docs/설치_(v2).md#설정 "설정 문서") 참고)

       들여쓴 코드 한 줄

> **주의**: 전원을 끈다.[^warn]
>
> - 인용 목록

| 옵션 | 설명 | 기본 |
|:-----|:----:|-----:|
| `+"`-v`"+` | 자세히 \| 로그 | off |

<details>
<summary>더 보기</summary>

숨은 **본문**<br>
</details>

각주 본문[^code] 참고. ~~옛 값~~ 새 값 &lt;tag&gt; \*별\*

[^warn]: 반드시 지킨다.
[^code]: 예시:

    `+"```"+`
    x = 1
    `+"```"+`

---

<!--
여러 줄 주석
-->

[lic]: https://example.invalid/license
[lic-img]: https://img.example.invalid/l.svg
`)
	text := ""
	for _, b := range doc.Blocks {
		text += b.Text + "\n"
	}
	for _, want := range []string{"git clone <URL> && cd app   # <!-- 그대로 -->", "`config[0].name` 을 바꾼다",
		"들여쓴 코드 한 줄", `자세히 \| 로그`, "숨은 **본문**<br>", "x = 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("본문에 %q 없음", want)
		}
	}
}
