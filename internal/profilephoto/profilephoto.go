// Package profilephoto validates and normalizes administrator-uploaded profile
// photos. Uploads are PNG, JPEG or WebP; anything else (SVG, HTML, GIF, ...) is
// refused. Dimensions are checked from the header before the pixels are decoded,
// the image is decoded, cropped to a square, scaled and re-encoded, so no
// metadata (EXIF, ICC, text chunks) from the upload survives.
package profilephoto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	// MaxUploadBytes is the largest accepted upload.
	MaxUploadBytes = 2 << 20
	// MaxSide and MaxPixels bound decoding memory (16 MP is about 64 MiB of RGBA).
	MaxSide   = 8192
	MaxPixels = 4096 * 4096
	// MinSide refuses images too small to be a recognizable photo.
	MinSide = 32
	// OutputSide is the stored edge length; smaller squares are kept at their size.
	OutputSide = 512
)

var (
	ErrTooLarge    = errors.New("profile photo exceeds 2 MiB")
	ErrUnsupported = errors.New("only PNG, JPEG and WebP images are supported")
	ErrDimensions  = errors.New("profile photo dimensions are out of range")
	ErrInvalid     = errors.New("profile photo could not be decoded")
)

// Result is a normalized photo ready to store.
type Result struct {
	Data        []byte
	Ext         string // ".png" or ".jpg"
	ContentType string
	Side        int
}

// Normalize decodes data, honours JPEG EXIF orientation, crops the centre square,
// scales it to at most OutputSide and re-encodes it. Images with transparency are
// stored as PNG; opaque images as JPEG.
func Normalize(data []byte) (Result, error) {
	if len(data) > MaxUploadBytes {
		return Result{}, ErrTooLarge
	}
	var decodeConfig func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	orientation := 1
	switch http.DetectContentType(data) {
	case "image/png":
		decodeConfig = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case "image/jpeg":
		decodeConfig = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
		orientation = jpegOrientation(data)
	case "image/webp":
		decodeConfig = func(b []byte) (image.Config, error) { return webp.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }
	default:
		return Result{}, ErrUnsupported
	}
	cfg, err := decodeConfig(data)
	if err != nil {
		return Result{}, ErrInvalid
	}
	if cfg.Width < MinSide || cfg.Height < MinSide || cfg.Width > MaxSide || cfg.Height > MaxSide || cfg.Width*cfg.Height > MaxPixels {
		return Result{}, ErrDimensions
	}
	src, err := decode(data)
	if err != nil {
		return Result{}, ErrInvalid
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := min(w, h)
	crop := image.Rect(b.Min.X+(w-side)/2, b.Min.Y+(h-side)/2, 0, 0)
	crop.Max = crop.Min.Add(image.Pt(side, side))
	outSide := min(side, OutputSide)
	dst := image.NewNRGBA(image.Rect(0, 0, outSide, outSide))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	if orientation > 1 {
		dst = orient(dst, orientation)
	}
	var buf bytes.Buffer
	if dst.Opaque() {
		if err := jpeg.Encode(&buf, flatten(dst), &jpeg.Options{Quality: 90}); err != nil {
			return Result{}, err
		}
		return Result{Data: buf.Bytes(), Ext: ".jpg", ContentType: "image/jpeg", Side: outSide}, nil
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, dst); err != nil {
		return Result{}, err
	}
	return Result{Data: buf.Bytes(), Ext: ".png", ContentType: "image/png", Side: outSide}, nil
}

// flatten drops the (fully opaque) alpha channel so the JPEG encoder takes its
// fast RGBA path without premultiplication surprises.
func flatten(src *image.NRGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
	return dst
}

// orient applies an EXIF orientation (2-8) to a square image.
func orient(src *image.NRGBA, o int) *image.NRGBA {
	n := src.Bounds().Dx()
	dst := image.NewNRGBA(src.Bounds())
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var sx, sy int
			switch o {
			case 2: // mirror horizontal
				sx, sy = n-1-x, y
			case 3: // rotate 180
				sx, sy = n-1-x, n-1-y
			case 4: // mirror vertical
				sx, sy = x, n-1-y
			case 5: // transpose
				sx, sy = y, x
			case 6: // rotate 90 clockwise
				sx, sy = y, n-1-x
			case 7: // transverse
				sx, sy = n-1-y, n-1-x
			case 8: // rotate 90 counter-clockwise
				sx, sy = n-1-y, x
			default:
				return src
			}
			dst.SetNRGBA(x, y, src.NRGBAAt(sx, sy))
		}
	}
	return dst
}

// jpegOrientation returns the EXIF orientation tag (1-8) of a JPEG, or 1 when it is
// absent or malformed. Only the APP1 segments before the image data are read.
func jpegOrientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xFF {
			return 1
		}
		marker := b[i+1]
		if marker == 0xDA || marker == 0xD9 { // start of scan / end of image
			return 1
		}
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		if size < 2 || i+2+size > len(b) {
			return 1
		}
		seg := b[i+4 : i+2+size]
		if marker == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			if o := tiffOrientation(seg[6:]); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
		i += 2 + size
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(t[2:]) != 42 {
		return 1
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 1
	}
	count := int(bo.Uint16(t[off:]))
	for k := 0; k < count; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // Orientation, SHORT
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 1
}
