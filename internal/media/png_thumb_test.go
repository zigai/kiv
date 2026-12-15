package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"math/rand/v2"
	"testing"
)

// mixedContent fills rows with noise, gradients, and flat runs so the encoder
// picks every PNG filter type somewhere in the image.
func mixedContent(img pixelSetter, w int, h int, alpha bool) {
	rng := rand.New(rand.NewPCG(7, 9))

	for y := range h {
		for x := range w {
			var c color.NRGBA

			switch (y / 3) % 4 {
			case 0:
				c = color.NRGBA{
					R: uint8(rng.Uint32()),
					G: uint8(rng.Uint32()),
					B: uint8(rng.Uint32()),
					A: 255,
				}
			case 1:
				c = color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 255}
			case 2:
				c = color.NRGBA{R: uint8(x * y), G: uint8(x ^ y), B: 40, A: 255}
			default:
				c = color.NRGBA{R: 90, G: 90, B: uint8(y), A: 255}
			}

			if alpha {
				c.A = uint8(x*7 + y*3)
			}

			img.Set(x, y, c)
		}
	}
}

type pixelSetter interface {
	Set(x int, y int, c color.Color)
}

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func referenceThumbnail(t *testing.T, data []byte, maxDim int) *image.NRGBA {
	t.Helper()

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	b := img.Bounds()
	scale := min(1, float64(maxDim)/float64(max(b.Dx(), b.Dy())))
	dstW := max(1, int(math.Round(float64(b.Dx())*scale)))
	dstH := max(1, int(math.Round(float64(b.Dy())*scale)))

	return toNRGBA(downscale(img, isOpaque(img), dstW, dstH))
}

func pngFilters(t *testing.T, data []byte) map[byte]bool {
	t.Helper()

	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	zr, err := zlib.NewReader(idatReader(data))
	if err != nil {
		t.Fatal(err)
	}

	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}

	stride := len(raw) / cfg.Height
	seen := map[byte]bool{}

	for y := range cfg.Height {
		seen[raw[y*stride]] = true
	}

	return seen
}

func TestThumbnailPNGMatchesFullDecode(t *testing.T) {
	cases := []struct {
		name   string
		w, h   int
		maxDim int
		alpha  bool
	}{
		{"rgb wide", 517, 211, 64, false},
		{"rgba translucent", 301, 403, 50, true},
		{"rgb one batch", 97, 13, 40, false},
		{"rgba unscaled", 31, 27, 640, true},
		{"rgb single row", 300, 1, 7, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rect := image.Rect(0, 0, tc.w, tc.h)

			var img interface {
				image.Image
				pixelSetter
			}
			if tc.alpha {
				img = image.NewNRGBA(rect)
			} else {
				img = image.NewRGBA(rect)
			}

			mixedContent(img, tc.w, tc.h, tc.alpha)
			data := encodeTestPNG(t, img)

			scaled, ok, err := thumbnailPNG(t.Context(), data, tc.maxDim)
			if err != nil || !ok {
				t.Fatalf("thumbnailPNG ok=%v err=%v, want streamed", ok, err)
			}

			if scaled.width != tc.w || scaled.height != tc.h {
				t.Errorf("size = %dx%d, want %dx%d", scaled.width, scaled.height, tc.w, tc.h)
			}

			got := toNRGBA(scaled.result())
			want := referenceThumbnail(t, data, tc.maxDim)

			if got.Rect != want.Rect {
				t.Fatalf("bounds = %v, want %v", got.Rect, want.Rect)
			}

			if !bytes.Equal(got.Pix, want.Pix) {
				t.Error("pixels differ from the full decode")
			}
		})
	}
}

func TestThumbnailPNGTestImagesUseEveryFilter(t *testing.T) {
	rect := image.Rect(0, 0, 301, 403)
	rgb, rgba := image.NewRGBA(rect), image.NewNRGBA(rect)
	mixedContent(rgb, 301, 403, false)
	mixedContent(rgba, 301, 403, true)

	for name, img := range map[string]image.Image{"rgb": rgb, "rgba": rgba} {
		seen := pngFilters(t, encodeTestPNG(t, img))
		// Filter 0 leaves bytes as they are, so it needs no coverage.
		for f := byte(1); f < 5; f++ {
			if !seen[f] {
				t.Errorf("%s: filter %d unused; the comparison test does not cover it", name, f)
			}
		}
	}
}

func TestThumbnailPNGStreamsLargeMultiChunkImages(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	mixedContent(img, 1200, 900, false)
	data := encodeTestPNG(t, img)

	if bytes.Count(data, []byte(pngIDATChunk)) < 2 {
		t.Fatal("test image has one IDAT chunk; want several")
	}

	scaled, ok, err := thumbnailPNG(t.Context(), data, 128)
	if err != nil || !ok {
		t.Fatalf("thumbnailPNG ok=%v err=%v, want streamed", ok, err)
	}

	if !bytes.Equal(toNRGBA(scaled.result()).Pix, referenceThumbnail(t, data, 128).Pix) {
		t.Error("pixels differ from the full decode")
	}
}

func TestThumbnailPNGLeavesOtherLayoutsToFullDecode(t *testing.T) {
	rect := image.Rect(0, 0, 40, 30)
	deep := image.NewNRGBA64(rect)
	paletted := image.NewPaletted(rect, color.Palette{color.Black, color.White})

	for name, img := range map[string]image.Image{"16-bit": deep, "paletted": paletted} {
		_, ok, err := thumbnailPNG(t.Context(), encodeTestPNG(t, img), 16)
		if ok || err != nil {
			t.Errorf("%s: ok=%v err=%v, want left to the full decoder", name, ok, err)
		}
	}
}

func TestThumbnailRejectsCorruptPixelData(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 150))
	mixedContent(img, 200, 150, false)
	data := encodeTestPNG(t, img)

	// Flip a byte inside the first IDAT payload and fix its CRC, so only the
	// compressed stream is damaged.
	start := bytes.Index(data, []byte(pngIDATChunk))
	size := int(binary.BigEndian.Uint32(data[start-4:]))
	data[start+4+size/2] ^= 0x5a
	binary.BigEndian.PutUint32(data[start+4+size:], crc32.ChecksumIEEE(data[start:start+4+size]))

	if _, _, _, err := ThumbnailBytes(t.Context(), data, 32); err == nil {
		t.Error("ThumbnailBytes accepted corrupt pixel data")
	}
}
