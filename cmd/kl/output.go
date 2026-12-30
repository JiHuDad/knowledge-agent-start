package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"kl/internal/isolation"
	"kl/internal/model"
	"kl/internal/source"
)

type report = model.Report

func newReport(configSHA256 string) report {
	return report{ToolVersion: version, ConfigSHA256: configSHA256,
		Documents: []model.Document{}, SourceErrors: []model.Gap{}}
}

func docPath(out string, ref model.SourceRef) string {
	return filepath.Join(out, "read", ref.Source, filepath.FromSlash(ref.Path)+".json")
}

// outputGuard는 원본 폴더 안이나 원본 파일 위에 쓰지 못하게 한다.
type outputGuard struct{ dirs, files []string }

func newOutputGuard(out string, plan readPlan) outputGuard {
	var g outputGuard
	for _, s := range plan.specs {
		if info, err := os.Stat(s.path); err == nil && info.IsDir() {
			g.dirs = append(g.dirs, s.path)
		} else {
			g.files = append(g.files, s.path)
		}
	}
	if plan.configPath != "" {
		g.files = append(g.files, plan.configPath)
	}
	return g
}

// canonical은 존재하는 가장 긴 앞부분의 링크를 푼 절대 경로다.
func canonical(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	rest := ""
	for cur := abs; ; cur = filepath.Dir(cur) {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		if cur == filepath.Dir(cur) {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

func (g outputGuard) check(target string) error {
	abs := canonical(target)
	targetInfo, targetErr := os.Stat(abs)
	for _, f := range g.files {
		if info, err := os.Stat(f); err == nil && targetErr == nil && os.SameFile(info, targetInfo) {
			return fmt.Errorf("출력이 원본·설정 파일과 겹침: %s", target)
		}
	}
	for _, d := range g.dirs {
		inside := false
		if info, err := os.Stat(d); err == nil {
			// 같은 파일인지 조상을 따라 확인하면 대소문자·정규화 차이도 잡힌다.
			for cur := abs; ; cur = filepath.Dir(cur) {
				if c, err := os.Stat(cur); err == nil && os.SameFile(c, info) {
					inside = true
					break
				}
				if cur == filepath.Dir(cur) {
					break
				}
			}
		}
		if !inside && (runtime.GOOS == "darwin" || runtime.GOOS == "windows") {
			rel, err := filepath.Rel(strings.ToLower(canonical(d)), strings.ToLower(abs))
			inside = err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		}
		if inside {
			return fmt.Errorf("출력이 원본 폴더 안임: %s (원본 %s)", target, d)
		}
	}
	return nil
}

// removePrevious는 직전 report.json에 적힌 읽기 JSON만 지운다. 남겨 두면 사라진
// 원본의 옛 결과가 validate --docs에서 근거로 통과한다.
func removePrevious(out string, g outputGuard) error {
	data, err := os.ReadFile(filepath.Join(out, "report.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var prev report
	if err := json.Unmarshal(data, &prev); err != nil || prev.ToolVersion == "" {
		return fmt.Errorf("%s가 kl 보고서가 아님. 다른 --out을 지정해야 함", filepath.Join(out, "report.json"))
	}
	for _, d := range prev.Documents {
		name := d.Ref.Source
		if _, err := source.ValidateRelPath(name); err != nil || strings.Contains(name, "/") {
			continue
		}
		if _, err := source.ValidateRelPath(d.Ref.Path); err != nil {
			continue
		}
		target := docPath(out, d.Ref)
		if err := g.check(target); err != nil {
			return err
		}
		if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
			if err := os.Remove(target); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeFile은 임시 파일을 거쳐 바꿔치기한다. name이 링크여도 대상은 건드리지 않는다.
func writeFile(name string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(name), ".kl-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	_, werr := f.Write(data)
	if err = errors.Join(werr, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

// cell은 Markdown 표 칸에 넣을 글자를 한 줄로 만든다.
func cell(s string) string {
	return strings.NewReplacer("|", "\\|", "\r", " ", "\n", " ", "<", "&lt;").Replace(s)
}

// gapsMarkdown은 report.json에 담기는 값만으로 만든다. 누락 목록의 한 행은
// documents[].gaps의 한 항목이다.
func gapsMarkdown(r report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 누락 보고서\n\nkl %s · 문서 %d개 · 원본 오류 %d건\n\n", r.ToolVersion, len(r.Documents), len(r.SourceErrors))
	fmt.Fprintf(&b, "%s\n\n", isolation.Notice())
	b.WriteString("## 문서\n\n| source | path | status | 누락 수 |\n|---|---|---|---|\n")
	total := 0
	for _, d := range r.Documents {
		total += len(d.Gaps)
		fmt.Fprintf(&b, "| %s | %s | %s | %d |\n", cell(d.Ref.Source), cell(d.Ref.Path), cell(d.Status), len(d.Gaps))
	}
	b.WriteString("\n## 누락 목록\n\n")
	if total == 0 {
		b.WriteString("없음\n")
	} else {
		b.WriteString("| source | path | loc | reason | detail |\n|---|---|---|---|---|\n")
		for _, d := range r.Documents {
			for _, g := range d.Gaps {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
					cell(d.Ref.Source), cell(d.Ref.Path), cell(g.Loc), cell(g.Reason), cell(g.Detail))
			}
		}
	}
	b.WriteString("\n## 원본 오류 (SourceErrors)\n\n")
	if len(r.SourceErrors) == 0 {
		b.WriteString("없음\n")
	} else {
		b.WriteString("| source | reason | detail |\n|---|---|---|\n")
		for _, g := range r.SourceErrors {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(g.Loc), cell(g.Reason), cell(g.Detail))
		}
	}
	return b.String()
}

func writeReport(out string, r report) error {
	var data strings.Builder
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return err
	}
	// gaps.md는 report.json으로 쓰는 바이트를 다시 읽어 만든다.
	var saved report
	if err := json.Unmarshal([]byte(data.String()), &saved); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(out, "gaps.md"), []byte(gapsMarkdown(saved))); err != nil {
		return err
	}
	return writeFile(filepath.Join(out, "report.json"), []byte(data.String()))
}
