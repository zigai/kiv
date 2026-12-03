package halfblock_test

import (
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"math"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/zigai/kiv/internal/halfblock"
	"github.com/zigai/kiv/internal/viewport"
)

var (
	red   = color.RGBA{R: 255, A: 255}
	green = color.RGBA{G: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{R: 255, G: 255, B: 255, A: 255}
	black = color.RGBA{A: 255}
)

func fill(img draw.Image, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func quadrants(origin image.Point) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8).Add(origin))
	fill(img, image.Rect(0, 0, 4, 4).Add(origin), red)
	fill(img, image.Rect(4, 0, 8, 4).Add(origin), green)
	fill(img, image.Rect(0, 4, 4, 8).Add(origin), blue)
	fill(img, image.Rect(4, 4, 8, 8).Add(origin), white)

	return img
}

func assertLines(t *testing.T, got []string, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("got %d lines, want %d", len(got), len(want))
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRenderVerticalSplitEmitsColorsOnce(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 6, 8))
	fill(img, image.Rect(0, 0, 6, 4), red)
	fill(img, image.Rect(0, 4, 6, 8), blue)

	got := halfblock.Render(
		img,
		viewport.Placement{DstCols: 3, DstRows: 1, SrcW: 6, SrcH: 8},
		3,
		1,
		black,
	)

	assertLines(t, got, []string{"\x1b[38;2;255;0;0m\x1b[48;2;0;0;255m▀▀▀\x1b[0m"})
}

func TestRenderEmitsOnlyTheChangedColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	fill(img, img.Rect, red)
	img.Set(1, 1, blue)

	got := halfblock.Render(
		img,
		viewport.Placement{DstCols: 2, DstRows: 1, SrcW: 2, SrcH: 2},
		2,
		1,
		black,
	)

	assertLines(t, got, []string{"\x1b[38;2;255;0;0m\x1b[48;2;255;0;0m▀\x1b[48;2;0;0;255m▀\x1b[0m"})
}

func TestRenderSourceCrop(t *testing.T) {
	p := viewport.Placement{DstCols: 6, DstRows: 4, SrcX: 4, SrcY: 0, SrcW: 4, SrcH: 4}
	line := "\x1b[38;2;0;255;0m\x1b[48;2;0;255;0m▀▀▀▀▀▀\x1b[0m"

	for _, origin := range []image.Point{{}, {X: 10, Y: -5}} {
		got := halfblock.Render(quadrants(origin), p, 6, 4, black)
		assertLines(t, got, []string{line, line, line, line})
	}
}

func TestRenderCentersWithinCanvas(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	fill(img, img.Rect, red)

	p := viewport.Placement{DstCol: 3, DstRow: 2, DstCols: 2, DstRows: 1, SrcW: 4, SrcH: 4}
	got := halfblock.Render(img, p, 8, 5, blue)

	assertLines(
		t,
		got,
		[]string{"", "", "   \x1b[38;2;255;0;0m\x1b[48;2;255;0;0m▀▀\x1b[0m", "", ""},
	)
}

func TestRenderAveragesWhenDownscaling(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))

	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, []color.RGBA{black, white}[(x+y)%2])
		}
	}

	got := halfblock.Render(
		img,
		viewport.Placement{DstCols: 2, DstRows: 1, SrcW: 16, SrcH: 16},
		2,
		1,
		red,
	)

	assertLines(t, got, []string{"\x1b[38;2;128;128;128m\x1b[48;2;128;128;128m▀▀\x1b[0m"})
}

func TestRenderInterpolatesWhenUpscaling(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, black)
	img.Set(1, 0, color.RGBA{R: 200, A: 255})

	got := halfblock.Render(
		img,
		viewport.Placement{DstCols: 4, DstRows: 1, SrcW: 2, SrcH: 1},
		4,
		1,
		black,
	)

	var want strings.Builder
	for _, r := range []string{"0", "50", "150", "200"} {
		want.WriteString("\x1b[38;2;" + r + ";0;0m\x1b[48;2;" + r + ";0;0m▀")
	}

	assertLines(t, got, []string{want.String() + "\x1b[0m"})
}

func TestRenderBlendsAlphaOverBackground(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 2))
	img.Set(0, 0, color.NRGBA{R: 255, A: 51})

	got := halfblock.Render(
		img,
		viewport.Placement{DstCols: 1, DstRows: 1, SrcW: 1, SrcH: 2},
		1,
		1,
		blue,
	)

	assertLines(t, got, []string{"\x1b[38;2;51;0;204m\x1b[48;2;0;0;255m▀\x1b[0m"})
}

func TestRenderClipsToCanvas(t *testing.T) {
	p := viewport.Placement{DstCol: -2, DstRow: -1, DstCols: 4, DstRows: 2, SrcW: 8, SrcH: 8}
	got := halfblock.Render(quadrants(image.Point{}), p, 10, 2, black)

	assertLines(t, got, []string{"\x1b[38;2;255;255;255m\x1b[48;2;255;255;255m▀▀\x1b[0m", ""})

	p = viewport.Placement{DstCol: 1, DstRow: 1, DstCols: 4, DstRows: 2, SrcW: 8, SrcH: 8}
	got = halfblock.Render(quadrants(image.Point{}), p, 3, 2, black)

	assertLines(t, got, []string{"", " \x1b[38;2;255;0;0m\x1b[48;2;255;0;0m▀▀\x1b[0m"})
}

func TestRenderDegenerateInputs(t *testing.T) {
	img := quadrants(image.Point{})
	full := viewport.Placement{DstCols: 4, DstRows: 2, SrcW: 8, SrcH: 8}

	with := func(change func(*viewport.Placement)) viewport.Placement {
		p := full
		change(&p)

		return p
	}

	tests := []struct {
		name       string
		img        image.Image
		p          viewport.Placement
		cols, rows int
	}{
		{"nil image", nil, full, 4, 2},
		{"empty image", image.NewRGBA(image.Rectangle{}), full, 4, 2},
		{"zero columns", img, full, 0, 2},
		{"zero rows", img, full, 4, 0},
		{"negative canvas", img, full, -1, -1},
		{"zero placement", img, viewport.Placement{}, 4, 2},
		{"column past canvas", img, with(func(p *viewport.Placement) { p.DstCol = 4 }), 4, 2},
		{"row past canvas", img, with(func(p *viewport.Placement) { p.DstRow = 2 }), 4, 2},
		{
			"column before canvas",
			img,
			with(func(p *viewport.Placement) { p.DstCol = math.MinInt }),
			4,
			2,
		},
		{"row before canvas", img, with(func(p *viewport.Placement) { p.DstRow = -2 }), 4, 2},
		{"source past image", img, with(func(p *viewport.Placement) { p.SrcX = 8 }), 4, 2},
		{"source before image", img, with(func(p *viewport.Placement) { p.SrcY = -8 }), 4, 2},
		{"source overflow", img, with(func(p *viewport.Placement) { p.SrcX = math.MaxInt }), 4, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := halfblock.Render(tt.img, tt.p, tt.cols, tt.rows, black)

			if len(got) != max(tt.rows, 0) && tt.cols > 0 {
				t.Fatalf("got %d lines, want %d", len(got), max(tt.rows, 0))
			}

			if joined := strings.Join(got, ""); joined != "" {
				t.Fatalf("expected no cells, got %q", joined)
			}
		})
	}
}

var cellToken = regexp.MustCompile("\x1b\\[([34])8;2;(\\d+);(\\d+);(\\d+)m|▀")

// decodeSubpixels returns the two subpixel rows of an encoded line.
func decodeSubpixels(t *testing.T, line string) [2][][3]float64 {
	t.Helper()

	var (
		rows    [2][][3]float64
		current [2][3]float64
	)

	for _, match := range cellToken.FindAllStringSubmatch(line, -1) {
		if match[0] == "▀" {
			rows[0] = append(rows[0], current[0])
			rows[1] = append(rows[1], current[1])

			continue
		}

		half := strings.Index("34", match[1])

		for c := range 3 {
			value, err := strconv.ParseUint(match[2+c], 10, 8)
			if err != nil {
				t.Fatalf("channel in %q: %v", match[0], err)
			}

			current[half][c] = float64(value)
		}
	}

	return rows
}

// referenceWeight is the share of source sample j in destination sample i:
// linear interpolation when enlarging, covered area when shrinking.
func referenceWeight(i int, j int, src int, dst int) float64 {
	scale := float64(src) / float64(dst)
	if scale < 1 {
		center := min(max((float64(i)+0.5)*scale-0.5, 0), float64(src-1))

		return max(1-math.Abs(center-float64(j)), 0)
	}

	covered := min(float64(i+1)*scale, float64(j+1)) - max(float64(i)*scale, float64(j))

	return max(covered, 0) / scale
}

func referenceColor(
	img image.Image,
	crop image.Rectangle,
	p viewport.Placement,
	col int,
	sub int,
	bg color.RGBA,
) [3]float64 {
	var sum [4]float64

	for y := range crop.Dy() {
		for x := range crop.Dx() {
			weight := referenceWeight(col, x, crop.Dx(), p.DstCols) *
				referenceWeight(sub, y, crop.Dy(), p.DstRows*2)
			if weight == 0 {
				continue
			}

			r, g, b, a := img.At(crop.Min.X+x, crop.Min.Y+y).RGBA()

			for c, v := range [4]uint32{r, g, b, a} {
				sum[c] += float64(v>>8) * weight
			}
		}
	}

	uncovered := 1 - sum[3]/255

	return [3]float64{
		sum[0] + float64(bg.R)*uncovered,
		sum[1] + float64(bg.G)*uncovered,
		sum[2] + float64(bg.B)*uncovered,
	}
}

var subsampleRatios = []image.YCbCrSubsampleRatio{
	image.YCbCrSubsampleRatio444,
	image.YCbCrSubsampleRatio422,
	image.YCbCrSubsampleRatio420,
	image.YCbCrSubsampleRatio440,
	image.YCbCrSubsampleRatio411,
	image.YCbCrSubsampleRatio410,
}

func noiseYCbCr(
	random *rand.ChaCha8,
	bounds image.Rectangle,
	ratio image.YCbCrSubsampleRatio,
) *image.YCbCr {
	img := image.NewYCbCr(bounds, ratio)

	for _, plane := range [][]uint8{img.Y, img.Cb, img.Cr} {
		_, _ = random.Read(plane)
	}

	return img
}

func noiseImages() map[string]image.Image {
	random := rand.New(rand.NewPCG(1, 2))
	bounds := image.Rect(-3, 5, 37, 45)
	noise := func(pix []uint8) {
		for i := range pix {
			pix[i] = uint8(random.Uint32())
		}
	}

	translucent := image.NewNRGBA(bounds)
	noise(translucent.Pix)

	opaque := image.NewNRGBA(bounds)
	noise(opaque.Pix)

	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 255
	}

	premultiplied := image.NewRGBA(bounds)
	draw.Draw(premultiplied, bounds, translucent, bounds.Min, draw.Src)

	paletted := image.NewPaletted(bounds, palette.WebSafe)
	for i := range paletted.Pix {
		paletted.Pix[i] = uint8(random.IntN(len(palette.WebSafe)))
	}

	inner := bounds.Inset(2)

	images := map[string]image.Image{
		"RGBA":              premultiplied.SubImage(inner),
		"opaque NRGBA":      opaque.SubImage(inner),
		"translucent NRGBA": translucent.SubImage(inner),
		"Paletted":          paletted.SubImage(inner),
	}

	planes := rand.NewChaCha8([32]byte{})
	for _, ratio := range subsampleRatios {
		images[ratio.String()] = noiseYCbCr(planes, bounds, ratio).SubImage(inner)
	}

	return images
}

func TestRenderYCbCrMatchesConvertedRGBA(t *testing.T) {
	random := rand.NewChaCha8([32]byte{})
	tests := []struct {
		name   string
		bounds image.Rectangle
		crop   image.Rectangle
		cols   int
		rows   int
	}{
		{"odd size shrunk", image.Rect(0, 0, 131, 77), image.Rect(0, 0, 131, 77), 17, 5},
		{"odd size unscaled", image.Rect(0, 0, 37, 22), image.Rect(0, 0, 37, 22), 37, 11},
		{"even origin", image.Rect(4, 2, 140, 90), image.Rect(8, 6, 121, 83), 19, 7},
		{"odd origin", image.Rect(3, 5, 140, 90), image.Rect(7, 9, 128, 84), 19, 7},
		{"across zero", image.Rect(-71, -43, 64, 40), image.Rect(-66, -39, 59, 34), 13, 5},
		{"enlarged", image.Rect(0, 0, 16, 16), image.Rect(0, 0, 16, 16), 80, 40},
		{"enlarged odd crop", image.Rect(-9, -7, 22, 20), image.Rect(-5, -3, 12, 10), 80, 40},
		{"4K strip", image.Rect(0, 0, 3840, 216), image.Rect(0, 0, 3840, 216), 120, 4},
	}

	for _, tt := range tests {
		for _, ratio := range subsampleRatios {
			t.Run(tt.name+"/"+ratio.String(), func(t *testing.T) {
				src := noiseYCbCr(random, tt.bounds, ratio).SubImage(tt.crop)
				converted := image.NewRGBA(tt.crop)
				draw.Draw(converted, tt.crop, src, tt.crop.Min, draw.Src)

				p := viewport.Placement{
					DstCols: tt.cols,
					DstRows: tt.rows,
					SrcW:    tt.crop.Dx(),
					SrcH:    tt.crop.Dy(),
				}
				want := halfblock.Render(converted, p, tt.cols, tt.rows, black)
				assertLines(t, halfblock.Render(src, p, tt.cols, tt.rows, black), want)
			})
		}
	}
}

func TestRenderMatchesReferenceResampling(t *testing.T) {
	const (
		canvasCols = 50
		canvasRows = 30
		// Exact halves may round either way.
		tolerance = 0.5 + 1e-9
	)

	placements := map[string]viewport.Placement{
		"one pixel span":    {DstCols: 36, DstRows: 18, SrcW: 36, SrcH: 36},
		"two pixel span":    {DstCols: 18, DstRows: 9, SrcW: 36, SrcH: 36},
		"integer span":      {DstCols: 12, DstRows: 6, SrcW: 36, SrcH: 36},
		"fractional span":   {DstCols: 7, DstRows: 5, SrcW: 36, SrcH: 36},
		"barely shrunk":     {DstCols: 31, DstRows: 17, SrcW: 36, SrcH: 36},
		"wide span":         {DstCols: 1, DstRows: 1, SrcW: 36, SrcH: 36},
		"enlarged":          {DstCols: 41, DstRows: 23, SrcX: 4, SrcY: 6, SrcW: 13, SrcH: 9},
		"enlarged one axis": {DstCols: 45, DstRows: 4, SrcW: 36, SrcH: 36},
		"cropped": {
			DstCol:  3,
			DstRow:  2,
			DstCols: 5,
			DstRows: 3,
			SrcX:    7,
			SrcY:    9,
			SrcW:    23,
			SrcH:    17,
		},
		"clipped at start": {DstCol: -3, DstRow: -2, DstCols: 11, DstRows: 7, SrcW: 36, SrcH: 36},
		"clipped at end":   {DstCol: 45, DstRow: 27, DstCols: 11, DstRows: 7, SrcW: 36, SrcH: 36},
	}
	bg := color.RGBA{R: 40, G: 90, B: 200, A: 255}

	for imageName, img := range noiseImages() {
		for placementName, p := range placements {
			t.Run(imageName+"/"+placementName, func(t *testing.T) {
				lines := halfblock.Render(img, p, canvasCols, canvasRows, bg)
				crop := image.Rect(p.SrcX, p.SrcY, p.SrcX+p.SrcW, p.SrcY+p.SrcH).
					Add(img.Bounds().Min)
				firstCol := max(-p.DstCol, 0)
				wantCols := min(p.DstCols, canvasCols-p.DstCol) - firstCol

				for row := max(-p.DstRow, 0); row < min(p.DstRows, canvasRows-p.DstRow); row++ {
					for half, cells := range decodeSubpixels(t, lines[p.DstRow+row]) {
						if len(cells) != wantCols {
							t.Fatalf("row %d has %d cells, want %d", row, len(cells), wantCols)
						}

						for i, got := range cells {
							want := referenceColor(img, crop, p, firstCol+i, row*2+half, bg)
							for c := range want {
								if math.Abs(got[c]-want[c]) > tolerance {
									t.Fatalf(
										"row %d half %d cell %d = %v, want %v",
										row,
										half,
										i,
										got,
										want,
									)
								}
							}
						}
					}
				}
			})
		}
	}
}
