package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"kl/internal/model"
	"kl/internal/task"
)

func readStats(dir string) (task.ReadStats, error) {
	data, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil {
		return task.ReadStats{}, err
	}
	var r model.Report
	if err := json.Unmarshal(data, &r); err != nil || r.Documents == nil {
		return task.ReadStats{}, errors.New("잘못된 읽기 보고서")
	}
	return task.CountRead(r), nil
}

// Without a configuration file we cannot enumerate original source paths.
// Replace only an empty output or another summary written by this command.
func summaryOutput(path string) bool {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false
	}
	if info.Size() == 0 {
		return true
	}
	prior, err := os.ReadFile(path)
	var s task.Statistics
	if err != nil || json.Unmarshal(prior, &s) != nil {
		return false
	}
	canonical, err := json.MarshalIndent(s, "", "  ")
	return err == nil && bytes.Equal(bytes.TrimSpace(prior), canonical)
}

func runSummary(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kl summary", flag.ContinueOnError)
	fs.SetOutput(stderr)
	work := fs.String("task", "", "작업 폴더 (필수)")
	read := fs.String("read", "", "읽기 출력 폴더")
	out := fs.String("out", "", "요약 JSON 파일 (기본 stdout)")
	positional, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil || len(positional) != 0 || *work == "" {
		fs.Usage()
		return exitUsage
	}
	data, err := os.ReadFile(filepath.Join(*work, "report.json"))
	var s task.Summary
	if err != nil || json.Unmarshal(data, &s) != nil || s.States == nil {
		fmt.Fprintln(stderr, "kl summary 작업 보고서를 읽을 수 없습니다")
		return exitUsage
	}
	if *read != "" {
		s.Read, err = readStats(*read)
		if err != nil {
			fmt.Fprintln(stderr, "kl summary 읽기 보고서를 읽을 수 없습니다")
			return exitUsage
		}
	}
	raw, err := json.MarshalIndent(s.Statistics(), "", "  ")
	if err == nil {
		if *out == "" {
			_, err = stdout.Write(append(raw, '\n'))
		} else {
			// A summary must not replace orders, answers or task metadata.
			protected := outputGuard{files: []string{filepath.Join(*work, "report.json")}}
			if filepath.Dir(canonical(*out)) != canonical(*work) || filepath.Base(*out) == "report.md" {
				protected.dirs = append(protected.dirs, *work)
			}
			if *read != "" {
				protected.files = append(protected.files, filepath.Join(*read, "report.json"))
				protected.dirs = append(protected.dirs, filepath.Join(*read, "read"))
			}
			if protected.check(*out) != nil || !summaryOutput(*out) {
				fmt.Fprintln(stderr, "kl summary 기존 자료를 덮어쓸 수 없습니다")
				return exitUsage
			}
			err = writeFile(*out, raw)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "kl summary 저장 실패")
		return exitUnavailable
	}
	return exitOK
}
