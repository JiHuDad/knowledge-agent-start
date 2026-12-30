package xlsx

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
	"slices"
	"strings"

	"kl/internal/ingest"
	"kl/internal/ingest/track"
)

const (
	maxDepth  = 256
	maxTags   = 6_000_000 // 메모리 보호: 패키지 전체의 '<' 수
	ratioFrom = 1 << 20   // 이보다 작은 엔트리는 압축비를 따지지 않는다.
)

type part struct {
	name         string
	data         []byte
	root         *track.Node
	instructions []track.Instruction
}

type relation struct {
	id, kind, target string // 내부 대상은 패키지 안의 전체 이름
	external         bool
}

type pack struct {
	names []string // ZIP 순서, 디렉터리 제외
	parts map[string]*part
	rels  map[string][]relation // 원본 부품 이름("" = 패키지) → 관계
}

var namespaces = map[string]string{
	"http://schemas.openxmlformats.org/spreadsheetml/2006/main":           "",
	"http://purl.oclc.org/ooxml/spreadsheetml/main":                       "",
	"http://schemas.openxmlformats.org/package/2006/relationships":        "",
	"http://schemas.openxmlformats.org/package/2006/content-types":        "",
	"http://schemas.openxmlformats.org/officeDocument/2006/relationships": "r",
	"http://purl.oclc.org/ooxml/officeDocument/relationships":             "r",
	"http://schemas.openxmlformats.org/markup-compatibility/2006":         "mc",
	"http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac":         "x14ac",
	"http://schemas.microsoft.com/office/spreadsheetml/2009/9/main":       "x14",
	"http://schemas.microsoft.com/office/spreadsheetml/2010/11/main":      "x15",
	"http://schemas.microsoft.com/office/spreadsheetml/2010/11/ac":        "x15ac",
	"http://schemas.microsoft.com/office/spreadsheetml/2014/revision":     "xr",
	"http://schemas.microsoft.com/office/spreadsheetml/2015/revision2":    "xr2",
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision3":    "xr3",
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision6":    "xr6",
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision10":   "xr10",
	"http://schemas.microsoft.com/office/spreadsheetml/2018/calcfeatures": "xcalcf",
	"http://schemas.openxmlformats.org/drawingml/2006/main":               "a",
	"http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing": "xdr",
	"http://schemas.openxmlformats.org/drawingml/2006/chart":              "c",
	"http://schemas.openxmlformats.org/officeDocument/2006/math":          "m",
	"http://www.w3.org/XML/1998/namespace":                                "xml",
}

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

// isXML은 DOCTYPE과 손상을 확인할 부품이다. VML은 XML이 아닐 수 있어 따로 다룬다.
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
	if len(name) > 1 && name[1] == ':' {
		return true
	}
	return slices.Contains(strings.Split(name, "/"), "..")
}

func load(ctx context.Context, file string, limits Limits) (*pack, error) {
	switch ext := extension(file); ext {
	case ".xlsx":
	case ".xlsm", ".xltm", ".xlam":
		return nil, rejected("macro", "매크로 형식(%s)은 읽지 않음", ext)
	default:
		return nil, &refusal{"unsupported", "unsupported", ".xlsx 파일이 아님"}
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
			return nil, rejected("encrypted", "암호화된 통합 문서")
		}
		return nil, &refusal{"unsupported", "unsupported", "구형 Office(.xls) 형식"}
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, corrupt("ZIP을 열 수 없음: %v", err)
	}
	if len(z.File) > limits.ZipEntries {
		return nil, rejected("limit", "ZIP 엔트리 %d개가 상한 %d개 초과", len(z.File), limits.ZipEntries)
	}
	seen := map[string]bool{}
	var files []*zip.File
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
		if strings.HasSuffix(key, "vbaproject.bin") || strings.Contains(key, "xl/macrosheets/") {
			return nil, rejected("macro", "매크로 포함: %s", f.Name)
		}
		if !strings.HasSuffix(f.Name, "/") {
			files = append(files, f)
		}
	}

	p := &pack{parts: map[string]*part{}, rels: map[string][]relation{}}
	var total int64
	tags := 0
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := inflate(data, f, limits.UnzipBytes-total)
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		n := int64(len(body))
		if n > ratioFrom && n/max(int64(f.CompressedSize64), 1) > limits.ZipRatio ||
			total > ratioFrom && total/max(int64(len(data)), 1) > limits.ZipRatio {
			return nil, rejected("limit", "압축비가 상한 %d 초과: %s", limits.ZipRatio, f.Name)
		}
		if isXML(f.Name) {
			if tags += bytes.Count(body, []byte("<")); tags > maxTags {
				return nil, rejected("limit", "XML 태그 수 상한 초과")
			}
		}
		p.names = append(p.names, f.Name)
		p.parts[f.Name] = &part{name: f.Name, data: body}
	}
	return p, nil
}

// inflate는 머리말의 크기를 믿지 않고 실제로 푼 바이트를 센다.
func inflate(data []byte, f *zip.File, remain int64) ([]byte, error) {
	offset, err := f.DataOffset()
	if err != nil || offset < 0 || uint64(offset) > uint64(len(data)) || f.CompressedSize64 > uint64(len(data))-uint64(offset) {
		return nil, corrupt("손상된 엔트리: %s", f.Name)
	}
	var r io.Reader = bytes.NewReader(data[offset : uint64(offset)+f.CompressedSize64])
	switch f.Method {
	case zip.Store:
	case zip.Deflate:
		r = flate.NewReader(r)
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
	if uint64(len(body)) != f.UncompressedSize64 || crc32.ChecksumIEEE(body) != f.CRC32 {
		return nil, corrupt("크기 또는 CRC가 머리말과 다름: %s", f.Name)
	}
	return body, nil
}

func parsePart(ctx context.Context, pt *part, ignored map[string]int) error {
	root, instructions, err := track.Parse(ctx, pt.data, ignored,
		track.Options{MaxDepth: maxDepth, Name: qualified})
	switch {
	case errors.Is(err, track.ErrDirective):
		return rejected("unsupported", "DOCTYPE 등 DTD 선언은 거부: %s", pt.name)
	case errors.Is(err, track.ErrDepth):
		return rejected("limit", "요소 중첩 상한 초과: %s", pt.name)
	case err != nil:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return corrupt("XML 손상 %s: %v", pt.name, err)
	}
	if len(elements(root)) != 1 || slices.ContainsFunc(root.Kids, track.IsText) {
		return corrupt("루트 요소가 하나가 아님: %s", pt.name)
	}
	pt.root, pt.instructions = root, instructions
	return nil
}

// parseAll은 모든 XML 부품을 읽는다. 주석 수는 ignored에 더한다.
func (p *pack) parseAll(ctx context.Context, ignored map[string]int) error {
	for _, name := range p.names {
		if isXML(name) {
			if err := parsePart(ctx, p.parts[name], ignored); err != nil {
				return err
			}
		}
	}
	types := p.parts["[Content_Types].xml"]
	if types == nil {
		return corrupt("[Content_Types].xml 없음")
	}
	for _, n := range elements(top(types)) {
		kind := strings.ToLower(n.Attrs["ContentType"])
		if strings.Contains(kind, "macroenabled") || strings.Contains(kind, "vbaproject") || strings.Contains(kind, "macrosheet") {
			return rejected("macro", "매크로 콘텐츠 형식: %s", n.Attrs["ContentType"])
		}
	}
	for _, name := range p.names {
		source, ok := relsSource(name)
		if !ok {
			continue
		}
		ids := map[string]bool{}
		for _, n := range elements(top(p.parts[name])) {
			if n.Name != "Relationship" {
				continue
			}
			rel := relation{id: n.Attrs["Id"], kind: path.Base(n.Attrs["Type"]), target: n.Attrs["Target"],
				external: n.Attrs["TargetMode"] == "External"}
			if rel.id == "" || ids[rel.id] {
				return corrupt("관계 ID가 없거나 중복: %s", name)
			}
			ids[rel.id] = true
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

func relsName(source string) string {
	dir, base := path.Split(source)
	return dir + "_rels/" + base + ".rels"
}

func resolve(source, target string) (string, bool) {
	target, _, _ = strings.Cut(target, "#")
	full := strings.TrimPrefix(target, "/")
	if !strings.HasPrefix(target, "/") {
		full = path.Join(path.Dir(source), target)
	}
	full = path.Clean(full)
	return full, full != ".." && !strings.HasPrefix(full, "../")
}

func (p *pack) relation(source, id string) (relation, error) {
	for _, r := range p.rels[source] {
		if r.id == id {
			return r, nil
		}
	}
	return relation{}, corrupt("없는 관계 ID %q: %s", id, source)
}

// required는 관계가 가리키는 XML 부품을 낸다.
func (p *pack) required(name string) (*part, error) {
	pt := p.parts[name]
	if pt == nil || pt.root == nil {
		return nil, corrupt("필요한 부품 없음: %s", name)
	}
	return pt, nil
}

// prefix는 원본 단위 ID를 부품 이름으로 구분한다.
func (pt *part) prefix() {
	var walk func(*track.Node)
	walk = func(n *track.Node) {
		if n.ID != "" {
			n.ID = pt.name + "#" + n.ID
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(pt.root)
}

func top(pt *part) *track.Node {
	if e := elements(pt.root); len(e) > 0 {
		return e[0]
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
