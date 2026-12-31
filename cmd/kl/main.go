// Command kl은 로컬 원본을 읽어 누락 보고서를 만들고(read), 설정·항목·원문 인용을
// 검사한다(validate). 형식 해석과 검사는 internal 패키지가 하고 여기서는 조립만 한다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// version은 빌드할 때 -ldflags "-X main.version=..."로 바꿀 수 있다.
var version = "0.1.0"

// 종료 코드(plan/design/0.md 1절).
const (
	exitOK          = 0 // 모두 정상
	exitFindings    = 1 // 끝까지 실행했으나 누락·실패·위반 있음
	exitUsage       = 2 // 인자·설정 오류
	exitUnavailable = 3 // 실행 불가
)

const usage = `사용법:
  kl version
  kl read [--out <출력폴더>] [--config <kl.yaml>] [<폴더>]
  kl task make --config <kl.yaml> --docs <읽기JSON폴더> [--work task-out]
  kl task run --config <kl.yaml> --docs <읽기JSON폴더> [--work task-out] [--limit N] [--confirm-orders]
  kl task check --config <kl.yaml> --docs <읽기JSON폴더> [--work task-out]
  kl trace make --config <kl.yaml> --docs <읽기JSON폴더> [--items <항목폴더>] [--decisions <trace-decisions.yaml>] [--work trace-out]
  kl trace check --config <kl.yaml> --docs <읽기JSON폴더> [--items <항목폴더>] [--decisions <trace-decisions.yaml>] [--work trace-out]
  kl summary --task <작업폴더> [--read <읽기출력폴더>] [--out <파일>]
  kl validate --config <kl.yaml> [--items <항목폴더>] [--docs <읽기JSON폴더>]
`

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "version":
		if len(args) != 1 {
			fmt.Fprint(stderr, usage)
			return exitUsage
		}
		fmt.Fprintf(stdout, "kl %s\n", version)
		return exitOK
	case "read":
		return runRead(ctx, args[1:], stdout, stderr)
	case workerCommand:
		return runWorker(ctx, args[1:], stdout, stderr)
	case "task":
		return runTask(ctx, args[1:], stdout, stderr)
	case "trace":
		return runTrace(args[1:], stdout, stderr)
	case "summary":
		return runSummary(args[1:], stdout, stderr)
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintf(stderr, "kl: 알 수 없는 명령 %q\n%s", args[0], usage)
	return exitUsage
}

// parseArgs는 플래그가 위치 인자 앞뒤 어디에 있어도 읽고 위치 인자를 돌려준다.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	// 빈 값은 생략과 구별되지 않으므로 오류로 막는다.
	var empty error
	fs.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" {
			empty = errors.New("--" + f.Name + " 값이 비어 있음")
		}
	})
	return positional, empty
}
