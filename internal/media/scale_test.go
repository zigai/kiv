package media

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"
)

var testPalette = color.Palette{
	color.NRGBA{R: 200, G: 40, B: 90, A: 255},
	color.NRGBA{R: 10, G: 220, B: 130, A: 102},
}

// overlap is the length of source pixel i that destination pixel d covers.
func overlap(i int, d int, scale float64) float64 {
	from := max(float64(i), float64(d)*scale)
	to := min(float64(i+1), float64(d+1)*scale)

	return max(to-from, 0)
}

func areaAverage(src image.Image, dst image.Point, at image.Point) color.NRGBA {
	bounds := src.Bounds()
	scaleX := float64(bounds.Dx()) / float64(dst.X)
	scaleY := float64(bounds.Dy()) / float64(dst.Y)

	var r, g, b, a, area float64

	for y := int(float64(at.Y) * scaleY); y < min(int(float64(at.Y+1)*scaleY)+1, bounds.Dy()); y++ {
		for x := int(float64(at.X) * scaleX); x < min(int(float64(at.X+1)*scaleX)+1, bounds.Dx()); x++ {
			weight := overlap(x, at.X, scaleX) * overlap(y, at.Y, scaleY)

			px, ok := color.NRGBAModel.Convert(src.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			if !ok {
				panic(fmt.Sprintf("pixel (%d,%d) does not convert to NRGBA", x, y))
			}

			if ycc, ok := src.(*image.YCbCr); ok {
				c := ycc.YCbCrAt(bounds.Min.X+x, bounds.Min.Y+y)
				px.R, px.G, px.B = color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			}

			alpha := float64(px.A) * weight
			r += float64(px.R) * alpha
			g += float64(px.G) * alpha
			b += float64(px.B) * alpha
			a += alpha
			area += weight
		}
	}

	if a == 0 {
		return color.NRGBA{}
	}

	return color.NRGBA{
		R: uint8(math.Round(r / a)),
		G: uint8(math.Round(g / a)),
		B: uint8(math.Round(b / a)),
		A: uint8(math.Round(a / area)),
	}
}

func requireClose(t *testing.T, at image.Point, got color.Color, want color.NRGBA, tolerance int) {
	t.Helper()

	px, ok := color.NRGBAModel.Convert(got).(color.NRGBA)
	if !ok {
		t.Fatalf("pixel %v has type %T", at, got)
	}

	for _, pair := range [][2]uint8{{px.R, want.R}, {px.G, want.G}, {px.B, want.B}, {px.A, want.A}} {
		if diff := int(pair[0]) - int(pair[1]); diff < -tolerance || diff > tolerance {
			t.Fatalf("pixel %v = %v, want %v", at, px, want)
		}
	}
}

func noiseYCbCr(rect image.Rectangle, ratio image.YCbCrSubsampleRatio) *image.YCbCr {
	rng := rand.New(rand.NewPCG(1, 2))
	img := image.NewYCbCr(rect, ratio)

	for _, plane := range [][]uint8{img.Y, img.Cb, img.Cr} {
		for i := range plane {
			plane[i] = uint8(rng.Uint32())
		}
	}

	return img
}

func noiseNRGBA(rect image.Rectangle) *image.NRGBA {
	rng := rand.New(rand.NewPCG(3, 4))
	img := image.NewNRGBA(rect)

	for i := range img.Pix {
		img.Pix[i] = uint8(rng.Uint32())
	}

	return img
}

func noiseRGBA(rect image.Rectangle) *image.RGBA {
	img := image.NewRGBA(rect)

	for i, v := range noiseNRGBA(rect).Pix {
		img.Pix[i] = v
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}

	return img
}

func TestDownscaleThumbnailAveragesSourceArea(t *testing.T) {
	sizes := map[string]struct{ src, dst image.Point }{
		"whole blocks":   {image.Pt(24, 16), image.Pt(6, 4)},
		"odd fractional": {image.Pt(37, 23), image.Pt(11, 7)},
		"single pixel":   {image.Pt(9, 7), image.Pt(1, 1)},
		"slight shrink":  {image.Pt(21, 1), image.Pt(20, 1)},
		"wide strip":     {image.Pt(4000, 20), image.Pt(480, 2)},
		"tall strip":     {image.Pt(3, 900), image.Pt(1, 100)},
		"parallel bands": {image.Pt(701, 403), image.Pt(64, 37)},
	}
	sources := map[string]func(image.Rectangle) image.Image{
		"rgba":         func(r image.Rectangle) image.Image { return noiseRGBA(r) },
		"nrgba":        func(r image.Rectangle) image.Image { return noiseNRGBA(r) },
		"opaque nrgba": func(r image.Rectangle) image.Image { return toNRGBA(noiseRGBA(r)) },
	}

	for _, ratio := range []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
	} {
		sources[ratio.String()] = func(r image.Rectangle) image.Image { return noiseYCbCr(r, ratio) }
	}

	for sourceName, source := range sources {
		for sizeName, size := range sizes {
			t.Run(sourceName+"/"+sizeName, func(t *testing.T) {
				src := source(image.Rectangle{Max: size.src})

				got := downscaleThumbnail(src, isOpaque(src), size.dst.X, size.dst.Y)
				if got.Bounds() != (image.Rectangle{Max: size.dst}) {
					t.Fatalf("bounds = %v, want %v at the origin", got.Bounds(), size.dst)
				}

				for y := range size.dst.Y {
					for x := range size.dst.X {
						at := image.Pt(x, y)
						// Floating-point weights can land on the other side of a half.
						requireClose(t, at, got.At(x, y), areaAverage(src, size.dst, at), 1)
					}
				}
			})
		}
	}
}

func TestDownscaleThumbnailReadsOffsetBounds(t *testing.T) {
	full := image.Rect(-4, -4, 60, 50)
	crop := image.Rect(3, 5, 48, 38)

	type subImager interface {
		image.Image
		SubImage(r image.Rectangle) image.Image
	}

	for name, src := range map[string]subImager{
		"420":   noiseYCbCr(full, image.YCbCrSubsampleRatio420),
		"410":   noiseYCbCr(full, image.YCbCrSubsampleRatio410),
		"rgba":  noiseRGBA(full),
		"nrgba": noiseNRGBA(full),
	} {
		for _, view := range []image.Image{src, src.SubImage(crop)} {
			t.Run(name+" "+view.Bounds().String(), func(t *testing.T) {
				dst := image.Pt(10, 8)
				got := downscaleThumbnail(view, isOpaque(view), dst.X, dst.Y)

				for y := range dst.Y {
					for x := range dst.X {
						at := image.Pt(x, y)
						requireClose(t, at, got.At(x, y), areaAverage(view, dst, at), 1)
					}
				}
			})
		}
	}
}

func TestDownscaleThumbnailWeighsColorsByAlpha(t *testing.T) {
	red := color.NRGBA{R: 255, A: 255}
	tests := map[string]struct {
		left, right color.NRGBA
		want        color.NRGBA
	}{
		"hidden black": {red, color.NRGBA{}, color.NRGBA{R: 255, A: 128}},
		"hidden color": {red, color.NRGBA{G: 255, B: 255}, color.NRGBA{R: 255, A: 128}},
		"uniform glass": {
			color.NRGBA{R: 90, G: 30, A: 51},
			color.NRGBA{R: 90, G: 30, A: 51},
			color.NRGBA{R: 90, G: 30, A: 51},
		},
		"mixed alpha": {
			color.NRGBA{R: 200, A: 255},
			color.NRGBA{R: 100, A: 51},
			color.NRGBA{R: 183, A: 153},
		},
		"all clear": {color.NRGBA{R: 255}, color.NRGBA{B: 255}, color.NRGBA{}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			straight := image.NewNRGBA(image.Rect(0, 0, 8, 4))
			premultiplied := image.NewRGBA(straight.Rect)

			for y := range 4 {
				for x := range 8 {
					px := tt.left
					if x%2 == 1 {
						px = tt.right
					}

					straight.SetNRGBA(x, y, px)
					premultiplied.Set(x, y, px)
				}
			}

			for _, src := range []image.Image{straight, premultiplied} {
				got := downscaleThumbnail(src, isOpaque(src), 2, 1)
				for x := range 2 {
					requireClose(t, image.Pt(x, 0), got.At(x, 0), tt.want, 0)
				}
			}
		})
	}
}

func TestDownscaleThumbnailHandlesOtherImageTypes(t *testing.T) {
	rect := image.Rect(5, 3, 69, 35)
	gray := image.NewGray(rect)
	paletted := image.NewPaletted(rect, testPalette)
	deep := image.NewNRGBA64(rect)

	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			right := x >= (rect.Min.X+rect.Max.X)/2
			if right {
				gray.SetGray(x, y, color.Gray{Y: 180})
				paletted.SetColorIndex(x, y, 1)
			}

			deep.Set(x, y, paletted.At(x, y))
		}
	}

	left, ok := testPalette[0].(color.NRGBA)
	if !ok {
		t.Fatalf("palette entry 0 has type %T", testPalette[0])
	}

	right, ok := testPalette[1].(color.NRGBA)
	if !ok {
		t.Fatalf("palette entry 1 has type %T", testPalette[1])
	}

	tests := map[string]struct {
		src         image.Image
		left, right color.NRGBA
	}{
		"gray":     {gray, color.NRGBA{A: 255}, color.NRGBA{R: 180, G: 180, B: 180, A: 255}},
		"paletted": {paletted, left, right},
		"16-bit":   {deep, left, right},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := downscaleThumbnail(tt.src, isOpaque(tt.src), 8, 4)
			if got.Bounds() != image.Rect(0, 0, 8, 4) {
				t.Fatalf("bounds = %v, want 8x4 at the origin", got.Bounds())
			}

			for y := range 4 {
				requireClose(t, image.Pt(0, y), got.At(0, y), tt.left, 1)
				requireClose(t, image.Pt(7, y), got.At(7, y), tt.right, 1)
			}
		})
	}
}
