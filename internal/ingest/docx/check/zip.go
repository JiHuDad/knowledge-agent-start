package check

// 원본 패키지를 확인 쪽에서 따로 연다.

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
	"regexp"
	"slices"
	"strings"

	"kl/internal/xmlverify"
)

type link struct {
	id, kind, target string
	outside          bool
}

type container struct {
	order []string
	raw   map[string][]byte
	xml   map[string]*xmlverify.Node // 합성 루트
	links map[string][]link
}

var spaces = func() map[string]string {
	const ox, pu, ms = "http://schemas.openxmlformats.org/", "http://purl.oclc.org/ooxml/", "http://schemas.microsoft.com/office/"
	m := map[string]string{
		ox + "package/2006/relationships": "", ox + "package/2006/content-types": "",
		"urn:schemas-microsoft-com:vml": "v", "urn:schemas-microsoft-com:office:office": "o",
		"urn:schemas-microsoft-com:office:word": "w10",
	}
	for prefix, list := range map[string][]string{
		"w":   {ox + "wordprocessingml/2006/main", pu + "wordprocessingml/main"},
		"m":   {ox + "officeDocument/2006/math", pu + "officeDocument/math"},
		"r":   {ox + "officeDocument/2006/relationships", pu + "officeDocument/relationships"},
		"a":   {ox + "drawingml/2006/main", pu + "drawingml/main"},
		"wp":  {ox + "drawingml/2006/wordprocessingDrawing", pu + "drawingml/wordprocessingDrawing"},
		"pic": {ox + "drawingml/2006/picture", pu + "drawingml/picture"},
		"c":   {ox + "drawingml/2006/chart", pu + "drawingml/chart"},
		"dgm": {ox + "drawingml/2006/diagram", pu + "drawingml/diagram"},
		"mc":  {ox + "markup-compatibility/2006"},
		"xml": {"http://www.w3.org/XML/1998/namespace"},
		"wne": {ms + "word/2006/wordml"}, "w14": {ms + "word/2010/wordml"}, "w15": {ms + "word/2012/wordml"},
		"w16se": {ms + "word/2015/wordml/symex"}, "w16cid": {ms + "word/2016/wordml/cid"},
		"w16": {ms + "word/2018/wordml"}, "w16cex": {ms + "word/2018/wordml/cex"},
		"w16sdtdh": {ms + "word/2020/wordml/sdtdatahash"}, "w16du": {ms + "word/2023/wordml/word16du"},
		"wp14": {ms + "word/2010/wordprocessingDrawing"}, "wps": {ms + "word/2010/wordprocessingShape"},
		"wpg": {ms + "word/2010/wordprocessingGroup"}, "wpc": {ms + "word/2010/wordprocessingCanvas"},
		"a14": {ms + "drawing/2010/main"},
	} {
		for _, s := range list {
			m[s] = prefix
		}
	}
	return m
}()

func elementName(n xml.Name) string {
	space := n.Space
	if prefix, ok := spaces[space]; ok {
		space = prefix
	}
	if space != "" {
		space += ":"
	}
	return space + n.Local
}

var drive = regexp.MustCompile(`^.:`)

var relationshipFile = regexp.MustCompile(`^((?:.*/)?)_rels/([^/]*)\.rels$`)

func open(ctx context.Context, file string, limits Limits) (*container, error) {
	def := func(v *int64, d int64) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&limits.FileBytes, 30<<20)
	def(&limits.UnzipBytes, 200<<20)
	def(&limits.ZipRatio, 100)
	if limits.ZipEntries <= 0 {
		limits.ZipEntries = 5000
	}
	ext := strings.ToLower(filepath.Ext(file))
	switch ext {
	case ".docx", ".doc":
	case ".docm", ".dotm":
		return nil, errMacro
	default:
		return nil, errOther
	}
	data, err := xmlverify.ReadFile(file, limits.FileBytes)
	switch {
	case errors.Is(err, xmlverify.ErrTooLarge):
		return nil, errLimit
	case errors.Is(err, xmlverify.ErrNotPlain):
		return nil, errUnsafe
	case err != nil:
		return nil, err
	}
	if bytes.HasPrefix(data, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		var wide []byte
		for _, c := range []byte("EncryptedPackage") {
			wide = append(wide, c, 0)
		}
		if bytes.Contains(data, wide) {
			return nil, errEncrypted
		}
		return nil, errOther
	}
	if ext == ".doc" {
		return nil, errOther
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, errCorrupt
	}
	if len(z.File) > limits.ZipEntries {
		return nil, errLimit
	}
	names := map[string]bool{}
	for _, f := range z.File {
		n := f.Name
		if n == "" || n[0] == '/' || strings.ContainsRune(n, '\\') || strings.ContainsRune(n, 0) || drive.MatchString(n) ||
			slices.Contains(strings.Split(n, "/"), "..") || f.Mode()&fs.ModeSymlink != 0 {
			return nil, errUnsafe
		}
		if f.Flags&1 != 0 {
			return nil, errEncrypted
		}
		low := strings.ToLower(n)
		if names[low] {
			return nil, errCorrupt
		}
		names[low] = true
		if strings.HasSuffix(low, "vbaproject.bin") || strings.HasSuffix(low, "vbadata.xml") {
			return nil, errMacro
		}
	}
	c := &container{raw: map[string][]byte{}, xml: map[string]*xmlverify.Node{}, links: map[string][]link{}}
	var sum int64
	tags := 0
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, errCorrupt
		}
		// 머리말의 해제 크기를 믿지 않고 실제로 푼 바이트를 센다.
		body, err := expand(f, limits.UnzipBytes-sum)
		if err != nil {
			return nil, err
		}
		n := int64(len(body))
		sum += n
		const floor = 1 << 20
		if n > floor && n/max(int64(f.CompressedSize64), 1) > limits.ZipRatio ||
			sum > floor && sum/max(int64(len(data)), 1) > limits.ZipRatio {
			return nil, errLimit
		}
		if x := strings.ToLower(path.Ext(f.Name)); x == ".xml" || x == ".rels" {
			if tags += bytes.Count(body, []byte{'<'}); tags > 4_000_000 {
				return nil, errLimit
			}
		}
		c.order = append(c.order, f.Name)
		c.raw[f.Name] = body
	}
	return c, c.parse()
}

func expand(f *zip.File, remain int64) ([]byte, error) {
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, errCorrupt
	}
	if f.Method == zip.Deflate {
		raw = flate.NewReader(raw)
	}
	body, err := io.ReadAll(io.LimitReader(raw, remain+1))
	if int64(len(body)) > remain {
		return nil, errLimit
	}
	if err != nil || uint64(len(body)) != f.UncompressedSize64 || crc32.ChecksumIEEE(body) != f.CRC32 {
		return nil, errCorrupt
	}
	return body, nil
}

func (c *container) parse() error {
	for _, name := range c.order {
		if ext := strings.ToLower(path.Ext(name)); ext != ".xml" && ext != ".rels" {
			continue
		}
		root, err := xmlverify.ParseWith(c.raw[name], xmlverify.Options{MaxDepth: 256, Name: elementName})
		switch {
		case errors.Is(err, xmlverify.ErrDirective):
			return errUnsafe
		case errors.Is(err, xmlverify.ErrDepth):
			return errLimit
		case err != nil:
			return errCorrupt
		}
		if len(root.Kids) != 1 || root.Kids[0].Name == "" {
			return errCorrupt
		}
		c.xml[name] = root
	}
	types := c.xml["[Content_Types].xml"]
	if types == nil {
		return errCorrupt
	}
	for _, n := range children(types.Kids[0]) {
		t := strings.ToLower(n.Attrs["ContentType"])
		for _, bad := range []string{"macroenabled", "vbaproject", "vbadata"} {
			if strings.Contains(t, bad) {
				return errMacro
			}
		}
	}
	for _, name := range c.order {
		m := relationshipFile.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		source := m[1] + m[2]
		ids := map[string]bool{}
		for _, n := range children(c.xml[name].Kids[0]) {
			if n.Name != "Relationship" {
				continue
			}
			l := link{n.Attrs["Id"], path.Base(n.Attrs["Type"]), n.Attrs["Target"], n.Attrs["TargetMode"] == "External"}
			if l.id == "" || ids[l.id] {
				return errCorrupt
			}
			ids[l.id] = true
			if !l.outside {
				t, _, _ := strings.Cut(l.target, "#")
				if strings.HasPrefix(t, "/") {
					t = path.Clean(t[1:])
				} else {
					t = path.Join(path.Dir(source), t)
				}
				if t == ".." || strings.HasPrefix(t, "../") {
					return errUnsafe
				}
				l.target = t
			}
			c.links[source] = append(c.links[source], l)
		}
	}
	return nil
}
