package xmlverify

// 확인 쪽의 XML 해석이다. 변환기의 해석 코드(ingest/track)와 공유하지 않는다.

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Node는 XML 요소 또는 글자(Name == "")다. ID 예: /p[1]/a[2], /p[1]/text()[1].
type Node struct {
	ID, Name, Text string
	Attrs          map[string]string
	AttrOrder      []string
	Content        string // 하위 글자의 원문. 공백 전용 노드도 포함한다.
	Kids           []*Node
	Blank          bool // 공백뿐인 글자가 있었음(원본 단위는 아니다)
	// Flow는 Kids에 공백뿐인 글자(ID 없음)까지 원본 순서로 담는다.
	Flow []*Node
	// 아래 두 값은 루트에만 채운다.
	Instructions []Instruction // XML 선언이 아닌 처리 지시문(원본 순서)
	Comments     int           // 의도적으로 제외한 주석 수
}

// Instruction은 처리 지시문 하나다. Owner는 속한 요소의 ID(최상위는 "")다.
type Instruction struct{ ID, Owner, Value string }

var (
	ErrDirective = errors.New("XML 선언부의 DTD 등은 허용하지 않음")
	ErrDepth     = errors.New("XML 중첩 상한 초과")
)

// Options는 형식마다 다른 XML 해석 규칙이다. 확인 패키지가 정해서 넘긴다.
type Options struct {
	MaxDepth int                   // 0 이하면 제한 없음
	Entity   map[string]string     // 추가로 허용할 개체 이름
	Name     func(xml.Name) string // nil이면 "공간:이름"
}

func fullName(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// Parse는 XML 조각을 읽는다. 돌려주는 루트는 원본 단위가 아니다.
func Parse(data []byte) (*Node, error) {
	return ParseWith(data, Options{})
}

// ParseLimited는 저장 JSON의 주장을 신뢰하지 않고 XML 중첩 상한을 적용한다.
func ParseLimited(data []byte, maxDepth int) (*Node, error) {
	return ParseWith(data, Options{MaxDepth: maxDepth})
}

// ParseWith는 형식의 해석 규칙을 적용해 XML을 읽는다.
func ParseWith(data []byte, o Options) (*Node, error) {
	name := o.Name
	if name == nil {
		name = fullName
	}
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.Entity = o.Entity
	root := &Node{}
	stack := []*Node{root}
	seen := []map[string]int{{}}
	// 텍스트를 한 번만 이어 쓰고 요소별 시작 위치로 잘라 쓴다.
	var content strings.Builder
	var starts []int
	add := func(n *Node, name string) {
		top := stack[len(stack)-1]
		at := seen[len(seen)-1]
		at[name]++
		n.ID = fmt.Sprintf("%s/%s[%d]", top.ID, name, at[name])
		top.Kids = append(top.Kids, n)
		top.Flow = append(top.Flow, n)
	}
	instructions := map[string]int{}
	first := true
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		declaration := first
		first = false
		// 읽기와 마찬가지로 모든 토큰 종류를 명시적으로 처리한다.
		switch t := tok.(type) {
		case xml.Directive:
			return nil, ErrDirective
		case xml.Comment:
			root.Comments++
		case xml.ProcInst:
			if declaration && t.Target == "xml" {
				continue
			}
			value := "<?" + t.Target
			if len(t.Inst) > 0 {
				value += " " + string(t.Inst)
			}
			owner := stack[len(stack)-1].ID
			instructions[owner]++
			root.Instructions = append(root.Instructions, Instruction{Owner: owner, Value: value + "?>",
				ID: fmt.Sprintf("%s/processing-instruction()[%d]", owner, instructions[owner])})
		case xml.StartElement:
			if o.MaxDepth > 0 && len(stack) > o.MaxDepth {
				return nil, ErrDepth
			}
			n := &Node{Name: name(t.Name), Attrs: map[string]string{}}
			for _, a := range t.Attr {
				key := name(a.Name)
				if _, exists := n.Attrs[key]; exists {
					return nil, fmt.Errorf("%s: 중복 속성 %s", n.Name, key)
				}
				n.Attrs[key] = a.Value
				n.AttrOrder = append(n.AttrOrder, key)
			}
			starts = append(starts, content.Len())
			add(n, n.Name)
			stack, seen = append(stack, n), append(seen, map[string]int{})
		case xml.EndElement:
			stack[len(stack)-1].Content = content.String()[starts[len(starts)-1]:]
			starts = starts[:len(starts)-1]
			stack, seen = stack[:len(stack)-1], seen[:len(seen)-1]
		case xml.CharData:
			content.Write(t)
			if strings.TrimSpace(string(t)) != "" {
				add(&Node{Text: string(t)}, "text()")
			} else {
				top := stack[len(stack)-1]
				top.Blank = true
				top.Flow = append(top.Flow, &Node{Text: string(t)})
			}
		default:
			return nil, fmt.Errorf("알 수 없는 XML 토큰 %T", t)
		}
	}
	if len(stack) != 1 {
		return nil, errors.New("닫히지 않은 요소가 있음")
	}
	return root, nil
}
