package profilephoto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"testing"
)

func solid(w, h int, c color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func decodeResult(t *testing.T, r Result) image.Image {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(r.Data))
	if err != nil {
		t.Fatalf("decode normalized %s: %v", r.Ext, err)
	}
	return img
}

func TestNormalizeOpaquePNGBecomesSquareJPEG(t *testing.T) {
	// Left half red, right half blue, wider than tall: the centre crop keeps both.
	img := solid(1200, 800, color.NRGBA{200, 0, 0, 255})
	for y := 0; y < 800; y++ {
		for x := 600; x < 1200; x++ {
			img.Set(x, y, color.NRGBA{0, 0, 200, 255})
		}
	}
	r, err := Normalize(encodePNG(t, img))
	if err != nil {
		t.Fatal(err)
	}
	if r.Ext != ".jpg" || r.ContentType != "image/jpeg" || r.Side != OutputSide {
		t.Fatalf("result = %s %s %d", r.Ext, r.ContentType, r.Side)
	}
	out := decodeResult(t, r)
	if b := out.Bounds(); b.Dx() != OutputSide || b.Dy() != OutputSide {
		t.Fatalf("bounds = %v", b)
	}
	if rr, _, bb, _ := out.At(10, 256).RGBA(); rr>>8 < 150 || bb>>8 > 60 {
		t.Fatalf("left edge should stay red, got r=%d b=%d", rr>>8, bb>>8)
	}
	if rr, _, bb, _ := out.At(500, 256).RGBA(); bb>>8 < 150 || rr>>8 > 60 {
		t.Fatalf("right edge should stay blue, got r=%d b=%d", rr>>8, bb>>8)
	}
}

func TestNormalizeKeepsTransparencyAsPNG(t *testing.T) {
	img := solid(100, 100, color.NRGBA{0, 0, 0, 0})
	img.Set(50, 50, color.NRGBA{0, 255, 0, 255})
	r, err := Normalize(encodePNG(t, img))
	if err != nil {
		t.Fatal(err)
	}
	if r.Ext != ".png" || r.Side != 100 {
		t.Fatalf("result = %s %d, want .png 100 (small images are not upscaled)", r.Ext, r.Side)
	}
	if _, _, _, a := decodeResult(t, r).At(0, 0).RGBA(); a != 0 {
		t.Fatalf("corner alpha = %d, want transparent", a)
	}
}

func TestNormalizeWebP(t *testing.T) {
	for name, wantExt := range map[string]string{"opaque.webp": ".jpg", "alpha.webp": ".png"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Normalize(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Ext != wantExt || r.Side != 64 {
			t.Fatalf("%s: result = %s %d, want %s 64", name, r.Ext, r.Side, wantExt)
		}
		decodeResult(t, r)
	}
}

func TestNormalizeRejects(t *testing.T) {
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, solid(64, 64, color.Black), nil); err != nil {
		t.Fatal(err)
	}
	huge := make([]byte, MaxUploadBytes+1)
	copy(huge, encodePNG(t, solid(64, 64, color.White)))
	// A PNG header claiming 20000x20000 must be refused before any pixel decoding.
	bomb := encodePNG(t, solid(64, 64, color.White))
	binary.BigEndian.PutUint32(bomb[16:], 20000)
	binary.BigEndian.PutUint32(bomb[20:], 20000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	cases := map[string]struct {
		data []byte
		want error
	}{
		"svg":       {[]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect/></svg>`), ErrUnsupported},
		"html":      {[]byte(`<!doctype html><script>alert(1)</script>`), ErrUnsupported},
		"gif":       {gifBuf.Bytes(), ErrUnsupported},
		"too large": {huge, ErrTooLarge},
		"tiny":      {encodePNG(t, solid(8, 8, color.White)), ErrDimensions},
		"bomb":      {bomb, ErrDimensions},
		"truncated": {encodeJPEG(t, solid(64, 64, color.White))[:200], ErrInvalid},
	}
	for name, tc := range cases {
		if _, err := Normalize(tc.data); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
}

// withOrientation inserts an EXIF APP1 segment carrying orientation o after SOI.
func withOrientation(jpg []byte, o uint16, bo binary.ByteOrder) []byte {
	tiff := make([]byte, 8+2+12+4)
	if bo == binary.LittleEndian {
		copy(tiff, "II")
	} else {
		copy(tiff, "MM")
	}
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	bo.PutUint16(tiff[8:], 1)
	bo.PutUint16(tiff[10:], 0x0112)
	bo.PutUint16(tiff[12:], 3)
	bo.PutUint32(tiff[14:], 1)
	bo.PutUint16(tiff[18:], o)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	out = append(out, payload...)
	return append(out, jpg[2:]...)
}

func TestNormalizeAppliesEXIFOrientation(t *testing.T) {
	// Top half red, bottom half blue. Orientation 6 (rotate 90 clockwise) puts red
	// on the right; the stored image must be upright and carry no EXIF.
	img := solid(200, 200, color.NRGBA{220, 0, 0, 255})
	for y := 100; y < 200; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.NRGBA{0, 0, 220, 255})
		}
	}
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := withOrientation(encodeJPEG(t, img), 6, bo)
		if got := jpegOrientation(data); got != 6 {
			t.Fatalf("%v: orientation = %d", bo, got)
		}
		r, err := Normalize(data)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(r.Data, []byte("Exif")) {
			t.Fatal("normalized photo still carries EXIF")
		}
		out := decodeResult(t, r)
		if rr, _, bb, _ := out.At(190, 100).RGBA(); rr>>8 < 150 || bb>>8 > 80 {
			t.Fatalf("%v: right side should be red after rotation, r=%d b=%d", bo, rr>>8, bb>>8)
		}
		if rr, _, bb, _ := out.At(10, 100).RGBA(); bb>>8 < 150 || rr>>8 > 80 {
			t.Fatalf("%v: left side should be blue after rotation, r=%d b=%d", bo, rr>>8, bb>>8)
		}
	}
}

func TestJPEGOrientationIgnoresMalformedSegments(t *testing.T) {
	for _, b := range [][]byte{nil, {0xFF, 0xD8}, {0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, {0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I'}} {
		if got := jpegOrientation(b); got != 1 {
			t.Fatalf("jpegOrientation(%x) = %d", b, got)
		}
	}
}
