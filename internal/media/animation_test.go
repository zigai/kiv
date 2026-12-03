package media_test

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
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
