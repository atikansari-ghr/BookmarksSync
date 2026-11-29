package siteicons_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

func pngBytes(t testing.TB, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// icoWith wraps image payloads in an ICO directory. Each entry declares width w.
func icoWith(entries ...struct {
	w   int
	bpp int
	img []byte
}) []byte {
	var hdr, body bytes.Buffer
	binary.Write(&hdr, binary.LittleEndian, []uint16{0, 1, uint16(len(entries))})
	off := 6 + 16*len(entries)
	for _, e := range entries {
		wb := byte(e.w)
		if e.w >= 256 {
			wb = 0
		}
		hdr.Write([]byte{wb, wb, 0, 0})
		binary.Write(&hdr, binary.LittleEndian, []uint16{1, uint16(e.bpp)})
		binary.Write(&hdr, binary.LittleEndian, []uint32{uint32(len(e.img)), uint32(off)})
		off += len(e.img)
		body.Write(e.img)
	}
	return append(hdr.Bytes(), body.Bytes()...)
}

type icoEntry = struct {
	w   int
	bpp int
	img []byte
}

// dib32 builds a 32bpp icon DIB (doubled height plus AND mask) filled with c.
func dib32(w int, c color.NRGBA) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, []uint32{40, uint32(w), uint32(2 * w)})
	binary.Write(&b, binary.LittleEndian, []uint16{1, 32})
	binary.Write(&b, binary.LittleEndian, []uint32{0, 0, 0, 0, 0, 0})
	for i := 0; i < w*w; i++ {
		b.Write([]byte{c.B, c.G, c.R, c.A})
	}
	b.Write(make([]byte, ((w+31)/32)*4*w))
	return b.Bytes()
}

// dib8 builds an 8bpp palette icon DIB whose top-left pixel is masked transparent.
func dib8(w int, c color.NRGBA) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, []uint32{40, uint32(w), uint32(2 * w)})
	binary.Write(&b, binary.LittleEndian, []uint16{1, 8})
	binary.Write(&b, binary.LittleEndian, []uint32{0, 0, 0, 0, 2, 0})
	b.Write([]byte{0, 0, 0, 0, c.B, c.G, c.R, 0}) // palette: black, c
	stride := ((w*8 + 31) / 32) * 4
	for y := 0; y < w; y++ {
		row := make([]byte, stride)
		for x := 0; x < w; x++ {
			row[x] = 1
		}
		b.Write(row)
	}
	mstride := ((w + 31) / 32) * 4
	for y := 0; y < w; y++ {
		row := make([]byte, mstride)
		if y == w-1 { // bottom-up: last row is the top of the image
			row[0] = 0x80
		}
		b.Write(row)
	}
	return b.Bytes()
}

func decodePNG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("output is not a PNG: %v", err)
	}
	return img
}

func TestSanitizeReencodesAndDownscales(t *testing.T) {
	out, err := siteicons.Sanitize(pngBytes(t, 200, 100, color.NRGBA{R: 255, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	img := decodePNG(t, out)
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
		t.Fatalf("bounds %v, want 64x32", b)
	}
	if r, g, _, a := img.At(10, 10).RGBA(); r>>8 != 255 || g != 0 || a>>8 != 255 {
		t.Fatalf("colour lost: %v", img.At(10, 10))
	}
}

func TestSanitizeDropsTrailingPolyglotData(t *testing.T) {
	in := append(pngBytes(t, 16, 16, color.NRGBA{G: 255, A: 255}), []byte("<script>alert(1)</script>")...)
	out, err := siteicons.Sanitize(in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("<script")) {
		t.Fatal("trailing payload survived re-encoding")
	}
	decodePNG(t, out)
}

func TestSanitizeAcceptsGIF(t *testing.T) {
	img := image.NewPaletted(image.Rect(0, 0, 16, 16), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	out, err := siteicons.Sanitize(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	decodePNG(t, out)
}

func TestSanitizeICOPicksBestEntry(t *testing.T) {
	ico := icoWith(
		icoEntry{16, 32, pngBytes(t, 16, 16, color.NRGBA{R: 255, A: 255})},
		icoEntry{64, 32, pngBytes(t, 64, 64, color.NRGBA{B: 255, A: 255})},
		icoEntry{256, 32, pngBytes(t, 256, 256, color.NRGBA{G: 255, A: 255})},
	)
	out, err := siteicons.Sanitize(ico)
	if err != nil {
		t.Fatal(err)
	}
	img := decodePNG(t, out)
	if b := img.Bounds(); b.Dx() != 64 {
		t.Fatalf("bounds %v", b)
	}
	if _, _, bl, _ := img.At(1, 1).RGBA(); bl>>8 != 255 {
		t.Fatalf("picked the wrong entry: %v", img.At(1, 1))
	}
}

func TestSanitizeICOBitmapEntries(t *testing.T) {
	out, err := siteicons.Sanitize(icoWith(icoEntry{32, 32, dib32(32, color.NRGBA{R: 10, G: 20, B: 30, A: 255})}))
	if err != nil {
		t.Fatal(err)
	}
	img := decodePNG(t, out)
	if r, g, b, _ := img.At(5, 5).RGBA(); r>>8 != 10 || g>>8 != 20 || b>>8 != 30 {
		t.Fatalf("32bpp colour %v", img.At(5, 5))
	}
	out, err = siteicons.Sanitize(icoWith(icoEntry{16, 8, dib8(16, color.NRGBA{R: 200, A: 255})}))
	if err != nil {
		t.Fatal(err)
	}
	img = decodePNG(t, out)
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("AND mask ignored: %v", img.At(0, 0))
	}
	if r, _, _, a := img.At(5, 5).RGBA(); r>>8 != 200 || a>>8 != 255 {
		t.Fatalf("8bpp colour %v", img.At(5, 5))
	}
}

// pngHeaderOnly forges a tiny PNG whose IHDR declares huge dimensions.
func pngHeaderOnly(w, h uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte("\x89PNG\r\n\x1a\n"))
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6
	binary.Write(&b, binary.BigEndian, uint32(len(ihdr)))
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

func TestSanitizeRejectsUnsafeOrHostileInput(t *testing.T) {
	cases := map[string][]byte{
		"svg":              []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect/></svg>`),
		"svg with xml":     []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`),
		"html":             []byte("<!doctype html><html><body>hi</body></html>"),
		"empty":            {},
		"png bomb":         pngHeaderOnly(100000, 100000),
		"truncated png":    pngBytes(t, 32, 32, color.Black)[:40],
		"ico bad offset":   append([]byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0}, 0xff, 0xff, 0, 0, 0xff, 0xff, 0, 0),
		"ico zero entries": {0, 0, 1, 0, 0, 0},
		"ico huge dib":     icoWith(icoEntry{0, 32, func() []byte { d := dib32(1, color.NRGBA{}); binary.LittleEndian.PutUint32(d[4:], 5000); return d }()}),
	}
	for name, in := range cases {
		if _, err := siteicons.Sanitize(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
