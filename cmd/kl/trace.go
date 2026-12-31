package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kl/internal/trace"
	"kl/internal/validate"
)

func runTrace(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "make" && args[0] != "check") {
		fmt.Fprintln(stderr, "kl trace: make 또는 check만 지원합니다")
		return exitUsage
	}
	flags := flag.NewFlagSet("kl trace "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	config := flags.String("config", "", "kl.yaml 경로 (필수)")
	docsDir := flags.String("docs", "", "읽기 JSON 폴더 (필수)")
	itemsDir := flags.String("items", "", "항목 폴더 (기본값은 설정의 output)")
	work := flags.String("work", "trace-out", "결과 폴더")
	decisionFile := flags.String("decisions", "", "사람 확인 목록 (기본값은 설정 옆 trace-decisions.yaml)")
	pos, err := parseArgs(flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil || len(pos) > 0 || *config == "" || *docsDir == "" {
		flags.Usage()
		return exitUsage
	}
	fail := func(code int, msg string) int { fmt.Fprintln(stderr, "kl trace: "+msg); return code }
	cfg, issues := validate.LoadConfig(*config)
	if len(issues) > 0 {
		if issues[0].Code == "config.read_error" {
			return fail(exitUnavailable, "설정 파일 읽기 실패")
		}
		return fail(exitUsage, fmt.Sprintf("설정 오류 (%d행 %s)", issues[0].Line, issues[0].Code))
	}
	resolve := func(p string) string {
		p = filepath.FromSlash(strings.ReplaceAll(p, `\`, "/"))
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(cfg.BaseDir, p)
	}
	output := resolve(cfg.Output)
	if *itemsDir == "" {
		*itemsDir = output
	}
	explicit := *decisionFile != ""
	if !explicit {
		*decisionFile = resolve("trace-decisions.yaml")
	}
	var decisions []trace.Decision
	data, err := os.ReadFile(*decisionFile)
	if err == nil {
		decisions, err = trace.ParseDecisions(data)
		if err != nil {
			return fail(exitUsage, "trace-decisions.yaml 형식 오류")
		}
	} else if explicit || !os.IsNotExist(err) {
		if os.IsNotExist(err) {
			return fail(exitUsage, "지정한 확인 목록이 없음")
		}
		return fail(exitUnavailable, "확인 목록 읽기 실패")
	}

	g := outputGuard{dirs: []string{output, *itemsDir, *docsDir}, files: []string{*config, *decisionFile}}
	for _, s := range cfg.Sources {
		g.dirs = append(g.dirs, resolve(s.Path))
	}
	if !traceWorkSafe(g, *work) {
		return fail(exitUsage, "작업 폴더가 보호 경로와 겹치거나 링크를 포함함")
	}

	items, issues := validate.LoadItemsDir(*itemsDir, cfg)
	docs, problems := validate.LoadDocumentsDir(*docsDir)
	issues = append(issues, problems...)
	for _, v := range issues {
		switch v.Code {
		case "source.dir_error", "source.not_dir", "source.read_error", "item.dir_error", "item.not_dir", "item.read_error":
			return fail(exitUnavailable, "입력 폴더 또는 파일 읽기 실패")
		}
	}
	// Reproduce the previous publication before applying new decisions.
	// Never import candidates from disk. Only the decision file can approve them.
	var invalid []string
	if args[0] == "check" {
		invalid, err = checkTraceFiles(*work, func(old []trace.Decision) (map[string][]byte, error) {
			prior, err := trace.Evaluate(cfg, items, docs, issues, old)
			if err != nil {
				return nil, err
			}
			return prior.Files()
		})
		if err != nil {
			return fail(exitUnavailable, "기존 결과 읽기 실패")
		}
		for _, name := range invalid {
			fmt.Fprintln(stderr, "kl trace:", name, "기존 결과가 없거나 규칙과 다름. trace make로 다시 생성하세요")
			issues = append(issues, validate.Issue{File: name, Code: "trace.stale_or_invalid"})
		}
	}
	r, err := trace.Evaluate(cfg, items, docs, issues, decisions)
	if err != nil {
		return fail(exitUnavailable, "규칙 평가 실패")
	}
	files, err := r.Files()
	if err != nil {
		return fail(exitUnavailable, "결과 변환 실패")
	}
	if err := os.MkdirAll(filepath.Join(*work, "candidates"), 0700); err != nil {
		return fail(exitUnavailable, "작업 폴더 생성 실패")
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if len(invalid) > 0 && strings.HasPrefix(name, "candidates/") {
			continue
		}
		if err := writeFile(filepath.Join(*work, name), files[name]); err != nil {
			return fail(exitUnavailable, "결과 저장 실패")
		}
	}
	fmt.Fprintf(stdout, "언급 %d건, 연결 %d건, 불일치 %d건, 예외로 확인됨 %d건, 경고 %d건, 미결정 %d건, 제외 %d건, accepted %d건, rejected %d건, recheck %d건\n", len(r.Mentions), len(r.Links), len(r.Mismatches), len(r.Waived), len(r.Warnings), len(r.Questions), len(r.Skipped), len(r.Accepted), len(r.Rejected), len(r.Recheck))
	if r.Findings() {
		return exitFindings
	}
	return exitOK
}

func checkTraceFiles(work string, regenerate func([]trace.Decision) (map[string][]byte, error)) ([]string, error) {
	var previous struct{ Accepted, Rejected, Recheck []trace.Decision }
	data, err := os.ReadFile(filepath.Join(work, "report.json"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil && json.Unmarshal(data, &previous) != nil {
		return []string{"report.json"}, nil
	}
	expected, err := regenerate(slices.Concat(previous.Accepted, previous.Rejected, previous.Recheck))
	if err != nil {
		return []string{"report.json"}, nil
	}
	var invalid []string
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		if !strings.HasPrefix(name, "candidates/") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if !bytes.Equal(data, expected[name]) {
			invalid = append(invalid, name)
		}
	}
	return invalid, nil
}

func traceWorkSafe(g outputGuard, work string) bool {
	for _, name := range []string{".", "candidates", "candidates/links.yaml", "candidates/mismatches.yaml", "candidates/groups.yaml", "candidates/mentions.yaml", "candidates/waived.yaml", "report.json", "report.md"} {
		target := filepath.Join(work, name)
		if g.check(target) != nil {
			return false
		}
		if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		// Also protect paths that do not exist yet.
		for _, dir := range g.dirs {
			rel, err := filepath.Rel(canonical(dir), canonical(target))
			if err == nil && filepath.IsLocal(rel) {
				return false
			}
		}
	}
	return true
}
