package track

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	ErrDirective = errors.New("DOCTYPE 등 DTD 선언은 거부")
	ErrDepth     = errors.New("요소 중첩 상한 초과")
)

// Node는 XML 요소 또는 글자(Name == "")다. ID 예: /p[1]/a[2], /p[1]/text()[1].
// 공백뿐인 글자는 Kids에 남지만 ID가 없고 원본 단위가 아니다.
type Node struct {
	Name, Text string
	Attrs      map[string]string
	AttrOrder  []string
	Kids       []*Node

	ID   string          // 원본 위치 ID
	Loc  string          // 걸어 본 요소의 출력 위치
	used map[string]bool // 블록에 반영한 속성
}

// Use는 속성이 블록(글자·병합·위치)에 반영됐음을 적는다.
func (n *Node) Use(key string) {
	if _, ok := n.Attrs[key]; !ok {
		return
	}
	if n.used == nil {
		n.used = map[string]bool{}
	}
	n.used[key] = true
}

// Instruction은 XML 선언이 아닌 처리 지시문 하나다. 읽지 않으므로 누락으로 보고한다.
type Instruction struct {
	ID, Value string
	Owner     *Node
}

// Options는 형식마다 다른 XML 해석 규칙이다.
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

// Parse는 XML 토큰을 종류마다 명시적으로 처리한다.
//   - 시작·끝 태그, 글자(CDATA 포함): 트리에 담는다.
//   - 주석: 의도적으로 제외하고 ignored에 개수만 남긴다.
//   - 처리 지시문: 맨 앞의 XML 선언만 문법으로 보고, 나머지는 누락으로 넘긴다.
//   - DOCTYPE 등 선언: 문서 전체를 거부한다.
//
// 돌려주는 루트는 원본 단위가 아니다.
func Parse(ctx context.Context, data []byte, ignored map[string]int, o Options) (*Node, []Instruction, error) {
	name := o.Name
	if name == nil {
		name = fullName
	}
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.Entity = o.Entity
	root := &Node{}
	stack := []*Node{root}
	var instructions []Instruction
	count := map[*Node]int{}
	first := true
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		top := stack[len(stack)-1]
		declaration := first
		first = false
		switch t := tok.(type) {
		case xml.StartElement:
			if o.MaxDepth > 0 && len(stack) > o.MaxDepth {
				return nil, nil, ErrDepth
			}
			n := &Node{Name: name(t.Name), Attrs: map[string]string{}}
			// encoding/xml은 중복 속성을 받아들이므로 여기서 손상으로 거른다.
			for _, a := range t.Attr {
				key := name(a.Name)
				if _, dup := n.Attrs[key]; dup {
					return nil, nil, fmt.Errorf("%s: 중복 속성 %s", n.Name, key)
				}
				n.Attrs[key] = a.Value
				n.AttrOrder = append(n.AttrOrder, key)
			}
			top.Kids = append(top.Kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			top.Kids = append(top.Kids, &Node{Text: string(t)})
		case xml.Comment:
			ignored["#comment"]++
		case xml.ProcInst:
			if declaration && t.Target == "xml" {
				continue
			}
			value := "<?" + t.Target
			if len(t.Inst) > 0 {
				value += " " + string(t.Inst)
			}
			count[top]++
			instructions = append(instructions, Instruction{Value: value + "?>", Owner: top,
				ID: fmt.Sprintf("/processing-instruction()[%d]", count[top])})
		case xml.Directive:
			return nil, nil, ErrDirective
		default:
			return nil, nil, fmt.Errorf("알 수 없는 XML 토큰 %T", t)
		}
	}
	if len(stack) != 1 {
		return nil, nil, errors.New("닫히지 않은 요소가 있음")
	}
	number(root)
	for i := range instructions {
		instructions[i].ID = instructions[i].Owner.ID + instructions[i].ID
	}
	return root, instructions, nil
}

// number는 같은 이름 형제의 순번으로 원본 위치 ID를 매긴다.
func number(n *Node) {
	seen := map[string]int{}
	for _, k := range n.Kids {
		name := k.Name
		if name == "" {
			if strings.TrimSpace(k.Text) == "" {
				continue
			}
			name = "text()"
		}
		seen[name]++
		k.ID = fmt.Sprintf("%s/%s[%d]", n.ID, name, seen[name])
		number(k)
	}
}
