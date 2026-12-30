package pptx_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kl/internal/ingest/pptx"
	"kl/internal/model"
)

func refused(t *testing.T, data []byte, file string, limits pptx.Limits, status, reason string) {
	t.Helper()
	r := pptx.Reader{Limits: limits}
	path := save(t, file, data)
	doc, err := r.Read(context.Background(), model.SourceRef{}, path)
	if err != nil || doc.Status != status || len(doc.Gaps) != 1 || doc.Gaps[0].Reason != reason || doc.Gaps[0].Loc != "document" ||
		len(doc.Blocks) != 0 || len(doc.Ignored) != 0 || len(doc.SourceValues) != 0 || doc.Trace != nil {
		t.Fatalf("%v %+v", err, doc)
	}
	verified(t, r, path, doc)
	doc.Gaps[0].Detail += " "
	if r.Verify(t.Context(), doc.Ref, path, encoded(t, doc)) == nil {
		t.Fatal("거부·손상 상세 변조 통과")
	}
}

func TestRefusals(t *testing.T) {
	normal := ordered()
	data := pack(t, normal)
	defaults := pptx.Limits{}
	for _, name := range []string{"a.pptm", "a.POTM", "a.ppsm"} {
		refused(t, data, name, defaults, "rejected", "macro")
	}
	for _, name := range []string{"a.ppt", "a.txt"} {
		refused(t, data, name, defaults, "unsupported", "unsupported")
	}
	for _, name := range []string{"../x.xml", "/x.xml", `ppt\bad.xml`, "C:/x.xml"} {
		refused(t, pack(t, normal, &zip.FileHeader{Name: name}), "a.pptx", defaults, "rejected", "unsupported")
	}
	symlink := &zip.FileHeader{Name: "link"}
	symlink.SetMode(os.ModeSymlink | 0777)
	refused(t, pack(t, normal, symlink), "a.pptx", defaults, "rejected", "unsupported")
	refused(t, pack(t, normal, &zip.FileHeader{Name: "enc", Flags: 1}), "a.pptx", defaults, "rejected", "encrypted")
	ole := "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"
	refused(t, []byte(ole), "a.pptx", defaults, "unsupported", "unsupported")
	refused(t, []byte(ole+"E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00"), "a.pptx", defaults, "rejected", "encrypted")
	for _, b := range [][]byte{nil, []byte("bad"), data[:len(data)/2], pack(t, broken())} {
		refused(t, b, "a.pptx", defaults, "failed", "corrupt")
	}
	for _, limit := range []pptx.Limits{{FileBytes: 10}, {UnzipBytes: 512}, {ZipEntries: 2}} {
		refused(t, data, "a.pptx", limit, "rejected", "limit")
	}
	for _, c := range []struct{ name, value, reason string }{
		{"ppt/vbaProject.bin", "x", "macro"},
		{"[Content_Types].xml", `<Types><Override ContentType="application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml"/></Types>`, "macro"},
		{"other.xml", `<!DOCTYPE x [<!ENTITY bad SYSTEM "file:///invalid">]><x/>`, "unsupported"},
		{links, rels(rel("r", "image", "../../../outside")), "unsupported"},
		{"other.xml", "<x><y></x>", "corrupt"},
		{"other.xml", "<x/><y/>", "corrupt"},
		{first, slide(`<p:sp a="1" a="2"/>`), "corrupt"},
		{first, slide(para("\xff")), "corrupt"},
		{first, "", "corrupt"},
		{main, "", "corrupt"},
		{"PPT/PRESENTATION.XML", "<x/>", "corrupt"},
		{links, rels(rel("r", "image", "a"), rel("r", "image", "b")), "corrupt"},
		{first, strings.Repeat("<x>", 400) + strings.Repeat("</x>", 400), "limit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := ordered()
			if c.value == "" {
				delete(f, c.name)
			} else {
				f[c.name] = c.value
			}
			status := "rejected"
			if c.reason == "corrupt" {
				status = "failed"
			}
			refused(t, pack(t, f), "a.pptx", defaults, status, c.reason)
		})
	}
}

func TestActualInflatedBytes(t *testing.T) {
	files := ordered()
	files["z.bin"] = strings.Repeat("z", 4<<20)
	data := pack(t, files)
	refused(t, data, "a.pptx", pptx.Limits{}, "rejected", "limit")
	pos := bytes.LastIndex(data, []byte("PK\x01\x02"))
	if pos < 0 {
		t.Fatal("중앙 디렉터리 없음")
	}
	binary.LittleEndian.PutUint32(data[pos+24:], 1)
	refused(t, data, "a.pptx", pptx.Limits{UnzipBytes: 1 << 20}, "rejected", "limit")
	refused(t, data, "a.pptx", pptx.Limits{ZipRatio: 9999}, "failed", "corrupt")
}

func TestCanceledAndMissing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var r pptx.Reader
	if _, err := r.Read(ctx, model.SourceRef{}, "없음.pptx"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := r.Read(context.Background(), model.SourceRef{}, filepath.Join(t.TempDir(), "없음.pptx")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestLarge(t *testing.T) {
	var body strings.Builder
	for i := range 20000 {
		body.WriteString(para(fmt.Sprintf("문단 %d", i)))
	}
	d := read(t, deck(shape("3", body.String())))
	if d.Status != "ok" || len(d.Blocks) != 20000 || d.Blocks[19999].Loc != "slide[1]/shape[3]/p[20000]" {
		t.Fatal(d.Status, len(d.Blocks))
	}
}

func TestMutations(t *testing.T) {
	seed := rand.New(rand.NewSource(145))
	original := pack(t, mixed())
	for i := range 120 {
		b := bytes.Clone(original)
		switch i % 3 {
		case 0:
			b = b[:seed.Intn(len(b))]
		case 1:
			for range 1 + seed.Intn(5) {
				b[seed.Intn(len(b))] ^= byte(1 + seed.Intn(255))
			}
		case 2:
			f := mixed()
			xml := []byte(f[first])
			xml[seed.Intn(len(xml))] ^= byte(1 + seed.Intn(255))
			f[first] = string(xml)
			b = pack(t, f)
		}
		path := save(t, "변형.pptx", b)
		d, err := (pptx.Reader{}).Read(context.Background(), model.SourceRef{}, path)
		if err != nil || d.Status == "" {
			t.Fatalf("%d: %v", i, err)
		}
		verified(t, pptx.Reader{}, path, d)
	}
	// XML 문법은 맞지만 도형의 부모가 잘못된 경우도 패닉 없이 보고한다.
	f := ordered()
	f[main] = strings.Replace(f[main], "<p:sldIdLst>", shape("2", para("위치 오류"))+"<p:sldIdLst>", 1)
	if d := read(t, f); d.Status != "partial" {
		t.Fatal(d.Status)
	}
}

func TestSampleMutations(t *testing.T) {
	rng := rand.New(rand.NewSource(146))
	for _, name := range []string{"정상", "복합", "손상"} {
		t.Run(name, func(t *testing.T) {
			original, err := os.ReadFile("testdata/" + name + " 발표.pptx")
			if err != nil {
				t.Fatal(err)
			}
			for i := range 40 {
				b := bytes.Clone(original)
				if i%2 == 0 {
					b = b[:rng.Intn(len(b))]
				} else {
					for range 1 + rng.Intn(5) {
						b[rng.Intn(len(b))] ^= byte(1 + rng.Intn(255))
					}
				}
				readVerified(t, save(t, "무작위 변경.pptx", b))
			}
		})
	}
}
