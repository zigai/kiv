package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/media"
)

// 16x8 solid red AVIF.
const avifFixture = "AAAAHGZ0eXBhdmlmAAAAAG1pZjFhdmlmbWlhZgAAANZtZXRhAAAAAAAAACFoZGxyAAAAAAAAAABwaWN0" +
	"AAAAAAAAAAAAAAAAAAAAACJpbG9jAAAAAERAAAEAAQAAAAAA+gABAAAAAAAAACkAAAAjaWluZgAAAAAAAQAAABVpbmZl" +
	"AgAAAAABAABhdjAxAAAAAA5waXRtAAAAAAABAAAAVmlwcnAAAAA4aXBjbwAAAAxhdjFDgUBsAAAAABRpc3BlAAAAAAAA" +
	"ABAAAAAIAAAAEHBpeGkAAAAAAwwMDAAAABZpcG1hAAAAAAAAAAEAAQOBAgMAAAAxbWRhdBIACglYDL+1oCGg3CAyGhlH" +
	"h4YhiaaaZoAAALCr+yAywXs//Ah1sD/Y"

type icoImage struct {
	w, h, bpp int
	data      []byte
}

func buildICO(images ...icoImage) []byte {
	order := binary.LittleEndian
	out := order.AppendUint16([]byte{0, 0, 1, 0}, uint16(len(images)))
	offset := len(out) + 16*len(images)

	for _, img := range images {
		out = append(out, byte(img.w), byte(img.h), 0, 0, 1, 0)
		out = order.AppendUint16(out, uint16(img.bpp))
		out = order.AppendUint32(out, uint32(len(img.data)))
		out = order.AppendUint32(out, uint32(offset))
		offset += len(img.data)
	}

	for _, img := range images {
		out = append(out, img.data...)
	}

	return out
}

func buildDIB(w int, h int, bpp int, body []byte) []byte {
	order := binary.LittleEndian
	out := order.AppendUint32(nil, 40)
	out = order.AppendUint32(out, uint32(w))
	out = order.AppendUint32(out, uint32(2*h))
	out = order.AppendUint16(out, 1)
	out = order.AppendUint16(out, uint16(bpp))
	out = append(out, make([]byte, 24)...)

	return append(out, body...)
}

func requirePixels(t *testing.T, img image.Image, want [][]color.NRGBA) {
	t.Helper()

	if got := img.Bounds().Size(); got != image.Pt(len(want[0]), len(want)) {
		t.Fatalf("size = %v, want %dx%d", got, len(want[0]), len(want))
	}

	for y, row := range want {
		for x, px := range row {
			if got := color.NRGBAModel.Convert(img.At(x, y)); got != px {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, px)
			}
		}
	}
}

func requireAnyTool(t *testing.T, names ...string) {
	t.Helper()

	for _, name := range names {
		if _, err := exec.LookPath(name); err == nil {
			return
		}
	}

	t.Skipf("none of %v installed", names)
}

func TestLoadICOPicksLargestDeepestEntry(t *testing.T) {
	var large bytes.Buffer
	if err := png.Encode(&large, markedImage(6, 4)); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	small := buildDIB(1, 1, 32, []byte{0, 0, 255, 255, 0, 0, 0, 0})
	shallow := buildDIB(6, 4, 1, make([]byte, 8+16+16))
	path := filepath.Join(t.TempDir(), "app.ico")

	data := buildICO(
		icoImage{w: 1, h: 1, bpp: 32, data: small},
		icoImage{w: 6, h: 4, bpp: 32, data: large.Bytes()},
		icoImage{w: 6, h: 4, bpp: 1, data: shallow},
	)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write ico: %v", err)
	}

	img := requireOriented(t, path, 6, 4, image.Pt(0, 0))
	if img.Format != "ICO" {
		t.Fatalf("format = %q, want ICO", img.Format)
	}
}

func TestLoadICOBitmaps(t *testing.T) {
	red := color.NRGBA{R: 255, A: 255}
	green := color.NRGBA{G: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	tests := map[string]struct {
		bpp  int
		body []byte
		want [][]color.NRGBA
	}{
		"32-bit alpha channel": {
			bpp: 32,
			body: []byte{
				255, 0, 0, 255, 0, 0, 255, 128, // bottom row: blue, half red
				0, 0, 255, 255, 0, 255, 0, 255, // top row: red, green
				0xc0, 0, 0, 0, 0xc0, 0, 0, 0, // ignored mask
			},
			want: [][]color.NRGBA{{red, green}, {blue, {R: 255, A: 128}}},
		},
		"32-bit without alpha uses mask": {
			bpp: 32,
			body: []byte{
				255, 0, 0, 0, 0, 0, 255, 0,
				0, 0, 255, 0, 0, 255, 0, 0,
				0x40, 0, 0, 0, 0, 0, 0, 0,
			},
			want: [][]color.NRGBA{{red, green}, {blue, {R: 255}}},
		},
		"24-bit with mask": {
			bpp: 24,
			body: []byte{
				255, 0, 0, 0, 0, 255, 0, 0,
				0, 0, 255, 0, 255, 0, 0, 0,
				0, 0, 0, 0, 0x80, 0, 0, 0,
			},
			want: [][]color.NRGBA{{{R: 255}, green}, {blue, red}},
		},
		"1-bit palette": {
			bpp: 1,
			body: []byte{
				0, 0, 255, 0, 0, 255, 0, 0, // palette: red, green
				0x40, 0, 0, 0, 0x80, 0, 0, 0,
				0, 0, 0, 0, 0, 0, 0, 0,
			},
			want: [][]color.NRGBA{{green, red}, {red, green}},
		},
		"16-bit": {
			bpp: 16,
			body: []byte{
				0x1f, 0x00, 0x00, 0x7c, // blue, red
				0x00, 0x7c, 0xe0, 0x03, // red, green
				0, 0, 0, 0, 0, 0, 0, 0,
			},
			want: [][]color.NRGBA{{red, green}, {blue, red}},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			data := buildICO(
				icoImage{w: 2, h: 2, bpp: tt.bpp, data: buildDIB(2, 2, tt.bpp, tt.body)},
			)

			w, h, err := media.DimensionsBytes(t.Context(), data)
			if err != nil || w != 2 || h != 2 {
				t.Fatalf("dimensions = %dx%d, %v, want 2x2", w, h, err)
			}

			img, err := media.LoadBytes(t.Context(), "icon", data)
			if err != nil {
				t.Fatalf("load ico: %v", err)
			}

			requirePixels(t, img.SourceImage, tt.want)
		})
	}
}

func TestLoadICORejectsMalformedData(t *testing.T) {
	valid := buildICO(icoImage{w: 2, h: 2, bpp: 32, data: buildDIB(2, 2, 32, make([]byte, 24))})
	huge := buildDIB(0x7fffffff, 0x3fffffff, 32, nil)

	tests := map[string][]byte{
		"entry past end": valid[:30],
		"truncated rows": buildICO(
			icoImage{w: 2, h: 2, bpp: 32, data: buildDIB(2, 2, 32, make([]byte, 15))},
		),
		"huge bitmap": buildICO(icoImage{w: 2, h: 2, bpp: 32, data: huge}),
		"bad bit depth": buildICO(
			icoImage{w: 2, h: 2, bpp: 7, data: buildDIB(2, 2, 7, make([]byte, 64))},
		),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := media.LoadBytes(t.Context(), "icon.ico", data); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadSVGRasterizesAtSharpSize(t *testing.T) {
	requireAnyTool(t, "rsvg-convert", "magick")

	const body = `><rect width="100%" height="100%" fill="#ff0000"/></svg>`

	tests := map[string]struct {
		attrs string
		w, h  int
	}{
		"tiny explicit size":       {`width="16" height="8"`, 1024, 512},
		"view box only":            {`viewBox="0 0 10 20"`, 512, 1024},
		"large natural size":       {`width="1200px" height="300px"`, 1200, 300},
		"width with view box":      {`width="2000" viewBox="0,0,4,1"`, 2000, 500},
		"percent size":             {`width="100%" height="100%" viewBox="0 0 3 3"`, 1024, 1024},
		"physical units":           {`width="20in" height="10in"`, 1920, 960},
		"narrow stays within 1024": {`width="1" height="512"`, 2, 1024},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			data := []byte(
				`<?xml version="1.0"?><!-- c --><svg xmlns="http://www.w3.org/2000/svg" ` + tt.attrs + body,
			)

			path := filepath.Join(t.TempDir(), "icon.svg")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatalf("write svg: %v", err)
			}

			w, h, err := media.Dimensions(t.Context(), path)
			if err != nil || w != tt.w || h != tt.h {
				t.Fatalf("dimensions = %dx%d, %v, want %dx%d", w, h, err, tt.w, tt.h)
			}

			img, err := media.Load(t.Context(), path)
			if err != nil {
				t.Fatalf("load svg: %v", err)
			}

			if img.Format != "SVG" || img.Width != tt.w || img.Height != tt.h {
				t.Fatalf(
					"got %s %dx%d, want SVG %dx%d",
					img.Format,
					img.Width,
					img.Height,
					tt.w,
					tt.h,
				)
			}

			got := color.NRGBAModel.Convert(img.SourceImage.At(tt.w/2, tt.h/2))
			if got != (color.NRGBA{R: 255, A: 255}) {
				t.Fatalf("center pixel = %v, want red", got)
			}
		})
	}
}

func TestSVGWithoutDeclaredSizeHasConsistentDimensions(t *testing.T) {
	requireAnyTool(t, "rsvg-convert", "magick")

	data := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="20" height="10"/></svg>`)

	w, h, err := media.DimensionsBytes(t.Context(), data)
	if err != nil {
		t.Fatalf("dimensions: %v", err)
	}

	img, err := media.LoadBytes(t.Context(), "-", data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if img.Width != w || img.Height != h {
		t.Fatalf("loaded %dx%d but dimensions reported %dx%d", img.Width, img.Height, w, h)
	}
}

func TestLoadAVIF(t *testing.T) {
	data := decodeFixture(t, avifFixture)

	w, h, err := media.DimensionsBytes(t.Context(), data)
	if errors.Is(err, media.ErrNoConverter) {
		t.Skip("neither libavif nor magick/ffmpeg installed")
	}

	if err != nil || w != 16 || h != 8 {
		t.Fatalf("dimensions = %dx%d, %v, want 16x8", w, h, err)
	}

	const freeBoxSize = 70 << 10

	large := binary.BigEndian.AppendUint32(bytes.Clone(data), freeBoxSize)
	large = append(large, "free"...)
	large = append(large, make([]byte, freeBoxSize-8)...)

	path := filepath.Join(t.TempDir(), "large.avif")
	if err := os.WriteFile(path, large, 0o600); err != nil {
		t.Fatalf("write avif: %v", err)
	}

	w, h, err = media.Dimensions(t.Context(), path)
	if err != nil || w != 16 || h != 8 {
		t.Fatalf("large file dimensions = %dx%d, %v, want 16x8", w, h, err)
	}

	img, err := media.LoadBytes(t.Context(), "-", data)
	if err != nil {
		t.Fatalf("load avif: %v", err)
	}

	if img.Format != "AVIF" || img.Width != 16 || img.Height != 8 {
		t.Fatalf("got %s %dx%d, want AVIF 16x8", img.Format, img.Width, img.Height)
	}

	got, ok := color.NRGBAModel.Convert(img.SourceImage.At(8, 4)).(color.NRGBA)
	if !ok {
		t.Fatalf("center pixel has type %T", img.SourceImage.At(8, 4))
	}

	if got.R < 240 || got.G > 15 || got.B > 15 {
		t.Fatalf("center pixel = %v, want red", got)
	}
}

func TestCancellationStopsRunningConverter(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	fellBack := filepath.Join(dir, "fell-back")

	// The shell's child keeps the output pipe open after the shell is killed.
	scripts := map[string]string{
		"rsvg-convert": "#!/bin/sh\n: > '" + started + "'\nsleep 10\n:\n",
		"magick":       "#!/bin/sh\n: > '" + fellBack + "'\n",
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)

	go func() {
		_, err := media.LoadBytes(ctx, "icon.svg", []byte(`<svg width="4" height="4"/>`))
		done <- err
	}()

	for {
		if _, err := os.Stat(started); err == nil {
			break
		}

		select {
		case err := <-done:
			t.Fatalf("load returned before the converter started: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("load still running 5s after cancellation")
	}

	if _, err := os.Stat(fellBack); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fallback converter ran after cancellation: %v", err)
	}
}

func TestConvertedFormatsReportMissingTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	heicHeader := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
		'h', 'e', 'i', 'c', 0x00, 0x00, 0x00, 0x00,
		'm', 'i', 'f', '1', 'h', 'e', 'i', 'c',
	}

	tests := map[string][]byte{
		"icon.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>`),
		"photo.heic": heicHeader,
		"anim.webp":  decodeFixture(t, animatedWebPFixture),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := media.LoadBytes(
				t.Context(),
				name,
				data,
			); !errors.Is(
				err,
				media.ErrNoConverter,
			) {
				t.Fatalf("error = %v, want ErrNoConverter", err)
			}
		})
	}
}
