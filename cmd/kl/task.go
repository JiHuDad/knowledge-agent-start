package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"kl/internal/isolation"
	"kl/internal/mask"
	"kl/internal/task"
	"kl/internal/validate"
)

type commandRunner struct {
	cfg *validate.Config
}

// Match literals together with the other rules so overlapping matches are
// redacted in full. Only use the environment actually sent to this process.
func cliRedactor(patterns, env []string) func(string) string {
	patterns = slices.Clone(patterns)
	// Keep ^ and $ matching individual lines in the combined diagnostic.
	for i := range patterns {
		patterns[i] = "(?m)" + patterns[i]
	}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "HOME", "PATH", "USERPROFILE", "TMPDIR", "TEMP", "TMP", "SYSTEMROOT":
			continue
		}
		if len(value) >= 4 || mask.SecretLabel(name) {
			// Each line may be trimmed or reported without the rest of the value.
			for _, line := range strings.FieldsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' }) {
				if line = strings.TrimSpace(line); line != "" {
					patterns = append(patterns, regexp.QuoteMeta(line))
				}
			}
		}
	}
	m, err := mask.New(patterns)
	if err != nil {
		return func(string) string { return "[가림:mask 오류]" }
	}
	return func(s string) string {
		text, _ := m.Text(s)
		return text
	}
}

func (r commandRunner) Run(ctx context.Context, order []byte) ([]byte, error) {
	t := r.cfg.Task
	dir, err := os.MkdirTemp("", "kl-task-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := t.Command[0]
	if strings.ContainsAny(path, `/\`) && !filepath.IsAbs(path) {
		path, err = filepath.Abs(filepath.Join(r.cfg.BaseDir, filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))))
		if err != nil {
			return nil, err
		}
	}
	var env []string
	for _, name := range t.Env {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	seconds, kb := t.Seconds, t.OutputKB
	if seconds == 0 {
		seconds = 600
	}
	if kb == 0 {
		kb = 1024
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	data, err := isolation.RunWithRedaction(ctx, isolation.Spec{
		Path: path, Args: t.Command[1:], Dir: dir, Env: env, Stdin: bytes.NewReader(order), MaxOutput: int64(kb) * 1024,
	}, cliRedactor(t.Mask, env))
	var failure *isolation.Failure
	if errors.As(err, &failure) {
		return nil, fmt.Errorf("CLI %s", failure)
	}
	return data, err
}

func runTask(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "make" && args[0] != "run" && args[0] != "check") {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	action := args[0]
	flags := flag.NewFlagSet("kl task "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	config := flags.String("config", "", "kl.yaml 경로 (필수)")
	dir := flags.String("docs", "", "읽기 JSON 폴더 (필수)")
	work := flags.String("work", "task-out", "작업 폴더")
	var limit int
	var confirm bool
	if action == "run" {
		flags.IntVar(&limit, "limit", 0, "이번에 처리할 작업 수 (0은 전체)")
		flags.BoolVar(&confirm, "confirm-orders", false, "kl task make로 만든 외부 전송 지시서를 확인함 (task.allow_external: true 필요)")
	}
	positional, err := parseArgs(flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil || len(positional) > 0 || *config == "" || *dir == "" || limit < 0 {
		if err != nil {
			fmt.Fprintln(stderr, err)
		}
		flags.Usage()
		return exitUsage
	}
	cfg, issues := validate.LoadConfig(*config)
	if len(issues) > 0 {
		for _, v := range issues {
			fmt.Fprintln(stderr, v.String())
		}
		return exitUsage
	}
	var runner task.Runner
	if action == "run" {
		if err := task.CheckRunPermission(cfg.Task); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
		if len(cfg.Task.Command) == 0 || int64(cfg.Task.Seconds) > math.MaxInt64/int64(time.Second) || int64(cfg.Task.OutputKB) > math.MaxInt64/1024 {
			fmt.Fprintln(stderr, "kl task: task.command, seconds, output_kb 설정을 확인하세요")
			return exitUsage
		}
		runner = commandRunner{cfg}
	}
	info, err := os.Stat(*dir)
	if err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "kl task: 읽기 JSON 폴더를 확인하세요 %s\n", *dir)
		return exitUsage
	}
	docs, problems := validate.LoadDocumentsDir(*dir)
	for _, v := range problems {
		fmt.Fprintln(stderr, v.String())
	}
	if len(docs) == 0 {
		fmt.Fprintln(stderr, "kl task: 처리할 읽기 JSON이 없습니다")
		return exitFindings
	}
	var s task.Summary
	if action == "make" {
		s, err = task.Make(cfg, docs, *work)
	} else {
		ctx, stop := signal.NotifyContext(ctx, terminationSignals...)
		defer stop()
		var stats task.ReadStats
		if filepath.Base(filepath.Clean(*dir)) == "read" {
			stats, err = readStats(filepath.Dir(filepath.Clean(*dir)))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(stderr, "kl task 읽기 보고서를 확인하세요")
				return exitUsage
			}
		}
		s, err = task.RunWithRead(ctx, cfg, docs, *work, runner, limit, confirm, stats)
	}
	if err != nil {
		fmt.Fprintf(stderr, "kl task %s: %v\n", action, err)
		if errors.Is(err, task.ErrConfig) {
			return exitUsage
		}
		return exitUnavailable
	}
	fmt.Fprintf(stdout, "작업 %d건, 건너뜀 %d건 · %s\n", len(s.Orders), len(s.Skipped), filepath.Join(*work, "report.md"))
	if len(problems) > 0 || s.Findings(action == "check") {
		return exitFindings
	}
	return exitOK
}
