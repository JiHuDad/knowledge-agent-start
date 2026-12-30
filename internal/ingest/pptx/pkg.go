package pptx

// ZIP 열기와 보안 상한, 부품(XML)과 관계 파일의 해석.

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/xml"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"kl/internal/ingest"
	"kl/internal/ingest/track"
)

const (
	maxDepth  = 256
	maxTags   = 4_000_000 // 메모리 보호: 패키지 전체의 '<' 수
	ratioFrom = 1 << 20   // 이보다 작은 엔트리는 압축비를 따지지 않는다.
)

type part struct {
	data         []byte
	root         *track.Node // 합성 루트. XML이 아니면 nil
	instructions []track.Instruction
}

type relation struct {
	id, kind, target string // 내부 대상은 패키지 안의 전체 이름
	external         bool
	source, raw      string
}

type pack struct {
	names []string // ZIP 순서, 디렉터리 제외
	parts map[string]*part
	rels  map[string][]relation // 원본 부품 이름("" = 패키지) → 관계
}

// 이름공간 URI를 흔한 접두어로 바꾼다. strict와 transitional은 같은 접두어다.
var namespaces = func() map[string]string {
	const (
		ox = "http://schemas.openxmlformats.org/"
		pu = "http://purl.oclc.org/ooxml/"
		ms = "http://schemas.microsoft.com/office/"
	)
	m := map[string]string{
		ox + "package/2006/relationships":         "",
		ox + "package/2006/content-types":         "",
		ox + "markup-compatibility/2006":          "mc",
		"http://www.w3.org/XML/1998/namespace":    "xml",
		"urn:schemas-microsoft-com:vml":           "v",
		"urn:schemas-microsoft-com:office:office": "o",
		ms + "drawing/2010/main":                  "a14",
		ms + "drawing/2014/main":                  "a16",
		ms + "drawing/2016/SVG/main":              "asvg",
		ms + "powerpoint/2010/main":               "p14",
		ms + "powerpoint/2012/main":               "p15",
		ms + "powerpoint/2018/8/main":             "p188",
		ms + "powerpoint/2018/8/animation":        "p188anim",
	}
	for prefix, suffix := range map[string]string{"p": "presentationml", "m": "math", "r": "relationships"} {
		if prefix == "p" {
			m[ox+suffix+"/2006/main"], m[pu+suffix+"/main"] = prefix, prefix
			continue
		}
		m[ox+"officeDocument/2006/"+suffix], m[pu+"officeDocument/"+suffix] = prefix, prefix
	}
	for prefix, suffix := range map[string]string{"a": "main", "c": "chart", "dgm": "diagram"} {
		m[ox+"drawingml/2006/"+suffix], m[pu+"drawingml/"+suffix] = prefix, prefix
	}
	return m
}()

func qualified(n xml.Name) string {
	space, known := namespaces[n.Space]
	if !known {
		space = n.Space
	}
	if space == "" {
		return n.Local
	}
	return space + ":" + n.Local
}

func isXML(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".xml", ".rels":
		return true
	}
	return false
}

func badName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
		return true
	}
	if strings.Contains(name, ":") {
		return true
	}
	return slices.Contains(strings.Split(name, "/"), "..")
}

func load(ctx context.Context, file string, limits Limits) (*pack, error) {
	// filepath.Ext는 OS 경로 구분자를 알고 있어 폴더 이름의 점과 헷갈리지 않는다.
	switch ext := strings.ToLower(filepath.Ext(file)); ext {
	case ".pptx", ".ppt":
	case ".pptm", ".potm", ".ppsm":
		return nil, rejected("macro", "매크로 형식(%s)은 읽지 않음", ext)
	default:
		return nil, &refusal{"unsupported", "unsupported", ".pptx 파일이 아님"}
	}
	data, err := ingest.ReadFile(file, limits.FileBytes)
	switch {
	case errors.Is(err, ingest.ErrTooLarge):
		return nil, rejected("limit", "%v", err)
	case errors.Is(err, ingest.ErrNotPlain):
		return nil, rejected("unsupported", "%v", err)
	case err != nil:
		return nil, err
	}
	if bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) {
		if bytes.Contains(data, []byte("E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00")) {
			return nil, rejected("encrypted", "암호화된 문서")
		}
		return nil, &refusal{"unsupported", "unsupported", "구형 Office(.ppt) 형식"}
	}
	if strings.EqualFold(filepath.Ext(file), ".ppt") {
		return nil, &refusal{"unsupported", "unsupported", "구형 .ppt 확장자"}
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, corrupt("ZIP을 열 수 없음: %v", err)
	}
	if len(z.File) > limits.ZipEntries {
		return nil, rejected("limit", "ZIP 엔트리 %d개가 상한 %d개 초과", len(z.File), limits.ZipEntries)
	}
	seen := map[string]bool{}

	for _, f := range z.File {
		switch {
		case badName(f.Name):
			return nil, rejected("unsupported", "경로 이탈 또는 절대 경로 엔트리: %q", f.Name)
		case f.Mode()&fs.ModeSymlink != 0:
			return nil, rejected("unsupported", "링크 엔트리: %q", f.Name)
		case f.Flags&1 != 0:
			return nil, rejected("encrypted", "암호화된 엔트리: %q", f.Name)
		}
		key := strings.ToLower(f.Name)
		if seen[key] {
			return nil, corrupt("같은 이름의 엔트리: %q", f.Name)
		}
		seen[key] = true
		if strings.HasSuffix(key, "vbaproject.bin") || strings.HasSuffix(key, "vbadata.xml") {
			return nil, rejected("macro", "매크로 포함: %s", f.Name)
		}
	}

	p := &pack{parts: map[string]*part{}, rels: map[string][]relation{}}
	var total int64
	tags := 0
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// 거짓 원본 크기와 무관하게 압축비 상한을 넘는 즉시 읽기를 멈춘다.
		remain := limits.UnzipBytes - total
		compressed := max(int64(f.CompressedSize64), 1)
		if limits.ZipRatio < remain/compressed {
			remain = min(remain, max(ratioFrom, compressed*limits.ZipRatio))
		}
		body, err := inflate(data, f, remain)
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		n := int64(len(body))
		if n > ratioFrom && (n-1)/max(int64(f.CompressedSize64), 1) >= limits.ZipRatio ||
			total > ratioFrom && (total-1)/max(int64(len(data)), 1) >= limits.ZipRatio {
			return nil, rejected("limit", "압축비가 상한 %d 초과: %s", limits.ZipRatio, f.Name)
		}
		if strings.HasSuffix(f.Name, "/") {
			if n != 0 {
				return nil, corrupt("디렉터리 엔트리에 내용이 있음: %s", f.Name)
			}
			continue
		}
		if !isXML(f.Name) {
			body = nil
		} else if tags += bytes.Count(body, []byte("<")); tags > maxTags {
			return nil, rejected("limit", "XML 태그 수 상한 초과")
		}
		p.names = append(p.names, f.Name)
		p.parts[f.Name] = &part{data: body}
	}
	return p, nil
}

// inflate는 머리말의 크기를 믿지 않고 실제로 푼 바이트를 센다.
func inflate(data []byte, f *zip.File, remain int64) ([]byte, error) {
	offset, err := f.DataOffset()
	if err != nil || offset < 0 || uint64(offset) > uint64(len(data)) || f.CompressedSize64 > uint64(len(data))-uint64(offset) {
		return nil, corrupt("손상된 엔트리: %s", f.Name)
	}
	raw := bytes.NewReader(data[offset : uint64(offset)+f.CompressedSize64])
	var r io.Reader = raw
	switch f.Method {
	case zip.Store:
	case zip.Deflate:
		stream := flate.NewReader(raw)
		defer stream.Close()
		r = stream
	default:
		return nil, corrupt("지원하지 않는 압축 방식: %s", f.Name)
	}
	body, err := io.ReadAll(io.LimitReader(r, remain+1))
	if int64(len(body)) > remain {
		return nil, rejected("limit", "압축 해제 크기 상한 초과: %s", f.Name)
	}
	if err != nil {
		return nil, corrupt("압축 해제 실패: %s", f.Name)
	}
	if raw.Len() != 0 || uint64(len(body)) != f.UncompressedSize64 || crc32.ChecksumIEEE(body) != f.CRC32 {
		return nil, corrupt("크기 또는 CRC가 머리말과 다름: %s", f.Name)
	}
	return body, nil
}

// parseAll은 모든 XML 부품과 관계를 읽는다. 주석 수는 ignored에 더한다.
func (p *pack) parseAll(ctx context.Context, ignored map[string]int) error {
	for _, name := range p.names {
		if !isXML(name) {
			continue
		}
		pt := p.parts[name]
		root, instructions, err := track.Parse(ctx, pt.data, ignored, track.Options{MaxDepth: maxDepth, Name: qualified})
		switch {
		case errors.Is(err, track.ErrDirective):
			return rejected("unsupported", "DOCTYPE 등 DTD 선언은 거부: %s", name)
		case errors.Is(err, track.ErrDepth):
			return rejected("limit", "요소 중첩 상한 초과: %s", name)
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return corrupt("XML 손상 %s: %v", name, err)
		}
		if len(elements(root)) != 1 || slices.ContainsFunc(root.Kids, track.IsText) {
			return corrupt("루트 요소가 하나가 아님: %s", name)
		}
		pt.root, pt.instructions = root, instructions
		pt.data = nil
	}
	types := p.parts["[Content_Types].xml"]
	if top(types).Name != "Types" {
		return corrupt("[Content_Types].xml 손상 또는 없음")
	}
	for _, n := range elements(top(types)) {
		kind := strings.ToLower(n.Attrs["ContentType"])
		if strings.Contains(kind, "macroenabled") || strings.Contains(kind, "vbaproject") || strings.Contains(kind, "vbadata") {
			return rejected("macro", "매크로 콘텐츠 형식: %s", n.Attrs["ContentType"])
		}
	}
	for _, name := range p.names {
		source, ok := relsSource(name)
		if !ok {
			continue
		}
		if top(p.parts[name]).Name != "Relationships" {
			return corrupt("잘못된 관계 부품: %s", name)
		}
		ids := map[string]bool{}
		for _, n := range elements(top(p.parts[name])) {
			if n.Name != "Relationship" {
				continue
			}
			rel := relation{source: name + "#" + n.ID + "/@Target", raw: n.Attrs["Target"], id: n.Attrs["Id"], kind: path.Base(n.Attrs["Type"]), target: n.Attrs["Target"],
				external: strings.EqualFold(n.Attrs["TargetMode"], "External")}
			if rel.id == "" || ids[rel.id] {
				return corrupt("관계 ID가 없거나 중복: %s", name)
			}
			ids[rel.id] = true
			if strings.EqualFold(rel.kind, "vbaProject") {
				return rejected("macro", "매크로 관계: %s", name)
			}
			if !rel.external {
				full, ok := resolve(source, rel.target)
				if !ok {
					return rejected("unsupported", "패키지 밖을 가리키는 관계: %q", rel.target)
				}
				rel.target = full
			}
			p.rels[source] = append(p.rels[source], rel)
		}
	}
	return nil
}

// relsSource는 관계 파일 이름에서 원본 부품 이름을 낸다.
func relsSource(name string) (string, bool) {
	dir, base := path.Split(name)
	if !strings.HasSuffix(dir, "_rels/") || !strings.HasSuffix(base, ".rels") {
		return "", false
	}
	return strings.TrimSuffix(dir, "_rels/") + strings.TrimSuffix(base, ".rels"), true
}

func resolve(source, target string) (string, bool) {
	target, _, _ = strings.Cut(target, "#")
	if strings.ContainsAny(target, "\\:\x00") || strings.HasPrefix(target, "//") {
		return "", false
	}
	full := strings.TrimPrefix(target, "/")
	if !strings.HasPrefix(target, "/") {
		full = path.Join(path.Dir(source), target)
	}
	full = path.Clean(full)
	return full, full != ".." && !strings.HasPrefix(full, "../")
}

func top(pt *part) *track.Node {
	if pt != nil && pt.root != nil {
		if e := elements(pt.root); len(e) > 0 {
			return e[0]
		}
	}
	return &track.Node{}
}

func elements(n *track.Node) []*track.Node {
	var out []*track.Node
	for _, k := range n.Kids {
		if k.Name != "" {
			out = append(out, k)
		}
	}
	return out
}

func child(n *track.Node, name string) *track.Node {
	for _, k := range n.Kids {
		if k.Name == name {
			return k
		}
	}
	return nil
}

// text는 직접 쓴 글자를 공백까지 그대로 잇는다.
func text(n *track.Node) string {
	var b strings.Builder
	for _, k := range n.Kids {
		if k.Name == "" {
			b.WriteString(k.Text)
		}
	}
	return b.String()
}

// deepText는 하위의 공백뿐이 아닌 글자를 문서 순서로 낸다.
func deepText(n *track.Node) (out []string) {
	if track.IsText(n) {
		return []string{n.Text}
	}
	for _, k := range n.Kids {
		out = append(out, deepText(k)...)
	}
	return out
}
