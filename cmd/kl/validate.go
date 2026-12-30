package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"kl/internal/validate"
)

// runValidate는 internal/validate를 부른다. --items를 생략하면 설정의 output 폴더를 본다.
func runValidate(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("kl validate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	config := flags.String("config", "", "kl.yaml 경로 (필수)")
	items := flags.String("items", "", "항목 폴더 (생략하면 설정의 output)")
	docs := flags.String("docs", "", "읽기 JSON 폴더")
	positional, err := parseArgs(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "kl validate: "+format+"\n", a...)
		return exitUsage
	}
	switch {
	case err != nil:
		return fail("%v", err)
	case len(positional) > 0:
		return fail("알 수 없는 인자: %v", positional)
	case *config == "":
		return fail("--config가 필요함")
	}
	if info, err := os.Stat(*config); err != nil {
		return fail("%v", err)
	} else if info.IsDir() {
		return fail("--config가 폴더임: %s", *config)
	}
	for _, dir := range []string{*items, *docs} {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err != nil {
			return fail("%v", err)
		} else if !info.IsDir() {
			return fail("폴더가 아님: %s", dir)
		}
	}

	itemsDir := *items
	if itemsDir == "" {
		// 설정 위반은 아래 Run이 보고하므로 여기서는 output 값만 쓴다.
		if cfg, _ := validate.LoadConfig(*config); cfg != nil && cfg.Output != "" {
			dir := filepath.FromSlash(cfg.Output)
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(filepath.Dir(*config), dir)
			}
			_, err := os.Stat(dir)
			switch {
			case err == nil:
				itemsDir = dir
			case !errors.Is(err, fs.ErrNotExist):
				return fail("%v", err)
			case *docs != "":
				return fail("대조할 항목 폴더가 없음: %s", dir)
			}
		}
	}

	res := validate.Run(validate.Options{ConfigPath: *config, ItemsDir: itemsDir, DocsDir: *docs})
	for _, issue := range res.Issues {
		fmt.Fprintln(stdout, issue.String())
	}
	if itemsDir == "" {
		fmt.Fprintln(stdout, "항목 폴더가 없어 설정만 검사함")
	}
	fmt.Fprintf(stdout, "위반 %d건\n", len(res.Issues))
	if !res.OK() {
		return exitFindings
	}
	return exitOK
}
