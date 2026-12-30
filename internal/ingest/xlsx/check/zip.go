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
	m := map[string]string{"http://www.w3.org/1999/xhtml": ""}
	const ooxml, ms = "http://schemas.openxmlformats.org/", "http://schemas.microsoft.com/office/spreadsheetml/"
	for _, s := range []string{ooxml + "spreadsheetml/2006/main", "http://purl.oclc.org/ooxml/spreadsheetml/main",
		ooxml + "package/2006/relationships", ooxml + "package/2006/content-types"} {
		m[s] = ""
	}
	for prefix, list := range map[string][]string{
		"r":      {ooxml + "officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships"},
		"mc":     {ooxml + "markup-compatibility/2006"},
		"x14ac":  {ms + "2009/9/ac"},
		"x14":    {ms + "2009/9/main"},
		"x15":    {ms + "2010/11/main"},
		"x15ac":  {ms + "2010/11/ac"},
		"xr":     {ms + "2014/revision"},
		"xr2":    {ms + "2015/revision2"},
		"xr3":    {ms + "2016/revision3"},
		"xr6":    {ms + "2016/revision6"},
		"xr10":   {ms + "2016/revision10"},
		"xcalcf": {ms + "2018/calcfeatures"},
		"a":      {ooxml + "drawingml/2006/main"},
		"xdr":    {ooxml + "drawingml/2006/spreadsheetDrawing"},
		"c":      {ooxml + "drawingml/2006/chart"},
		"m":      {ooxml + "officeDocument/2006/math"},
		"xml":    {"http://www.w3.org/XML/1998/namespace"},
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
	switch strings.ToLower(filepath.Ext(file)) {
	case ".xlsx":
	case ".xlsm", ".xltm", ".xlam":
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
		if strings.HasSuffix(low, "vbaproject.bin") || strings.Contains(low, "xl/macrosheets/") {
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
		if ext := strings.ToLower(path.Ext(f.Name)); ext == ".xml" || ext == ".rels" {
			if tags += bytes.Count(body, []byte{'<'}); tags > 6_000_000 {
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

func readXML(data []byte, name func(xml.Name) string, entity map[string]string) (*xmlverify.Node, error) {
	return xmlverify.ParseWith(data, xmlverify.Options{MaxDepth: 256, Name: name, Entity: entity})
}

func (c *container) parse() error {
	for _, name := range c.order {
		ext := strings.ToLower(path.Ext(name))
		if ext != ".xml" && ext != ".rels" {
			continue
		}
		root, err := readXML(c.raw[name], elementName, nil)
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
		for _, bad := range []string{"macroenabled", "vbaproject", "macrosheet"} {
			if strings.Contains(t, bad) {
				return errMacro
			}
		}
	}
	pattern := regexp.MustCompile(`^((?:.*/)?)_rels/([^/]*)\.rels$`)
	for _, name := range c.order {
		m := pattern.FindStringSubmatch(name)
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
