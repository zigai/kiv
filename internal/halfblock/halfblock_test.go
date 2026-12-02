package halfblock_test

import (
	"image"
	"image/color"
	"image/draw"
	"math"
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
