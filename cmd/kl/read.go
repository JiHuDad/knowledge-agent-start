package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"kl/internal/ingest"
	"kl/internal/ingest/code"
	"kl/internal/isolation"
	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/source"
	"kl/internal/validate"
)

const (
	defaultOut     = "read-out"
	defaultFileMB  = 30
	defaultSeconds = 60
	defaultMemory  = 512
)

// workerArgv는 작업자 실행 인자다. 시험에서 실패를 주입할 때만 바꾼다.
var workerArgv = func(_ model.SourceRef, local, request string) []string {
	return []string{workerCommand, local, request}
}

// sourceSpec은 읽을 원본 하나다. path는 kl.yaml 위치 기준을 이미 적용한 경로다.
type sourceSpec struct {
	name, kind, path, format string
	ignoreMacros             []string
}

type readPlan struct {
	specs        []sourceSpec
	limits       validate.LimitsConfig
	configPath   string
	configSHA256 string
}

// fileBytes는 원본 파일 1개의 크기 상한이다.
func (p readPlan) fileBytes() int64 {
	if p.limits.FileMB > 0 {
		return int64(p.limits.FileMB) << 20
	}
	return defaultFileMB << 20
}

func (p readPlan) timeout() time.Duration {
	if p.limits.Seconds > 0 {
		return time.Duration(p.limits.Seconds) * time.Second
	}
	return defaultSeconds * time.Second
}

func (p readPlan) memoryMB() int {
	if p.limits.MemoryMB > 0 {
		return p.limits.MemoryMB
	}
	return defaultMemory
}

// outputBytes는 작업자 stdout의 상한이다. 부모가 담는 양이라 메모리 상한의 절반으로 둔다.
func (p readPlan) outputBytes() int64 { return int64(p.memoryMB()) << 19 }

// listed는 원본 하나의 목록 조회 결과다.
type listed struct {
	spec sourceSpec
	src  source.Source
	refs []model.SourceRef
}

func runRead(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	started := time.Now()
	fs := flag.NewFlagSet("kl read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", defaultOut, "출력 폴더")
	config := fs.String("config", "", "kl.yaml 경로")
	positional, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "kl read: "+format+"\n", a...)
		return code
	}
	if err != nil {
		return fail(exitUsage, "%v", err)
	}

	var plan readPlan
	switch {
	case *config != "" && len(positional) == 0:
		plan, err = planFromConfig(*config)
	case *config == "" && len(positional) == 1:
		plan, err = planFromFolder(positional[0])
	default:
		err = errors.New("<폴더> 하나와 --config 중 정확히 하나를 지정해야 함")
	}
	if err != nil {
		return fail(exitUsage, "%v", err)
	}

	// 작업자는 별도 프로세스 그룹이라 터미널 신호를 받지 않는다. 여기서 받아 함께 끝낸다.
	ctx, stop := signal.NotifyContext(ctx, terminationSignals...)
	defer stop()

	// 원본을 읽거나 쓰기 전에 출력 위치부터 확인한다.
	guard := newOutputGuard(*out, plan)
	targets := []string{*out, filepath.Join(*out, "read")}
	for _, s := range plan.specs {
		targets = append(targets, filepath.Join(*out, "read", s.name))
	}
	for _, t := range targets {
		if err := guard.check(t); err != nil {
			return fail(exitUsage, "%v", err)
		}
	}
	for _, name := range []string{"report.json", "gaps.md"} {
		if err := guard.check(filepath.Join(*out, name)); err != nil {
			return fail(exitUsage, "%v", err)
		}
	}

	report := newReport(plan.configSHA256)
	var lists []listed
	for _, spec := range plan.specs {
		l, gaps, err := listSource(ctx, spec)
		for _, g := range gaps {
			report.SourceErrors = append(report.SourceErrors,
				model.Gap{Loc: spec.name, Reason: g.Reason, Detail: g.Detail})
		}
		if err != nil {
			// <폴더> 모드에서 폴더 자체를 열 수 없으면 인자 오류다.
			if plan.configPath == "" && errors.Is(err, source.ErrInvalidConfig) {
				return fail(exitUsage, "%v", err)
			}
			report.SourceErrors = append(report.SourceErrors,
				model.Gap{Loc: spec.name, Reason: listReason(err), Detail: err.Error()})
			continue
		}
		lists = append(lists, l)
	}
	// 원본 안의 하위 경로가 출력 폴더의 링크를 타고 원본으로 들어갈 수 있어 모두 다시 확인한다.
	for _, l := range lists {
		for _, ref := range l.refs {
			if err := guard.check(docPath(*out, reportRef(ref))); err != nil {
				return fail(exitUsage, "%v", err)
			}
		}
	}

	if err := os.MkdirAll(filepath.Join(*out, "read"), 0o755); err != nil {
		return fail(exitUnavailable, "출력 폴더를 만들 수 없음: %v", err)
	}
	if err := removePrevious(*out, guard); err != nil {
		return fail(exitUnavailable, "이전 읽기 결과를 지울 수 없음: %v", err)
	}
	work, err := os.MkdirTemp("", "kl-read-*")
	if err != nil {
		return fail(exitUnavailable, "임시 폴더를 만들 수 없음: %v", err)
	}
	defer os.RemoveAll(work)

	exe, err := os.Executable()
	if err != nil {
		return fail(exitUnavailable, "작업자로 쓸 실행 파일을 찾을 수 없음: %v", err)
	}

	written := map[string]string{} // 대소문자·정규화를 무시한 출력 경로 -> 원본
	for _, l := range lists {
		// 본문을 먼저 읽어야 어떤 첨부가 참조되는지 안다. 부모는 XHTML을 직접 해석하지 않는다.
		pages := map[string]model.Document{}
		referenced := map[string]bool{}
		for _, ref := range l.refs {
			if extension(ref.Path) != ".xhtml" {
				continue
			}
			doc := readOne(ctx, plan, l, ref, work, exe)
			pages[ref.Path] = doc
			for _, name := range referencedAttachments(doc) {
				referenced[attachmentKey(ref.Path, name)] = true
			}
		}
		for _, ref := range documentRefs(l.refs, referenced) {
			doc, done := pages[ref.Path]
			if !done {
				doc = readOne(ctx, plan, l, ref, work, exe)
			}
			if ctx.Err() != nil {
				return fail(exitUnavailable, "중단됨: %v", ctx.Err())
			}
			public := reportRef(doc.Ref)
			target := docPath(*out, public)
			key := strings.ToLower(norm.NFC.String(target))
			if other, dup := written[key]; dup {
				// 덮어쓰면 앞 문서가 말없이 사라진다. 뒤 문서를 실패로 남기고 저장하지 않는다.
				doc = problem(doc.Ref, "failed", "unsupported", "출력 파일 이름이 겹침: "+other)
			} else if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fail(exitUnavailable, "%v", err)
			} else if err := ingest.Save(target, doc); err != nil {
				return fail(exitUnavailable, "%s 저장 실패: %v", target, err)
			} else {
				written[key] = public.Path
			}
			// Preserve the original reference only in the local read JSON.
			if public != doc.Ref {
				safe := model.Document{Ref: public, Status: doc.Status}
				if safe.Status == "ok" {
					safe.Status = "partial"
				}
				safe.Gaps = []model.Gap{{Loc: "filename", Reason: "secret_omitted"}}
				for _, g := range doc.Gaps {
					safe.Gaps = append(safe.Gaps, model.Gap{Loc: "document", Reason: g.Reason})
				}
				doc = safe
			}
			report.Documents = append(report.Documents, doc)
		}
	}
	if ctx.Err() != nil {
		return fail(exitUnavailable, "중단됨: %v", ctx.Err())
	}

	report.DurationMS = time.Since(started).Milliseconds()
	if err := writeReport(*out, report); err != nil {
		return fail(exitUnavailable, "보고서 저장 실패: %v", err)
	}
	ok := 0
	for _, d := range report.Documents {
		if d.Status == "ok" {
			ok++
			continue
		}
		fmt.Fprintf(stdout, "%s: %s:%s (누락 %d건)\n", d.Status, d.Ref.Source, d.Ref.Path, len(d.Gaps))
	}
	for _, g := range report.SourceErrors {
		fmt.Fprintf(stdout, "source_error: %s: [%s] %s\n", g.Loc, g.Reason, g.Detail)
	}
	fmt.Fprintf(stdout, "문서 %d개(ok %d), 원본 오류 %d건. 보고서: %s\n",
		len(report.Documents), ok, len(report.SourceErrors), filepath.Join(*out, "report.json"))
	if ok != len(report.Documents) || len(report.SourceErrors) > 0 {
		return exitFindings
	}
	return exitOK
}

func planFromFolder(dir string) (readPlan, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return readPlan{}, err
	}
	if !info.IsDir() {
		return readPlan{}, fmt.Errorf("폴더가 아님: %s", dir)
	}
	return readPlan{specs: []sourceSpec{{name: "docs", kind: "folder", path: dir}}}, nil
}

func planFromConfig(file string) (readPlan, error) {
	cfg, issues := validate.LoadConfig(file)
	if len(issues) > 0 || cfg == nil {
		lines := []string{"설정 오류"}
		for _, i := range issues {
			lines = append(lines, i.String())
		}
		return readPlan{}, errors.New(strings.Join(lines, "\n"))
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return readPlan{}, err
	}
	sum := sha256.Sum256(data)
	plan := readPlan{limits: cfg.Limits, configPath: file, configSHA256: hex.EncodeToString(sum[:])}
	for _, s := range cfg.Sources {
		// name은 출력 폴더 이름이 된다.
		if s.Name == "." || s.Name == ".." || strings.ContainsAny(s.Name, "/\\\x00") {
			return readPlan{}, fmt.Errorf("%s:%d: source name %q는 폴더 이름으로 쓸 수 없음", file, s.Line, s.Name)
		}
		switch s.Type {
		case "folder", "git", "csv":
		default:
			return readPlan{}, fmt.Errorf("%s:%d: 지원하지 않는 source type %q (folder, git, csv)", file, s.Line, s.Type)
		}
		if !s.SupportedReadFormat() {
			return readPlan{}, fmt.Errorf("%s:%d: 알 수 없는 source format %q", file, s.Line, s.Format)
		}
		p := filepath.FromSlash(s.Path)
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(file), p)
		}
		info, err := os.Stat(p)
		if err != nil {
			return readPlan{}, fmt.Errorf("%s:%d: source %q: %w", file, s.Line, s.Name, err)
		}
		if s.Type != "csv" && !info.IsDir() {
			return readPlan{}, fmt.Errorf("%s:%d: source %q는 폴더여야 함: %s", file, s.Line, s.Name, p)
		}
		plan.specs = append(plan.specs, sourceSpec{name: s.Name, kind: s.Type, path: p, format: s.Format,
			ignoreMacros: s.IgnoreMacros})
	}
	return plan, nil
}

// listSource는 원본 목록을 낸다. 어댑터의 크기 상한은 파일 하나가 목록 전체를
// 실패시키므로 끄고, 상한은 문서를 읽을 때 문서별로 적용한다.
func listSource(ctx context.Context, spec sourceSpec) (listed, []model.Gap, error) {
	l := listed{spec: spec}
	var gaps []model.Gap
	var err error
	switch spec.kind {
	case "git":
		var g *source.GitSource
		if g, err = source.NewGit(spec.name, spec.path, "", source.WithGitMaxBytes(0)); err == nil {
			l.src = g
			l.refs, gaps, err = g.ListWithGaps(ctx)
		}
	case "csv":
		var c *source.CSVSource
		if c, err = source.NewCSV(spec.name, spec.path, source.WithCSVMaxBytes(0)); err == nil {
			l.src = c
			l.refs, err = c.List(ctx)
		}
	default:
		var f *source.FolderSource
		if f, err = source.NewFolder(spec.name, spec.path, source.WithFolderMaxBytes(0)); err == nil {
			l.src = f
			l.refs, err = f.List(ctx)
		}
	}
	return l, gaps, err
}

func listReason(err error) string {
	switch {
	case errors.Is(err, source.ErrLimitExceeded):
		return "limit"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "unsupported"
}

// Use the same opaque path for publication and stale result cleanup.
func reportRef(ref model.SourceRef) model.SourceRef {
	if mask.SecretLabel(path.Base(strings.ReplaceAll(ref.Path, `\`, "/"))) {
		ext := extension(ref.Path)
		switch ext {
		case ".xhtml", ".docx", ".pptx", ".xlsx", ".md", ".csv":
		default:
			if !code.Supports(ref.Path) {
				ext = ""
			}
		}
		ref = model.SourceRef{Source: ref.Source, Path: fmt.Sprintf("omitted-%x%s", sha256.Sum256([]byte(ref.Path)), ext)}
	}
	return ref
}

func extension(p string) string { return strings.ToLower(path.Ext(p)) }

// documentRefs는 문서로 셀 원본만 남긴다. 빠지는 것은 Confluence 본문의 짝
// meta.json과, 본문이 참조하는 첨부 그림(본문 결과에 image 누락으로 이미 남는다)뿐이다.
// 그 밖의 첨부는 지원 형식이면 읽고, 아니면 unsupported 문서로 보고한다.
func documentRefs(refs []model.SourceRef, referenced map[string]bool) []model.SourceRef {
	stems := map[string]bool{}
	for _, r := range refs {
		if extension(r.Path) == ".xhtml" {
			stems[r.Path[:len(r.Path)-len(".xhtml")]] = true
		}
	}
	var docs []model.SourceRef
	for _, r := range refs {
		stem, isMeta := strings.CutSuffix(r.Path, ".meta.json")
		if isMeta && stems[stem] {
			continue
		}
		switch extension(r.Path) {
		case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".svg", ".webp", ".tif", ".tiff":
			if referenced[norm.NFC.String(r.Path)] {
				continue
			}
		}
		docs = append(docs, r)
	}
	return docs
}

// attachmentKey는 본문 page의 첨부 name이 원본 목록에서 갖는 경로다.
func attachmentKey(page, name string) string {
	return norm.NFC.String(page[:len(page)-len(".xhtml")] + ".attachments/" + name)
}

// referencedAttachments는 본문 결과의 원본 속성값에서 이 페이지의 첨부 이름을 낸다.
// 대상 페이지를 따로 지정한 첨부는 다른 페이지의 것이라 뺀다.
func referencedAttachments(doc model.Document) []string {
	foreign := map[string]bool{}
	for _, v := range doc.SourceValues {
		element, _, _ := strings.Cut(v.Source, "/@")
		parent, child := path.Split(element)
		for _, target := range []string{"ri:page[", "ri:blog-post[", "ri:content-entity["} {
			if strings.HasPrefix(child, target) {
				foreign[strings.TrimSuffix(parent, "/")] = true
			}
		}
	}
	var names []string
	for _, v := range doc.SourceValues {
		element, ok := strings.CutSuffix(v.Source, "/@ri:filename")
		if ok && !foreign[element] {
			names = append(names, v.Value)
		}
	}
	return names
}

func problem(ref model.SourceRef, status, reason, detail string) model.Document {
	return model.Document{
		Ref: ref, Status: status, Blocks: []model.Block{},
		Gaps:    []model.Gap{{Loc: "document", Reason: reason, Detail: detail}},
		Ignored: map[string]int{},
	}
}

// readOne은 문서 하나를 사본으로 만들어 작업자 프로세스에서 읽는다. 어떤 실패도
// 그 문서의 결과로만 남긴다.
func readOne(ctx context.Context, plan readPlan, l listed, ref model.SourceRef, work, exe string) model.Document {
	ext := extension(ref.Path)
	// Code ingestion requires both an explicit code source and a supported suffix.
	if l.spec.format == validate.CodeFormat {
		if !code.Supports(ref.Path) {
			return problem(ref, "unsupported", "unsupported", "지원하지 않는 코드 확장자: "+ext)
		}
	} else {
		switch ext {
		case ".xhtml", ".docx", ".pptx", ".xlsx", ".csv", ".md":
		default:
			return problem(ref, "unsupported", "unsupported", "지원하지 않는 확장자: "+ext)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, plan.timeout())
	defer cancel()

	dir, err := os.MkdirTemp(work, "doc-*")
	if err != nil {
		return problem(ref, "failed", "crash", err.Error())
	}
	defer os.RemoveAll(dir)

	// 작업자는 원본이 아니라 읽기 전용 임시 사본을 읽는다.
	local := filepath.Join(dir, path.Base(ref.Path))
	sum, err := copyRef(ctx, l.src, ref, local, plan.fileBytes())
	if err != nil {
		return readFailure(ref, err)
	}
	ref.SHA256 = sum
	if ext == ".xhtml" {
		if err := copyCompanions(ctx, l, ref, dir, plan.fileBytes()); err != nil {
			return readFailure(ref, err)
		}
	}

	req := workerRequest{
		IgnoreMacros: l.spec.ignoreMacros,
		Ref:          ref, Seconds: int(plan.timeout() / time.Second), MemoryMB: plan.memoryMB(),
		FileBytes: plan.fileBytes(), UnzipBytes: int64(plan.limits.UnzipMB) << 20,
		ZipRatio: int64(plan.limits.ZipRatio), ZipEntries: plan.limits.ZipEntries,
	}
	request, err := json.Marshal(req)
	if err != nil {
		return problem(ref, "failed", "crash", err.Error())
	}
	var env []string
	if l.spec.format == validate.CodeFormat {
		env = []string{"PATH=" + os.Getenv("PATH")}
	}
	output, err := isolation.Run(ctx, isolation.Spec{
		Path: exe, Args: workerArgv(ref, local, string(request)), Dir: dir,
		Env: env, MaxOutput: plan.outputBytes(), Limits: req.limits(),
	})
	if err != nil {
		var failure *isolation.Failure
		if errors.As(err, &failure) {
			return problem(ref, "failed", failure.Reason, failure.Detail)
		}
		return readFailure(ref, err)
	}
	doc, err := decodeDocument(output, ref)
	if err != nil {
		return problem(ref, "failed", "corrupt", "작업자 출력이 올바르지 않음: "+err.Error())
	}
	return doc
}

func readFailure(ref model.SourceRef, err error) model.Document {
	switch {
	case errors.Is(err, ingest.ErrTooLarge):
		return problem(ref, "rejected", "limit", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return problem(ref, "failed", "timeout", err.Error())
	}
	return problem(ref, "failed", "corrupt", err.Error())
}

// copyRef는 원본을 읽기 전용 사본 dst로 복사하고 SHA-256을 낸다. 목록을 만들 때와
// 내용이 다르면 실패다.
func copyRef(ctx context.Context, src source.Source, ref model.SourceRef, dst string, limit int64) (string, error) {
	rc, err := src.Open(ctx, ref)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	var data bytes.Buffer
	if _, err := io.Copy(&data, io.LimitReader(rc, limit+1)); err != nil {
		return "", err
	}
	if int64(data.Len()) > limit {
		return "", ingest.ErrTooLarge
	}
	sum := sha256.Sum256(data.Bytes())
	digest := hex.EncodeToString(sum[:])
	if ref.SHA256 != "" && digest != ref.SHA256 {
		return "", errors.New("목록을 만든 뒤 원본이 바뀜")
	}
	return digest, os.WriteFile(dst, data.Bytes(), 0o400)
}

// copyCompanions는 Confluence 리더가 곁에서 찾는 메타데이터와 첨부를 사본 옆에 둔다.
// 상한을 넘는 첨부는 리더가 열지 않으므로 있다는 표시만 남긴다.
func copyCompanions(ctx context.Context, l listed, page model.SourceRef, dir string, limit int64) error {
	stem := page.Path[:len(page.Path)-len(".xhtml")]
	parent := page.Path[:len(page.Path)-len(path.Base(page.Path))]
	for _, r := range l.refs {
		if r.Path != stem+".meta.json" && !strings.HasPrefix(r.Path, stem+".attachments/") {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(r.Path, parent)))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		_, err := copyRef(ctx, l.src, r, dst, limit)
		if errors.Is(err, ingest.ErrTooLarge) && r.Path != stem+".meta.json" {
			err = os.WriteFile(dst, nil, 0o400)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", r.Path, err)
		}
	}
	return nil
}
