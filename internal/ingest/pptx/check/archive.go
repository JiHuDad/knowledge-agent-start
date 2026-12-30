package check

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"kl/internal/xmlverify"
)

type node = xmlverify.Node
type part struct {
	name          string
	data          []byte
	tree          *node
	used, tracked bool
}

func (p *part) root() *node {
	if p == nil || p.tree == nil {
		return nil
	}
	return p.tree.Kids[0]
}

func positive(n, fallback int64) int64 {
	if n > 0 {
		return n
	}
	return fallback
}

func archive(file string, l Limits) (*zip.Reader, int64, error) {
	ext := strings.ToLower(filepath.Ext(file))
	switch ext {
	case ".pptm", ".potm", ".ppsm":
		return nil, 0, deny("macro", "매크로 형식(%s)은 읽지 않음", ext)
	case ".ppt", ".pptx":
	default:
		return nil, 0, &stop{"unsupported", "unsupported", ".pptx 파일이 아님"}
	}
	raw, err := xmlverify.ReadFile(file, positive(l.FileBytes, 30<<20))
	switch err {
	case xmlverify.ErrNotPlain:
		return nil, 0, deny("unsupported", "%s", err)
	case xmlverify.ErrTooLarge:
		return nil, 0, deny("limit", "%s", err)
	case nil:
	default:
		return nil, 0, err
	}
	if bytes.HasPrefix(raw, []byte{208, 207, 17, 224, 161, 177, 26, 225}) {
		var marker []byte
		for _, b := range []byte("EncryptedPackage") {
			marker = append(marker, b, 0)
		}
		if bytes.Contains(raw, marker) {
			return nil, 0, deny("encrypted", "암호화된 문서")
		}
		return nil, 0, &stop{"unsupported", "unsupported", "구형 Office(.ppt) 형식"}
	}
	if ext == ".ppt" {
		return nil, 0, &stop{"unsupported", "unsupported", "구형 .ppt 확장자"}
	}
	size := int64(len(raw))
	z, err := zip.NewReader(bytes.NewReader(raw), size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, 0, invalid("ZIP을 열 수 없음: %v", err)
	}
	if count := positive(int64(l.ZipEntries), 5000); int64(len(z.File)) > count {
		return nil, 0, deny("limit", "ZIP 엔트리 %d개가 상한 %d개 초과", len(z.File), count)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		low := strings.ToLower(f.Name)
		switch {
		case low == "" || strings.HasPrefix(low, "/") || strings.ContainsAny(low, "\\:\x00") || strings.Contains("/"+low+"/", "/../"):
			return nil, 0, deny("unsupported", "경로 이탈 또는 절대 경로 엔트리: %q", f.Name)
		case f.Mode()&fs.ModeSymlink != 0:
			return nil, 0, deny("unsupported", "링크 엔트리: %q", f.Name)
		case f.Flags&1 != 0:
			return nil, 0, deny("encrypted", "암호화된 엔트리: %q", f.Name)
		case names[low]:
			return nil, 0, invalid("같은 이름의 엔트리: %q", f.Name)
		case strings.HasSuffix(low, "vbaproject.bin"), strings.HasSuffix(low, "vbadata.xml"):
			return nil, 0, deny("macro", "매크로 포함: %s", f.Name)
		}
		names[low] = true
	}
	return z, size, nil
}

// Open은 신고된 원본 크기까지만 읽으므로 OpenRaw에서 직접 해제한다.
// flate에 ByteReader를 주어 스트림 뒤의 잉여 바이트도 검출한다.
func unpack(f *zip.File, size, budget int64) ([]byte, error) {
	start, err := f.DataOffset()
	if err != nil || start < 0 || start > size || f.CompressedSize64 > uint64(size-start) {
		return nil, invalid("손상된 엔트리: %s", f.Name)
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, invalid("손상된 엔트리: %s", f.Name)
	}
	input := bufio.NewReader(raw)
	var payload io.Reader = input
	switch f.Method {
	case zip.Deflate:
		decoder := flate.NewReader(input)
		defer decoder.Close()
		payload = decoder
	case zip.Store:
	default:
		return nil, invalid("지원하지 않는 압축 방식: %s", f.Name)
	}
	data, err := io.ReadAll(io.LimitReader(payload, budget+1))
	if int64(len(data)) > budget {
		return nil, deny("limit", "압축 해제 크기 상한 초과: %s", f.Name)
	}
	if err != nil {
		return nil, invalid("압축 해제 실패: %s", f.Name)
	}
	if _, err := input.ReadByte(); err != io.EOF || f.UncompressedSize64 != uint64(len(data)) || f.CRC32 != crc32.ChecksumIEEE(data) {
		return nil, invalid("크기 또는 CRC가 머리말과 다름: %s", f.Name)
	}
	return data, nil
}

func (d *audit) load(file string, l Limits) error {
	z, size, err := archive(file, l)
	if err != nil {
		return err
	}
	d.files = make(map[string]*part)
	const threshold = 1 << 20
	limit, ratio := positive(l.UnzipBytes, 200<<20), positive(l.ZipRatio, 100)
	var total int64
	tags := 0
	for _, f := range z.File {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		budget := limit - total
		packed := max(1, int64(f.CompressedSize64))
		if budget/packed > ratio {
			budget = min(budget, max(threshold, ratio*packed))
		}
		data, err := unpack(f, size, budget)
		if err != nil {
			return err
		}
		n := int64(len(data))
		total += n
		if (n > threshold && (n-1)/ratio >= packed) || (total > threshold && (total-1)/ratio >= size) {
			return deny("limit", "압축비가 상한 %d 초과: %s", ratio, f.Name)
		}
		if strings.HasSuffix(f.Name, "/") {
			if n > 0 {
				return invalid("디렉터리 엔트리에 내용이 있음: %s", f.Name)
			}
			continue
		}
		p := &part{name: f.Name}
		switch strings.ToLower(path.Ext(p.name)) {
		case ".xml", ".rels":
			tags += bytes.Count(data, []byte{'<'})
			if tags > 4_000_000 {
				return deny("limit", "XML 태그 수 상한 초과")
			}
			p.data = data
		}
		d.files[p.name] = p
		d.order = append(d.order, p)
	}
	for _, p := range d.order {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		if p.data == nil {
			continue
		}
		tree, err := xmlverify.ParseWith(p.data, xmlverify.Options{MaxDepth: 256, Name: qname})
		p.data = nil
		switch err {
		case xmlverify.ErrDirective:
			return deny("unsupported", "DOCTYPE 등 DTD 선언은 거부: %s", p.name)
		case xmlverify.ErrDepth:
			return deny("limit", "요소 중첩 상한 초과: %s", p.name)
		case nil:
		default:
			return invalid("XML 손상 %s: %v", p.name, err)
		}
		if len(tree.Kids) != 1 || tree.Kids[0].Name == "" {
			return invalid("루트 요소가 하나가 아님: %s", p.name)
		}
		if tree.Comments > 0 {
			d.doc.Ignored["#comment"] += tree.Comments
		}
		p.tree = tree
	}
	return d.index()
}
