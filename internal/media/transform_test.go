package media_test

import (
	"bytes"
	"compress/zlib"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/zigai/kiv/internal/media"
)

// numberedImage stores 1..6 in the red channel of a 3x2 image, row by row.
func numberedImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		img.SetNRGBA(i%3, i/3, color.NRGBA{R: uint8(i + 1), A: 255})
	}

	return img
}

func requireNumbers(t *testing.T, img image.Image, want [][]uint8) {
	t.Helper()

	rows := make([][]color.NRGBA, len(want))
	for y, row := range want {
		for _, n := range row {
			rows[y] = append(rows[y], color.NRGBA{R: n, A: 255})
		}
	}

	requirePixels(t, img, rows)
}

func loadPNG(t *testing.T, img image.Image) (*media.Image, []byte) {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	loaded, err := media.LoadBytes(t.Context(), "sample.png", buf.Bytes())
	if err != nil {
		t.Fatalf("load png: %v", err)
	}

	return loaded, buf.Bytes()
}

func TestApplyTransform(t *testing.T) {
	tests := map[string]struct {
		tr   media.Transform
		want [][]uint8
	}{
		"identity": {media.Transform{}, [][]uint8{{1, 2, 3}, {4, 5, 6}}},
		"90":       {media.Transform{Rotate: 90}, [][]uint8{{4, 1}, {5, 2}, {6, 3}}},
		"180":      {media.Transform{Rotate: 180}, [][]uint8{{6, 5, 4}, {3, 2, 1}}},
		"270":      {media.Transform{Rotate: 270}, [][]uint8{{3, 6}, {2, 5}, {1, 4}}},
		"flip h":   {media.Transform{FlipH: true}, [][]uint8{{3, 2, 1}, {6, 5, 4}}},
		"flip v":   {media.Transform{FlipV: true}, [][]uint8{{4, 5, 6}, {1, 2, 3}}},
		"90 then h": {
			media.Transform{Rotate: 90, FlipH: true},
			[][]uint8{{1, 4}, {2, 5}, {3, 6}},
		},
		"negative 90": {media.Transform{Rotate: -90}, [][]uint8{{3, 6}, {2, 5}, {1, 4}}},
		"full turn":   {media.Transform{Rotate: 360}, [][]uint8{{1, 2, 3}, {4, 5, 6}}},
		"270 then h v": {
			media.Transform{Rotate: 270, FlipH: true, FlipV: true},
			[][]uint8{{4, 1}, {5, 2}, {6, 3}},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			requireNumbers(t, media.ApplyTransform(numberedImage(), tt.tr), tt.want)

			w, h := tt.tr.Dimensions(3, 2)
			if w != len(tt.want[0]) || h != len(tt.want) {
				t.Fatalf("Dimensions = %dx%d, want %dx%d", w, h, len(tt.want[0]), len(tt.want))
			}
		})
	}
}

func TestApplyTransformHandlesOffsetBounds(t *testing.T) {
	sub := numberedImage().SubImage(image.Rect(1, 0, 3, 2))

	requireNumbers(
		t,
		media.ApplyTransform(sub, media.Transform{Rotate: 90}),
		[][]uint8{{5, 2}, {6, 3}},
	)
}

func TestTransformStepsActOnTheDisplayedView(t *testing.T) {
	steps := map[string]struct {
		step func(media.Transform) media.Transform
		same media.Transform
	}{
		"rotate cw":  {media.Transform.RotateCW, media.Transform{Rotate: 90}},
		"rotate ccw": {media.Transform.RotateCCW, media.Transform{Rotate: 270}},
		"flip h":     {media.Transform.ToggleFlipH, media.Transform{FlipH: true}},
		"flip v":     {media.Transform.ToggleFlipV, media.Transform{FlipV: true}},
	}

	for name, tt := range steps {
		t.Run(name, func(t *testing.T) {
			for _, rotate := range []int{0, 90, 180, 270} {
				for _, flipH := range []bool{false, true} {
					for _, flipV := range []bool{false, true} {
						start := media.Transform{Rotate: rotate, FlipH: flipH, FlipV: flipV}
						got := media.ApplyTransform(numberedImage(), tt.step(start))
						want := media.ApplyTransform(
							media.ApplyTransform(numberedImage(), start),
							tt.same,
						)

						gotImage, ok := got.(*image.NRGBA)
						if !ok {
							t.Fatalf("transformed image has type %T", got)
						}

						wantImage, ok := want.(*image.NRGBA)
						if !ok {
							t.Fatalf("expected image has type %T", want)
						}

						if !bytes.Equal(gotImage.Pix, wantImage.Pix) ||
							got.Bounds() != want.Bounds() {
							t.Fatalf("step from %+v does not match the displayed view", start)
						}
					}
				}
			}
		})
	}
}

func TestRotate180MatchesTwoClockwiseTurns(t *testing.T) {
	for _, rotate := range []int{0, 90, 180, 270} {
		for _, flipH := range []bool{false, true} {
			for _, flipV := range []bool{false, true} {
				start := media.Transform{Rotate: rotate, FlipH: flipH, FlipV: flipV}
				got := media.ApplyTransform(numberedImage(), start.Rotate180())
				want := media.ApplyTransform(numberedImage(), start.RotateCW().RotateCW())

				gotImage, ok := got.(*image.NRGBA)
				if !ok {
					t.Fatalf("transformed image has type %T", got)
				}

				wantImage, ok := want.(*image.NRGBA)
				if !ok {
					t.Fatalf("expected image has type %T", want)
				}

				if !bytes.Equal(gotImage.Pix, wantImage.Pix) || got.Bounds() != want.Bounds() {
					t.Fatalf("Rotate180 from %+v does not match two clockwise turns", start)
				}
			}
		}
	}
}

func TestRotate180OfIdentityTurnsImageUpsideDown(t *testing.T) {
	tr := media.Transform{}.Rotate180()

	if tr != (media.Transform{Rotate: 180}) {
		t.Fatalf("Rotate180 of identity = %+v, want a 180 degree turn", tr)
	}

	requireNumbers(t, media.ApplyTransform(numberedImage(), tr), [][]uint8{{6, 5, 4}, {3, 2, 1}})
}

func TestRotate180ComposesBackToStart(t *testing.T) {
	start := media.Transform{Rotate: 90, FlipH: true, FlipV: false}

	if got := start.Rotate180().Rotate180(); got != start {
		t.Fatalf("two Rotate180 calls = %+v, want %+v", got, start)
	}
}

func TestTransformLabel(t *testing.T) {
	tests := map[string]media.Transform{
		"":         {},
		"90°":      {Rotate: 90},
		"180°":     {Rotate: 180},
		"H":        {FlipH: true},
		"90° H":    {Rotate: 90, FlipH: true},
		"270° H V": {Rotate: 270, FlipH: true, FlipV: true},
	}

	for want, tr := range tests {
		if got := tr.Label(); got != want {
			t.Errorf("Label(%+v) = %q, want %q", tr, got, want)
		}

		if tr.IsIdentity() != (want == "") {
			t.Errorf("IsIdentity(%+v) = %v", tr, tr.IsIdentity())
		}
	}
}

func TestParseBackgroundRoundTrips(t *testing.T) {
	for _, bg := range []media.Background{media.BackgroundDark, media.BackgroundLight, media.BackgroundChecker} {
		got, err := media.ParseBackground(bg.String())
		if err != nil || got != bg {
			t.Errorf("ParseBackground(%q) = %v, %v", bg, got, err)
		}
	}

	if _, err := media.ParseBackground("plaid"); err == nil {
		t.Error("expected error for unknown background")
	}
}

func TestCompositeBackground(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 9, 9))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, A: 128})

	gray := func(v uint8) color.NRGBA { return color.NRGBA{R: v, G: v, B: v, A: 255} }
	tests := []struct {
		bg           media.Background
		half         color.NRGBA
		corner, next color.NRGBA // (2,0) and (8,0), in adjacent checker squares
	}{
		{media.BackgroundDark, color.NRGBA{R: 128, A: 255}, gray(0), gray(0)},
		{
			media.BackgroundLight,
			color.NRGBA{R: 248, G: 120, B: 120, A: 255},
			gray(0xf2),
			gray(0xf2),
		},
		{
			media.BackgroundChecker,
			color.NRGBA{R: 229, G: 101, B: 101, A: 255},
			gray(0xcc),
			gray(0x99),
		},
	}

	for _, tt := range tests {
		t.Run(tt.bg.String(), func(t *testing.T) {
			out := media.CompositeBackground(src, tt.bg)

			for pt, want := range map[image.Point]color.NRGBA{
				{X: 0, Y: 0}: {R: 255, A: 255},
				{X: 1, Y: 0}: tt.half,
				{X: 2, Y: 0}: tt.corner,
				{X: 8, Y: 0}: tt.next,
				{X: 8, Y: 8}: tt.corner,
			} {
				got, ok := color.NRGBAModel.Convert(out.At(pt.X, pt.Y)).(color.NRGBA)
				if !ok {
					t.Fatalf("pixel %v has type %T", pt, out.At(pt.X, pt.Y))
				}

				if absDiff(got.R, want.R) > 1 || absDiff(got.G, want.G) > 1 ||
					absDiff(got.B, want.B) > 1 || got.A != want.A {
					t.Errorf("pixel %v = %v, want %v", pt, got, want)
				}
			}
		})
	}
}

func TestCompositeBackgroundCheckerCoversEveryPixel(t *testing.T) {
	for _, size := range []image.Point{{X: 1, Y: 1}, {X: 7, Y: 9}, {X: 16, Y: 8}, {X: 17, Y: 25}} {
		out := media.CompositeBackground(
			image.NewNRGBA(image.Rectangle{Max: size}),
			media.BackgroundChecker,
		)

		for y := range size.Y {
			for x := range size.X {
				want := color.RGBA{R: 0xcc, G: 0xcc, B: 0xcc, A: 255}
				if (x/8+y/8)%2 == 1 {
					want = color.RGBA{R: 0x99, G: 0x99, B: 0x99, A: 255}
				}

				if got := out.At(x, y); got != want {
					t.Fatalf("size %v pixel (%d,%d) = %v, want %v", size, x, y, got, want)
				}
			}
		}
	}
}

func absDiff(a uint8, b uint8) uint8 {
	return max(a, b) - min(a, b)
}

func TestRenderKeepsOriginalPNGOnlyWhenNothingChanges(t *testing.T) {
	transparent := numberedImage()
	transparent.SetNRGBA(0, 0, color.NRGBA{})

	opaqueImg, opaquePNG := loadPNG(t, numberedImage())
	alphaImg, alphaPNG := loadPNG(t, transparent)

	if opaqueImg.HasAlpha || !alphaImg.HasAlpha {
		t.Fatalf("HasAlpha = %v and %v, want false and true", opaqueImg.HasAlpha, alphaImg.HasAlpha)
	}

	tests := map[string]struct {
		img      *media.Image
		original []byte
		tr       media.Transform
		bg       media.Background
		want     bool
	}{
		"opaque dark":  {opaqueImg, opaquePNG, media.Transform{}, media.BackgroundDark, true},
		"opaque light": {opaqueImg, opaquePNG, media.Transform{}, media.BackgroundLight, true},
		"alpha dark":   {alphaImg, alphaPNG, media.Transform{}, media.BackgroundDark, true},
		"alpha light":  {alphaImg, alphaPNG, media.Transform{}, media.BackgroundLight, false},
		"opaque rotated": {
			opaqueImg,
			opaquePNG,
			media.Transform{Rotate: 90},
			media.BackgroundDark,
			false,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, data, err := tt.img.Render(0, tt.tr, tt.bg)
			if err != nil {
				t.Fatalf("render: %v", err)
			}

			if got := bytes.Equal(data, tt.original); got != tt.want {
				t.Fatalf("original PNG reused = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenderTransformsAndFlattens(t *testing.T) {
	src := numberedImage()
	src.SetNRGBA(0, 0, color.NRGBA{})

	img, _ := loadPNG(t, src)

	rendered, data, err := img.Render(0, media.Transform{Rotate: 90}, media.BackgroundLight)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	light := color.NRGBA{R: 0xf2, G: 0xf2, B: 0xf2, A: 255}
	want := [][]color.NRGBA{
		{{R: 4, A: 255}, light},
		{{R: 5, A: 255}, {R: 2, A: 255}},
		{{R: 6, A: 255}, {R: 3, A: 255}},
	}
	requirePixels(t, rendered, want)
	requirePixels(t, decodePNG(t, data), want)
	requirePixels(t, img.RenderImage(0, media.Transform{Rotate: 90}, media.BackgroundLight), want)
}

func TestRenderAnimatedFramesConcurrently(t *testing.T) {
	rect := image.Rect(0, 0, 1, 1)

	img, err := media.LoadBytes(t.Context(), "anim.gif", encodeGIF(t, &gif.GIF{
		Image: []*image.Paletted{gifFrame(rect, redPx), gifFrame(rect, bluePx)},
		Delay: []int{1, 1},
	}))
	if err != nil {
		t.Fatalf("load gif: %v", err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			_, data, err := img.Render(i, media.Transform{}, media.BackgroundDark)
			if err != nil {
				t.Errorf("render frame %d: %v", i, err)

				return
			}

			frame, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Errorf("decode frame %d: %v", i, err)

				return
			}

			want := []color.NRGBA{redPx, bluePx}[i%2]
			if got := color.NRGBAModel.Convert(frame.At(0, 0)); got != want {
				t.Errorf("frame %d = %v, want %v", i, got, want)
			}
		})
	}

	wg.Wait()
}

func TestRenderEncodesStillOnceUnderConcurrentUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "photo.jpg")
	writeJPEG(t, path, 40, 30)

	img, err := media.Load(t.Context(), path)
	if err != nil {
		t.Fatalf("load jpeg: %v", err)
	}

	encoded := make([][]byte, 8)

	var wg sync.WaitGroup
	for i := range encoded {
		wg.Go(func() {
			bg := []media.Background{media.BackgroundDark, media.BackgroundLight}[i%2]

			_, data, err := img.Render(0, media.Transform{}, bg)
			if err != nil {
				t.Errorf("render: %v", err)
			}

			if _, _, err := img.Render(0, media.Transform{Rotate: 90}, bg); err != nil {
				t.Errorf("render rotated: %v", err)
			}

			encoded[i] = data
		})
	}

	wg.Wait()

	if size := decodePNG(t, encoded[0]).Bounds().Size(); size != image.Pt(40, 30) {
		t.Fatalf("png size = %v, want 40x30", size)
	}

	for _, data := range encoded {
		if &data[0] != &encoded[0][0] {
			t.Fatal("expected every caller to share one encoding")
		}
	}
}

func TestRenderKeepsTransparencyOfTranscodedStill(t *testing.T) {
	frame := gifFrame(image.Rect(0, 0, 2, 1), redPx)
	frame.Set(0, 0, clearPx)

	img, err := media.LoadBytes(t.Context(), "still.gif", encodeGIF(t, &gif.GIF{
		Image: []*image.Paletted{frame},
		Delay: []int{0},
	}))
	if err != nil {
		t.Fatalf("load gif: %v", err)
	}

	requirePixels(t, decodePNG(t, renderPNG(t, img)), [][]color.NRGBA{{clearPx, redPx}})
}

func TestRenderReusesPNGWhoseAlphaChannelIsOpaque(t *testing.T) {
	// image/png never writes an alpha channel for opaque pixels.
	var pixels bytes.Buffer

	zw := zlib.NewWriter(&pixels)
	if _, err := zw.Write([]byte{0, 10, 20, 30, 255}); err != nil {
		t.Fatalf("compress pixels: %v", err)
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("compress pixels: %v", err)
	}

	data := slices.Concat(
		[]byte("\x89PNG\r\n\x1a\n"),
		pngChunk("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0}),
		pngChunk("IDAT", pixels.Bytes()),
		pngChunk("IEND", nil),
	)

	img, err := media.LoadBytes(t.Context(), "opaque.png", data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	_, got, err := img.Render(0, media.Transform{}, media.BackgroundLight)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	if !bytes.Equal(got, data) {
		t.Fatal("expected the original PNG bytes")
	}
}

func TestRenderReportsCorruptPixelsFoundLate(t *testing.T) {
	data := slices.Concat(
		[]byte("\x89PNG\r\n\x1a\n"),
		pngChunk("IHDR", []byte{0, 0, 0, 3, 0, 0, 0, 2, 8, 2, 0, 0, 0}),
		pngChunk("IDAT", []byte("not a zlib stream")),
		pngChunk("IEND", nil),
	)

	img, err := media.LoadBytes(t.Context(), "corrupt.png", data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if _, _, err := img.Render(0, media.Transform{Rotate: 90}, media.BackgroundDark); err == nil {
		t.Fatal("expected render error")
	}

	if size := img.FrameImage(0).Bounds().Size(); size != image.Pt(1, 1) {
		t.Fatalf("frame size = %v, want 1x1 transparent fallback", size)
	}
}

func TestStaticPNGDecodesOnceUnderConcurrentUse(t *testing.T) {
	src := numberedImage()
	src.SetNRGBA(0, 0, color.NRGBA{})

	img, original := loadPNG(t, src)
	frames := make([]image.Image, 8)

	var wg sync.WaitGroup
	for i := range frames {
		wg.Go(func() {
			frames[i] = img.FrameImage(i)

			_, data, err := img.Render(0, media.Transform{}, media.BackgroundDark)
			if err != nil || !bytes.Equal(data, original) {
				t.Errorf("untransformed render changed the PNG: %v", err)
			}

			if _, _, err := img.Render(
				0,
				media.Transform{FlipH: true},
				media.BackgroundChecker,
			); err != nil {
				t.Errorf("render: %v", err)
			}
		})
	}

	wg.Wait()

	for _, frame := range frames {
		if frame != frames[0] {
			t.Fatal("expected every caller to share one decoded image")
		}
	}

	requirePixels(t, frames[0], [][]color.NRGBA{
		{{}, {R: 2, A: 255}, {R: 3, A: 255}},
		{{R: 4, A: 255}, {R: 5, A: 255}, {R: 6, A: 255}},
	})
}

func TestRenderCappedRespectsMaxDimensionAndMaxBytes(t *testing.T) {
	t.Run("tall image capped by MaxDimension even when pixels fit MaxBytes", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 100, 1000))
		img, _ := loadPNG(t, src)

		w, h, data, err := img.RenderCapped(
			0,
			media.Transform{},
			media.BackgroundDark,
			media.RenderLimits{MaxDimension: 500, MaxBytes: 100 * 1000 * 4},
		)
		if err != nil {
			t.Fatalf("RenderCapped: %v", err)
		}

		if w != 50 || h != 500 {
			t.Fatalf("got %dx%d, want 50x500", w, h)
		}

		cfg := decodePNG(t, data).Bounds().Size()
		if cfg != image.Pt(w, h) {
			t.Fatalf("encoded PNG size = %v, want %dx%d", cfg, w, h)
		}
	})

	t.Run("wide image capped by MaxDimension", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 1000, 100))
		img, _ := loadPNG(t, src)

		w, h, _, err := img.RenderCapped(
			0,
			media.Transform{},
			media.BackgroundDark,
			media.RenderLimits{MaxDimension: 400},
		)
		if err != nil {
			t.Fatalf("RenderCapped: %v", err)
		}

		if w != 400 || h != 40 {
			t.Fatalf("got %dx%d, want 400x40", w, h)
		}
	})

	t.Run("both MaxDimension and MaxBytes enforced", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 400, 1000))
		img, _ := loadPNG(t, src)
		limits := media.RenderLimits{MaxDimension: 500, MaxBytes: 100 * 200 * 4}

		w, h, data, err := img.RenderCapped(0, media.Transform{}, media.BackgroundDark, limits)
		if err != nil {
			t.Fatalf("RenderCapped: %v", err)
		}

		if w > limits.MaxDimension || h > limits.MaxDimension {
			t.Fatalf("got %dx%d, exceeds MaxDimension %d", w, h, limits.MaxDimension)
		}

		if int64(w)*int64(h)*4 > limits.MaxBytes {
			t.Fatalf("got %dx%d, exceeds MaxBytes %d", w, h, limits.MaxBytes)
		}

		if int64(len(data)) > limits.MaxBytes {
			t.Fatalf("encoded PNG %d bytes exceeds MaxBytes %d", len(data), limits.MaxBytes)
		}
	})

	t.Run("reuses original PNG when within limits", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 80, 40))
		img, orig := loadPNG(t, src)

		w, h, data, err := img.RenderCapped(
			0,
			media.Transform{},
			media.BackgroundDark,
			media.RenderLimits{MaxDimension: 100, MaxBytes: 100 * 100 * 4},
		)
		if err != nil {
			t.Fatalf("RenderCapped: %v", err)
		}

		if w != 80 || h != 40 || !bytes.Equal(data, orig) {
			t.Fatalf("expected original 80x40 PNG to be reused")
		}
	})

	t.Run("shrinks when encoded PNG exceeds MaxBytes despite pixel fit", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 40, 40))
		for i := range src.Pix {
			src.Pix[i] = byte((i*73 + i/7*19) & 0xff)
		}

		img, _ := loadPNG(t, src)

		const maxBytes int64 = 1200

		w, h, data, err := img.RenderCapped(
			0,
			media.Transform{},
			media.BackgroundDark,
			media.RenderLimits{MaxBytes: maxBytes},
		)
		if err != nil {
			t.Fatalf("RenderCapped: %v", err)
		}

		if int64(len(data)) > maxBytes {
			t.Fatalf("encoded PNG %d bytes (%dx%d) exceeds MaxBytes %d", len(data), w, h, maxBytes)
		}
	})
}

func TestRenderImageCappedDownscalesToMaxDimension(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 60, 300))
	img, _ := loadPNG(t, src)

	got := img.RenderImageCapped(
		0,
		media.Transform{},
		media.BackgroundDark,
		media.RenderLimits{MaxDimension: 150},
	)
	if size := got.Bounds().Size(); size != image.Pt(30, 150) {
		t.Fatalf("RenderImageCapped size = %v, want 30x150", size)
	}
}
