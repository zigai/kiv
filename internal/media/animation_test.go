package media_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/media"
)

// 4x2 lossless WebP: red, green, then blue for 70, 70, and 120 ms, played 3 times.
const animatedWebPFixture = "UklGRrQAAABXRUJQVlA4WAoAAAACAAAAAwAAAQAAQU5JTQYAAAD/////AwBBTk1GKAAAAAAAAAAAAAMAAAEA" +
	"AEYAAAJWUDhMDwAAAC8DQAAABxD9j/4HIqL/AQBBTk1GKAAAAAAAAAAAAAMAAAEAAEYAAABWUDhMDwAAAC8DQAAAB9D/" +
	"iP4HIqL/AQBBTk1GKAAAAAAAAAAAAAMAAAEAAHgAAABWUDhMDwAAAC8DQAAABxDR//4HIqL/AQA="

var (
	clearPx = color.NRGBA{}
	redPx   = color.NRGBA{R: 255, A: 255}
	greenPx = color.NRGBA{G: 255, A: 255}
	bluePx  = color.NRGBA{B: 255, A: 255}
)

func encodeGIF(t *testing.T, g *gif.GIF) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode gif: %v", err)
	}

	return buf.Bytes()
}

func gifFrame(rect image.Rectangle, c color.Color) *image.Paletted {
	img := image.NewPaletted(rect, color.Palette{color.Transparent, redPx, greenPx, bluePx})
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			img.Set(x, y, c)
		}
	}

	return img
}

func TestAnimatedGIFCompositesFrames(t *testing.T) {
	full := image.Rect(0, 0, 3, 1)
	middle := image.Rect(1, 0, 2, 1)
	right := image.Rect(2, 0, 3, 1)

	tests := map[string]struct {
		firstDisposal  byte
		secondDisposal byte
		want           [3][]color.NRGBA
	}{
		"none then background": {
			gif.DisposalNone,
			gif.DisposalBackground,
			[3][]color.NRGBA{
				{redPx, redPx, redPx},
				{redPx, greenPx, redPx},
				{redPx, clearPx, bluePx},
			},
		},
		"background then none": {
			gif.DisposalBackground,
			gif.DisposalNone,
			[3][]color.NRGBA{
				{redPx, redPx, redPx},
				{clearPx, greenPx, clearPx},
				{clearPx, greenPx, bluePx},
			},
		},
		"none then previous": {
			gif.DisposalNone,
			gif.DisposalPrevious,
			[3][]color.NRGBA{
				{redPx, redPx, redPx},
				{redPx, greenPx, redPx},
				{redPx, redPx, bluePx},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			data := encodeGIF(t, &gif.GIF{
				Image: []*image.Paletted{
					gifFrame(full, redPx),
					gifFrame(middle, greenPx),
					gifFrame(right, bluePx),
				},
				Delay:    []int{5, 0, 20},
				Disposal: []byte{tt.firstDisposal, tt.secondDisposal, gif.DisposalNone},
				Config:   image.Config{Width: 3, Height: 1},
			})

			img, err := media.LoadBytes(t.Context(), "anim.gif", data)
			if err != nil {
				t.Fatalf("load gif: %v", err)
			}

			if !img.IsAnimated() || len(img.Frames) != 3 {
				t.Fatalf("animated = %v with %d frames, want 3", img.IsAnimated(), len(img.Frames))
			}

			wantDelays := []time.Duration{
				50 * time.Millisecond,
				100 * time.Millisecond,
				200 * time.Millisecond,
			}

			for i, want := range tt.want {
				requirePixels(t, img.FrameImage(i), [][]color.NRGBA{want})

				if img.Frames[i].Delay != wantDelays[i] {
					t.Fatalf("frame %d delay = %v, want %v", i, img.Frames[i].Delay, wantDelays[i])
				}
			}

			requirePixels(t, img.FrameImage(3), [][]color.NRGBA{tt.want[0]})
			requirePixels(t, img.FrameImage(-1), [][]color.NRGBA{tt.want[2]})
			requirePixels(t, decodePNG(t, renderPNG(t, img)), [][]color.NRGBA{tt.want[0]})
		})
	}
}

func TestGIFLoopCountIsTotalPlays(t *testing.T) {
	tests := map[string]struct {
		stored int
		want   int
	}{
		"forever":     {0, 0},
		"once":        {-1, 1},
		"two repeats": {2, 3},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rect := image.Rect(0, 0, 1, 1)
			data := encodeGIF(t, &gif.GIF{
				Image:     []*image.Paletted{gifFrame(rect, redPx), gifFrame(rect, bluePx)},
				Delay:     []int{1, 1},
				LoopCount: tt.stored,
			})

			img, err := media.LoadBytes(t.Context(), "anim.gif", data)
			if err != nil {
				t.Fatalf("load gif: %v", err)
			}

			if img.LoopCount != tt.want {
				t.Fatalf("loop count = %d, want %d", img.LoopCount, tt.want)
			}
		})
	}
}

func TestGIFFrameCountIsCapped(t *testing.T) {
	g := &gif.GIF{}
	for range media.MaxAnimationFrames + 5 {
		g.Image = append(g.Image, gifFrame(image.Rect(0, 0, 1, 1), redPx))
		g.Delay = append(g.Delay, 1)
	}

	img, err := media.LoadBytes(t.Context(), "anim.gif", encodeGIF(t, g))
	if err != nil {
		t.Fatalf("load gif: %v", err)
	}

	if len(img.Frames) != media.MaxAnimationFrames {
		t.Fatalf("frames = %d, want %d", len(img.Frames), media.MaxAnimationFrames)
	}
}

func TestStaticGIFFillsCanvas(t *testing.T) {
	data := encodeGIF(t, &gif.GIF{
		Image:  []*image.Paletted{gifFrame(image.Rect(1, 0, 2, 1), greenPx)},
		Delay:  []int{0},
		Config: image.Config{Width: 3, Height: 1},
	})

	img, err := media.LoadBytes(t.Context(), "still.gif", data)
	if err != nil {
		t.Fatalf("load gif: %v", err)
	}

	if img.IsAnimated() || len(img.Frames) != 0 {
		t.Fatalf("single-frame gif reported %d frames", len(img.Frames))
	}

	requirePixels(t, img.FrameImage(5), [][]color.NRGBA{{clearPx, greenPx, clearPx}})
}

func TestAnimatedWebP(t *testing.T) {
	requireAnyTool(t, "magick", "ffmpeg")

	data := decodeFixture(t, animatedWebPFixture)

	img, err := media.LoadBytes(t.Context(), "anim.webp", data)
	if err != nil {
		t.Fatalf("load webp: %v", err)
	}

	if len(img.Frames) != 3 || img.LoopCount != 3 || img.Width != 4 || img.Height != 2 {
		t.Fatalf("got %d frames, %d loops, %dx%d, want 3 frames, 3 loops, 4x2",
			len(img.Frames), img.LoopCount, img.Width, img.Height)
	}

	wantDelays := []time.Duration{
		70 * time.Millisecond,
		70 * time.Millisecond,
		120 * time.Millisecond,
	}

	for i, px := range []color.NRGBA{redPx, greenPx, bluePx} {
		row := []color.NRGBA{px, px, px, px}
		requirePixels(t, img.FrameImage(i), [][]color.NRGBA{row, row})

		if img.Frames[i].Delay != wantDelays[i] {
			t.Fatalf("frame %d delay = %v, want %v", i, img.Frames[i].Delay, wantDelays[i])
		}
	}

	w, h, thumb, err := media.ThumbnailBytes(t.Context(), data, 2)
	if err != nil || w != 4 || h != 2 {
		t.Fatalf("thumbnail = %dx%d, %v, want original 4x2", w, h, err)
	}

	requirePixels(t, decodePNG(t, thumb), [][]color.NRGBA{{redPx, redPx}})
}

func TestAnimatedAVIF(t *testing.T) {
	solid := func(px color.NRGBA) []color.NRGBA { return []color.NRGBA{px, px, px, px} }
	half := func(px color.NRGBA) []color.NRGBA { return []color.NRGBA{px, px, clearPx, clearPx} }
	pair := []time.Duration{70 * time.Millisecond, 70 * time.Millisecond}

	tests := []struct {
		file      string
		loopCount int
		hasAlpha  bool
		rows      [][]color.NRGBA
		delays    []time.Duration
	}{
		{
			// Edit list with the repeat flag and a repetition count of 2.
			file:      "anim-3-plays.avif",
			loopCount: 3,
			rows:      [][]color.NRGBA{solid(redPx), solid(greenPx), solid(bluePx)},
			delays: []time.Duration{
				70 * time.Millisecond,
				70 * time.Millisecond,
				120 * time.Millisecond,
			},
		},
		{
			// Edit list without the repeat flag.
			file:      "anim-once.avif",
			loopCount: 1,
			rows:      [][]color.NRGBA{solid(redPx), solid(greenPx)},
			delays:    pair,
		},
		{
			// No edit list.
			file:      "anim-infinite.avif",
			loopCount: 0,
			rows:      [][]color.NRGBA{solid(redPx), solid(greenPx)},
			delays:    pair,
		},
		{
			// Separate alpha sequence track.
			file:      "anim-alpha.avif",
			loopCount: 0,
			hasAlpha:  true,
			rows:      [][]color.NRGBA{half(redPx), half(greenPx)},
			delays:    pair,
		},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			path := filepath.Join("testdata", tt.file)

			img, err := media.Load(t.Context(), path)
			if errors.Is(err, media.ErrNoConverter) {
				t.Skip("neither libavif nor ffmpeg/magick installed")
			}

			if err != nil {
				t.Fatalf("load avif: %v", err)
			}

			defer img.Close()

			if len(img.Frames) != len(tt.rows) || img.LoopCount != tt.loopCount ||
				img.Width != 4 || img.Height != 2 || img.HasAlpha != tt.hasAlpha {
				t.Fatalf(
					"got %d frames, %d loops, %dx%d alpha=%v, want %d frames, %d loops, 4x2 alpha=%v",
					len(img.Frames),
					img.LoopCount,
					img.Width,
					img.Height,
					img.HasAlpha,
					len(tt.rows),
					tt.loopCount,
					tt.hasAlpha,
				)
			}

			for i, row := range tt.rows {
				requirePixels(t, img.FrameImage(i), [][]color.NRGBA{row, row})

				if img.Frames[i].Delay != tt.delays[i] {
					t.Fatalf("frame %d delay = %v, want %v", i, img.Frames[i].Delay, tt.delays[i])
				}
			}

			requirePixels(t, img.FrameImage(len(tt.rows)), [][]color.NRGBA{tt.rows[0], tt.rows[0]})
			requirePixels(
				t,
				img.FrameImage(-1),
				[][]color.NRGBA{tt.rows[len(tt.rows)-1], tt.rows[len(tt.rows)-1]},
			)

			w, h, thumb, err := media.Thumbnail(t.Context(), path, 2)
			if err != nil || w != 4 || h != 2 {
				t.Fatalf("thumbnail = %dx%d, %v, want 4x2", w, h, err)
			}

			if got := decodePNG(t, thumb).Bounds().Size(); got != image.Pt(2, 1) {
				t.Fatalf("thumbnail size = %v, want 2x1", got)
			}
		})
	}
}

func TestAnimatedAVIFStreamingAccess(t *testing.T) {
	path := filepath.Join("..", "..", "assets", "demo.avif")
	if _, err := os.Stat(path); err != nil {
		t.Skip("demo.avif not available")
	}

	img, err := media.Load(t.Context(), path)
	if errors.Is(err, media.ErrNoConverter) {
		t.Skip("neither libavif nor ffmpeg/magick installed")
	}

	if err != nil {
		t.Fatalf("load demo.avif: %v", err)
	}

	defer img.Close()

	if !img.IsAnimated() {
		t.Fatal("demo.avif should be animated")
	}

	// Exercise out-of-order and concurrent frame decoding across the stream.
	indices := []int{0, len(img.Frames) - 1, len(img.Frames) / 2, 1, 0}

	var wg sync.WaitGroup
	for _, idx := range indices {
		wg.Go(func() {
			frame := img.FrameImage(idx)
			if got := frame.Bounds().Size(); got != image.Pt(img.Width, img.Height) {
				t.Errorf("frame %d size = %v, want %dx%d", idx, got, img.Width, img.Height)
			}
		})
	}

	wg.Wait()
}

func TestGIFBudgetRejectsBeforeDecoding(t *testing.T) {
	var buf bytes.Buffer

	g := &gif.GIF{
		Config: image.Config{
			ColorModel: color.Palette(palette.Plan9),
			Width:      12000,
			Height:     12000,
		},
	}

	for range 2 {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 4000, 4000), palette.Plan9))
		g.Delay = append(g.Delay, 10)
	}

	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	if _, err := media.LoadBytes(t.Context(), "bomb.gif", buf.Bytes()); err == nil {
		t.Fatal("over-budget GIF canvas was not rejected")
	}

	runtime.ReadMemStats(&after)

	if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 {
		t.Fatalf("%d byte GIF allocated %d MiB before rejection", buf.Len(), got>>20)
	}
}
