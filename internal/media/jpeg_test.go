package media_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zigai/kiv/internal/media"
)

const maxJPEGChannelDiff = 3

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}

	return buf.Bytes()
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	return data
}

func gradientRGBA(w int, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(x * 255 / w),
				G: uint8(y * 255 / h),
				B: uint8((x + y) * 255 / (w + h)),
				A: 255,
			})
		}
	}

	return img
}

func gradientGray(w int, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: uint8((x + 2*y) * 255 / (w + 2*h))})
		}
	}

	return img
}

func requireCloseToStdJPEG(t *testing.T, got image.Image, data []byte) {
	t.Helper()

	want, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode with image/jpeg: %v", err)
	}

	requireCloseOriented(t, got, want, image.Pt)
}

func requireCloseOriented(
	t *testing.T,
	got image.Image,
	want image.Image,
	source func(x, y int) image.Point,
) {
	t.Helper()

	bounds := got.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			from := source(x, y)
			gr, gg, gb, ga := got.At(x, y).RGBA()
			wr, wg, wb, _ := want.At(from.X, from.Y).RGBA()

			if ga != 0xffff {
				t.Fatalf("pixel (%d,%d) alpha = %#x, want opaque", x, y, ga)
			}

			// Opaque pixels have equal premultiplied and straight channels.
			for _, pair := range [][2]uint32{{gr, wr}, {gg, wg}, {gb, wb}} {
				diff := max(pair[0], pair[1])>>8 - min(pair[0], pair[1])>>8
				if diff > maxJPEGChannelDiff {
					t.Fatalf("pixel (%d,%d) = %v, want %v within %d", x, y,
						got.At(x, y), want.At(from.X, from.Y), maxJPEGChannelDiff)
				}
			}
		}
	}
}

func TestLoadJPEGMatchesStandardDecoder(t *testing.T) {
	tests := map[string]struct {
		data       []byte
		colorModel string
	}{
		"ycbcr 4:4:4":         {readFixture(t, "ycbcr444.jpg"), "YCbCr"},
		"ycbcr 4:2:2":         {readFixture(t, "ycbcr422.jpg"), "YCbCr"},
		"ycbcr 4:4:0":         {readFixture(t, "ycbcr440.jpg"), "YCbCr"},
		"progressive 4:2:0":   {readFixture(t, "progressive420.jpg"), "YCbCr"},
		"rgb":                 {readFixture(t, "rgb.jpg"), "RGBA (8-bit)"},
		"cmyk":                {readFixture(t, "cmyk.jpg"), "CMYK"},
		"ycbcr 4:2:0 1x1":     {encodeJPEG(t, gradientRGBA(1, 1)), "YCbCr"},
		"ycbcr 4:2:0 small":   {encodeJPEG(t, gradientRGBA(17, 9)), "YCbCr"},
		"ycbcr 4:2:0 large":   {encodeJPEG(t, gradientRGBA(601, 515)), "YCbCr"},
		"gray small":          {encodeJPEG(t, gradientGray(17, 9)), "Gray"},
		"gray large":          {encodeJPEG(t, gradientGray(333, 257)), "Gray"},
		"trailing data after": {append(encodeJPEG(t, gradientRGBA(17, 9)), "junk"...), "YCbCr"},
		"junk before marker": {
			slices.Insert(encodeJPEG(t, gradientRGBA(17, 9)), 2, 0x00, 0x01, 0x02),
			"YCbCr",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatalf("decode config: %v", err)
			}

			img, err := media.LoadBytes(t.Context(), "photo.jpg", tt.data)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			if img.Width != cfg.Width || img.Height != cfg.Height || img.Format != "JPEG" ||
				img.HasAlpha || img.ColorModel != tt.colorModel {
				t.Fatalf(
					"got %dx%d %s %q alpha=%v, want %dx%d JPEG %q without alpha",
					img.Width, img.Height, img.Format, img.ColorModel, img.HasAlpha,
					cfg.Width, cfg.Height, tt.colorModel,
				)
			}

			requireCloseToStdJPEG(t, img.SourceImage, tt.data)
			requireCloseToStdJPEG(t, decodePNG(t, renderPNG(t, img)), tt.data)
		})
	}
}

func TestLoadJPEGAppliesEXIFRotationToColor(t *testing.T) {
	plain := readFixture(t, "ycbcr422.jpg")

	want, err := jpeg.Decode(bytes.NewReader(plain))
	if err != nil {
		t.Fatalf("decode with image/jpeg: %v", err)
	}

	img, err := media.LoadBytes(t.Context(), "photo.jpg", insertEXIF(plain, orientationEXIF(6)))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	srcW, srcH := want.Bounds().Dx(), want.Bounds().Dy()
	if img.Width != srcH || img.Height != srcW || img.HasAlpha {
		t.Fatalf("got %dx%d alpha=%v, want %dx%d without alpha", img.Width, img.Height,
			img.HasAlpha, srcH, srcW)
	}

	requireCloseOriented(t, img.SourceImage, want, func(x, y int) image.Point {
		return image.Pt(y, srcH-1-x)
	})
}

func TestLoadJPEGRejectsDamagedData(t *testing.T) {
	valid := encodeJPEG(t, gradientRGBA(64, 48))

	tests := map[string][]byte{
		"truncated scan":   valid[:len(valid)*2/3],
		"header only":      valid[:20],
		"signature only":   valid[:3],
		"corrupt segments": append(valid[:3:3], bytes.Repeat([]byte{0x00}, 64)...),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := media.LoadBytes(t.Context(), "photo.jpg", data); err == nil {
				t.Fatal("expected an error")
			}

			if _, _, _, err := media.ThumbnailBytes(t.Context(), data, 8); err == nil {
				t.Fatal("expected a thumbnail error")
			}
		})
	}

	for _, data := range [][]byte{nil, []byte("not a jpeg")} {
		if _, err := media.LoadBytes(t.Context(), "photo.jpg", data); !errors.Is(
			err,
			media.ErrUnsupported,
		) {
			t.Fatalf("LoadBytes(%q) error = %v, want ErrUnsupported", data, err)
		}
	}
}

func TestThumbnailJPEGIsOpaque(t *testing.T) {
	data := encodeJPEG(t, gradientRGBA(120, 80))

	w, h, thumb, err := media.ThumbnailBytes(t.Context(), data, 30)
	if err != nil || w != 120 || h != 80 {
		t.Fatalf("thumbnail = %dx%d, %v, want 120x80", w, h, err)
	}

	out := decodePNG(t, thumb)
	if size := out.Bounds().Size(); size != image.Pt(30, 20) {
		t.Fatalf("thumbnail size = %v, want 30x20", size)
	}

	if o, ok := out.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		t.Fatalf("thumbnail %T has transparent pixels", out)
	}
}
