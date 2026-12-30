// Package isolation은 원본 하나를 읽는 작업자 프로세스를 띄우고 상한을 적용한다
// (plan/design/0.md 6절, AGENTS.md 3-4). 문서 형식은 모른다.
//
// 부모는 Run으로 작업자를 실행해 시간과 출력 크기를 제한하고, 작업자는 원본을 읽기
// 전에 Apply로 자기 메모리·CPU 상한을 건다.
package isolation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits는 작업자 하나의 상한이다. 0 이하인 값은 적용하지 않는다.
type Limits struct {
	MemoryBytes int64
	CPUSeconds  int
}

// Spec은 작업자 실행 하나다. 셸을 거치지 않고 Path를 Args 배열로 실행하며
// Env에 명시한 환경 변수만 넘긴다.
type Spec struct {
	Path      string
	Args      []string
	Dir       string
	Env       []string // KEY=value 형식. nil과 빈 목록 모두 부모 환경을 상속하지 않는다.
	Stdin     io.Reader
	MaxOutput int64  // stdout 상한(바이트)
	Limits    Limits // 작업자가 스스로 거는 상한. 여기서는 실패 원인 판별에 쓴다.
}

// Failure는 작업자가 결과를 내지 못한 이유다. Reason은 timeout, limit, crash 중 하나다.
type Failure struct{ Reason, Detail string }

func (f *Failure) Error() string { return f.Reason + ": " + f.Detail }

const maxStderr = 64 << 10

// capped는 limit 바이트까지만 담는다. bytes.Buffer를 끼워 넣지 않는 것은 ReadFrom이
// 드러나면 io.Copy가 상한을 건너뛰기 때문이다.
type capped struct {
	buf      bytes.Buffer
	limit    int64
	exceeded bool
	onExceed func()
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.limit - int64(c.buf.Len())
	if int64(len(p)) <= room {
		return c.buf.Write(p)
	}
	c.buf.Write(p[:max(room, 0)])
	c.exceeded = true
	if c.onExceed == nil {
		return len(p), nil // 넘친 부분은 버리고 계속 받는다.
	}
	c.onExceed()
	return 0, errors.New("출력 상한 초과")
}

func (c *capped) redactedLine(redact func(string) string) string {
	line := c.buf.String()
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	} else if c.exceeded {
		// 상한에서 잘린 비밀값은 가림 규칙으로 안전하게 식별할 수 없다.
		return "[가림:stderr 상한 초과]"
	}
	if line == "" {
		return ""
	}
	return strings.TrimSpace(redact(line))
}

// Run은 작업자를 실행해 stdout을 돌려준다. 시간 상한은 ctx의 마감이다. 마감이나 출력
// 상한을 넘으면 작업자를 강제 종료한다. 작업자의 실패는 *Failure로, 호출자의 취소는
// context.Canceled로 낸다.
func Run(ctx context.Context, spec Spec) ([]byte, error) {
	return RunWithRedaction(ctx, spec, nil)
}

// RunWithRedaction은 Run과 같되, redact를 주면 실패 시 종료 코드와 가린
// stderr 첫 줄을 Detail에 담는다. 원문을 자르기 전에 가림을 적용한다.
func RunWithRedaction(ctx context.Context, spec Spec, redact func(string) string) ([]byte, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if spec.Env == nil {
		spec.Env = []string{} // nil이면 부모 환경을 물려받는다.
	}
	stdout := &capped{limit: spec.MaxOutput, onExceed: cancel}
	stderr := &capped{limit: maxStderr}
	state, err := runCommand(runCtx, spec, stdout, stderr)
	failure := func(reason, detail string) ([]byte, error) {
		if redact != nil {
			if state != nil && state.ExitCode() >= 0 {
				detail += fmt.Sprintf(" (exit code %d)", state.ExitCode())
			}
			if line := stderr.redactedLine(redact); line != "" {
				detail += ": stderr: " + line
			}
		}
		return nil, &Failure{reason, detail}
	}
	switch {
	case stdout.exceeded:
		return failure("limit", fmt.Sprintf("작업자 출력이 상한(%d바이트)을 넘음", spec.MaxOutput))
	case err == nil:
		return stdout.buf.Bytes(), nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failure("timeout", "시간 상한을 넘어 작업자를 강제 종료함")
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	message := stderr.buf.String()
	switch {
	case outOfMemory(message):
		if redact != nil {
			return failure("limit", "작업자가 메모리 상한을 넘음")
		}
		return nil, &Failure{"limit", "작업자가 메모리 상한을 넘음: " + firstLine(message)}
	case cpuExceeded(state, spec.Limits):
		return failure("limit", fmt.Sprintf("작업자가 CPU 상한(%d초)을 넘음", spec.Limits.CPUSeconds))
	}
	if redact != nil {
		if state == nil {
			return failure("crash", "작업자 실행 실패: "+firstLine(redact(err.Error())))
		}
		return failure("crash", "작업자 비정상 종료")
	}
	detail := "작업자 비정상 종료: " + err.Error()
	if line := firstLine(message); line != "" {
		detail += ": " + line
	}
	return nil, &Failure{"crash", detail}
}

// outOfMemory는 Go 런타임이 할당 실패로 끝날 때 남기는 문구를 찾는다.
func outOfMemory(stderr string) bool {
	for _, mark := range []string{"runtime: out of memory", "fatal error: out of memory",
		"cannot allocate memory", "runtime: VirtualAlloc of"} {
		if strings.Contains(stderr, mark) {
			return true
		}
	}
	return false
}

func cpuExceeded(state *os.ProcessState, l Limits) bool {
	return enforced && state != nil && l.CPUSeconds > 0 &&
		osCPUExceeded(state, time.Duration(l.CPUSeconds)*time.Second)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 300 {
		s = s[:300]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
