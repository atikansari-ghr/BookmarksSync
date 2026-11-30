package siteicons

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
)

// Image bounds. Only these raster formats are accepted; SVG, HTML and anything else is
// rejected so no active content is ever stored or served. Every accepted image is fully
// decoded and re-encoded as a fresh PNG of at most OutputSize pixels per side, which drops
// metadata, trailing data and polyglot payloads.
const (
	OutputSize   = 64
	maxSourceDim = 1024
	maxDIBDim    = 256
	maxICOImages = 64
)

var errFormat = errors.New("unsupported or unsafe image")

var pngSig = []byte("\x89PNG\r\n\x1a\n")

// Sanitize decodes a downloaded icon and returns a re-encoded PNG.
func Sanitize(data []byte) ([]byte, error) {
	img, err := decodeIcon(data)
	if err != nil {
		return nil, err
	}
	img = downscale(img, OutputSize)
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeIcon(data []byte) (image.Image, error) {
	switch {
	case bytes.HasPrefix(data, pngSig):
		return decodeBounded(data, png.DecodeConfig, png.Decode)
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return decodeBounded(data, gif.DecodeConfig, gif.Decode)
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return decodeBounded(data, jpeg.DecodeConfig, jpeg.Decode)
	case bytes.HasPrefix(data, []byte{0, 0, 1, 0}):
		return decodeICO(data)
	case bytes.HasPrefix(data, []byte("BM")) && len(data) > 14:
		off := binary.LittleEndian.Uint32(data[10:14])
		if off < 14 || int64(off) > int64(len(data)) {
			return nil, errFormat
		}
		return decodeDIB(data[14:], int(off)-14, false)
	}
	return nil, errFormat
}

// decodeBounded checks the declared dimensions before decoding, so a small file cannot
// make the decoder allocate a huge canvas (decompression bomb).
func decodeBounded(data []byte, cfg func(io.Reader) (image.Config, error), dec func(io.Reader) (image.Image, error)) (image.Image, error) {
	c, err := cfg(bytes.NewReader(data))
	if err != nil {
		return nil, errFormat
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > maxSourceDim || c.Height > maxSourceDim {
		return nil, errFormat
	}
	img, err := dec(bytes.NewReader(data))
	if err != nil {
		return nil, errFormat
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxSourceDim || b.Dy() > maxSourceDim {
		return nil, errFormat
	}
	return img, nil
}

// decodeICO picks the entry closest to (and not below) OutputSize, preferring more bits
// per pixel, and decodes its embedded PNG or BMP (DIB) data.
func decodeICO(data []byte) (image.Image, error) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, errFormat
	}
	n := int(binary.LittleEndian.Uint16(data[4:6]))
	if n == 0 || n > maxICOImages || len(data) < 6+16*n {
		return nil, errFormat
	}
	best, bestScore := -1, -1<<31
	for i := 0; i < n; i++ {
		e := data[6+16*i : 6+16*(i+1)]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		bpp := int(binary.LittleEndian.Uint16(e[6:8]))
		size := binary.LittleEndian.Uint32(e[8:12])
		off := binary.LittleEndian.Uint32(e[12:16])
		if size == 0 || uint64(off)+uint64(size) > uint64(len(data)) {
			continue
		}
		score := bpp
		if w >= OutputSize {
			score += 10000 - w // smallest that is big enough
		} else {
			score += w * 10 // otherwise the largest
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, errFormat
	}
	e := data[6+16*best : 6+16*(best+1)]
	size := binary.LittleEndian.Uint32(e[8:12])
	off := binary.LittleEndian.Uint32(e[12:16])
	sub := data[off : off+size]
	if bytes.HasPrefix(sub, pngSig) {
		return decodeBounded(sub, png.DecodeConfig, png.Decode)
	}
	return decodeDIB(sub, -1, true)
}

// decodeDIB decodes an uncompressed BITMAPINFOHEADER bitmap of 1, 4, 8, 24 or 32 bits per
// pixel. In an icon the height is doubled and an AND transparency mask follows the
// pixels. pixOff is the pixel data offset within dib, or -1 to compute it.
func decodeDIB(dib []byte, pixOff int, icon bool) (image.Image, error) {
	if len(dib) < 40 {
		return nil, errFormat
	}
	hdr := int(binary.LittleEndian.Uint32(dib[0:4]))
	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	h := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	bpp := int(binary.LittleEndian.Uint16(dib[14:16]))
	compression := binary.LittleEndian.Uint32(dib[16:20])
	clrUsed := int(binary.LittleEndian.Uint32(dib[32:36]))
	if hdr < 40 || hdr > len(dib) {
		return nil, errFormat
	}
	topDown := false
	if icon {
		h /= 2
	} else if h < 0 {
		h, topDown = -h, true
	}
	if w <= 0 || h <= 0 || w > maxDIBDim || h > maxDIBDim {
		return nil, errFormat
	}
	if compression != 0 && !(compression == 3 && bpp == 32) {
		return nil, errFormat
	}
	var palette []color.NRGBA
	palStart := hdr
	if compression == 3 && hdr == 40 {
		palStart += 12 // BI_BITFIELDS masks; standard BGRA order is assumed
	}
	switch bpp {
	case 1, 4, 8:
		count := 1 << bpp
		if clrUsed > 0 && clrUsed < count {
			count = clrUsed
		}
		if palStart+4*count > len(dib) {
			return nil, errFormat
		}
		for i := 0; i < count; i++ {
			p := dib[palStart+4*i:]
			palette = append(palette, color.NRGBA{R: p[2], G: p[1], B: p[0], A: 255})
		}
		palStart += 4 * count
	case 24, 32:
	default:
		return nil, errFormat
	}
	if pixOff < 0 {
		pixOff = palStart
	}
	stride := ((w*bpp + 31) / 32) * 4
	if pixOff < 0 || pixOff+stride*h > len(dib) {
		return nil, errFormat
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for y := 0; y < h; y++ {
		row := dib[pixOff+stride*y : pixOff+stride*(y+1)]
		dy := h - 1 - y
		if topDown {
			dy = y
		}
		for x := 0; x < w; x++ {
			var c color.NRGBA
			switch bpp {
			case 32:
				c = color.NRGBA{R: row[4*x+2], G: row[4*x+1], B: row[4*x], A: row[4*x+3]}
				if c.A != 0 {
					anyAlpha = true
				}
			case 24:
				c = color.NRGBA{R: row[3*x+2], G: row[3*x+1], B: row[3*x], A: 255}
			default:
				bit := x * bpp
				v := int(row[bit/8]>>(8-bpp-bit%8)) & (1<<bpp - 1)
				if v >= len(palette) {
					return nil, errFormat
				}
				c = palette[v]
			}
			img.SetNRGBA(x, dy, c)
		}
	}
	if bpp == 32 && !anyAlpha {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	maskOff := pixOff + stride*h
	maskStride := ((w + 31) / 32) * 4
	if icon && (bpp != 32 || !anyAlpha) && maskOff+maskStride*h <= len(dib) {
		for y := 0; y < h; y++ {
			row := dib[maskOff+maskStride*y:]
			for x := 0; x < w; x++ {
				if row[x/8]&(0x80>>(x%8)) != 0 {
					img.Pix[img.PixOffset(x, h-1-y)+3] = 0
				}
			}
		}
	}
	return img, nil
}

// downscale returns img unchanged when it fits in size×size, otherwise a box-filtered
// copy that keeps the aspect ratio.
func downscale(img image.Image, size int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		out := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return out
	}
	nw, nh := size, size
	if w > h {
		nh = max(1, h*size/w)
	} else if h > w {
		nw = max(1, w*size/h)
	}
	out := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0, y1 := y*h/nh, max((y+1)*h/nh, y*h/nh+1)
		for x := 0; x < nw; x++ {
			x0, x1 := x*w/nw, max((x+1)*w/nw, x*w/nw+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					c := color.NRGBA64Model.Convert(img.At(b.Min.X+sx, b.Min.Y+sy)).(color.NRGBA64)
					// premultiply so transparent pixels do not bleed colour
					r += uint64(c.R) * uint64(c.A)
					g += uint64(c.G) * uint64(c.A)
					bl += uint64(c.B) * uint64(c.A)
					a += uint64(c.A)
					n++
				}
			}
			var c color.NRGBA64
			if a > 0 {
				c = color.NRGBA64{R: uint16(r / a), G: uint16(g / a), B: uint16(bl / a), A: uint16(a / n)}
			}
			out.Set(x, y, c)
		}
	}
	return out
}
