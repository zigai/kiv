package halfblock

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/zigai/kiv/internal/viewport"
)

const (
	upperHalf      = "▀"
	reset          = "\x1b[0m"
	subRows        = 2
	channels       = 4
	alphaChannel   = 3
	cachedRows     = 2
	maxChannel     = 255
	pixelCenter    = 0.5
	bytesPerCell   = 40
	invalidRowSlot = -1
)

type rgb struct{ r, g, b uint8 }

type pixel [channels]float64

type kernel struct {
	start   int
	weights []float64
}

type sampler struct {
	img       image.Image
	crop      image.Rectangle
	columns   []kernel
	strip     *image.RGBA
	rows      [cachedRows][]pixel
	rowSource [cachedRows]int
}

// Render draws the cropped region of img described by p into a canvas of size
// canvasCols x canvasRows using 24-bit ANSI upper half-block characters.
// Transparent pixels are blended over bgColor, whose alpha is ignored. Rows
// without image cells are empty, and columns left of the image are unstyled
// spaces. Parts of p outside the canvas or the image are clipped.
func Render(
	img image.Image,
	p viewport.Placement,
	canvasCols int,
	canvasRows int,
	bgColor color.RGBA,
) []string {
	if canvasCols <= 0 || canvasRows <= 0 {
		return nil
	}

	lines := make([]string, canvasRows)

	if img == nil || p.DstCols <= 0 || p.DstRows <= 0 || p.SrcW <= 0 || p.SrcH <= 0 {
		return lines
	}

	bounds := img.Bounds()
	crop := image.Rectangle{
		Min: image.Pt(max(p.SrcX, 0), max(p.SrcY, 0)),
		Max: image.Pt(min(p.SrcX+p.SrcW, bounds.Dx()), min(p.SrcY+p.SrcH, bounds.Dy())),
	}

	firstCol, endCol := visibleRange(p.DstCol, p.DstCols, canvasCols)
	firstRow, endRow := visibleRange(p.DstRow, p.DstRows, canvasRows)

	if crop.Empty() || firstCol >= endCol || firstRow >= endRow {
		return lines
	}

	columns := makeKernels(crop.Dx(), p.DstCols, firstCol, endCol)
	subpixels := makeKernels(crop.Dy(), p.DstRows*subRows, firstRow*subRows, endRow*subRows)
	s := newSampler(img, crop.Add(bounds.Min), columns)
	indent := strings.Repeat(" ", max(p.DstCol, 0))
	top := make([]rgb, len(columns))
	bottom := make([]rgb, len(columns))

	for row := firstRow; row < endRow; row++ {
		sub := (row - firstRow) * subRows
		s.sample(subpixels[sub], bgColor, top)
		s.sample(subpixels[sub+1], bgColor, bottom)
		lines[p.DstRow+row] = indent + encodeRow(top, bottom)
	}

	return lines
}

func visibleRange(offset int, size int, limit int) (int, int) {
	if offset >= limit || offset <= -size {
		return 0, 0
	}

	return max(-offset, 0), min(size, limit-offset)
}

func makeKernels(srcSize int, dstSize int, first int, end int) []kernel {
	scale := float64(srcSize) / float64(dstSize)
	kernels := make([]kernel, 0, end-first)

	for i := first; i < end; i++ {
		if scale < 1 {
			kernels = append(kernels, bilinearKernel(i, scale, srcSize))
		} else {
			kernels = append(kernels, boxKernel(i, scale, srcSize))
		}
	}

	return kernels
}

func bilinearKernel(i int, scale float64, srcSize int) kernel {
	center := (float64(i)+pixelCenter)*scale - pixelCenter
	center = min(max(center, 0), float64(srcSize-1))
	start := int(center)
	fraction := center - float64(start)

	if fraction == 0 {
		return kernel{start: start, weights: []float64{1}}
	}

	return kernel{start: start, weights: []float64{1 - fraction, fraction}}
}

func boxKernel(i int, scale float64, srcSize int) kernel {
	from := float64(i) * scale
	to := float64(i+1) * scale
	start := min(int(from), srcSize-1)
	end := max(min(int(math.Ceil(to)), srcSize), start+1)
	weights := make([]float64, end-start)
	total := 0.0

	for j := range weights {
		left := float64(start + j)
		weights[j] = max(min(to, left+1)-max(from, left), 0)
		total += weights[j]
	}

	for j := range weights {
		weights[j] /= total
	}

	return kernel{start: start, weights: weights}
}

func newSampler(img image.Image, crop image.Rectangle, columns []kernel) *sampler {
	s := &sampler{
		img:       img,
		crop:      crop,
		columns:   columns,
		strip:     image.NewRGBA(image.Rect(0, 0, crop.Dx(), 1)),
		rows:      [cachedRows][]pixel{},
		rowSource: [cachedRows]int{},
	}

	for i := range s.rows {
		s.rows[i] = make([]pixel, len(columns))
		s.rowSource[i] = invalidRowSlot
	}

	return s
}

func (s *sampler) sample(vertical kernel, bg color.RGBA, out []rgb) {
	sums := make([]pixel, len(out))

	for i, weight := range vertical.weights {
		for col, px := range s.sourceRow(vertical.start + i) {
			for c := range px {
				sums[col][c] += px[c] * weight
			}
		}
	}

	for col, px := range sums {
		uncovered := 1 - px[alphaChannel]/maxChannel
		out[col] = rgb{
			r: toChannel(px[0] + float64(bg.R)*uncovered),
			g: toChannel(px[1] + float64(bg.G)*uncovered),
			b: toChannel(px[2] + float64(bg.B)*uncovered),
		}
	}
}

func (s *sampler) sourceRow(y int) []pixel {
	// Adjacent vertical kernels share at most two source rows.
	slot := y % cachedRows
	row := s.rows[slot]

	if s.rowSource[slot] == y {
		return row
	}

	// draw.Draw has fast paths for the standard image types and premultiplies alpha.
	draw.Draw(s.strip, s.strip.Rect, s.img, s.crop.Min.Add(image.Pt(0, y)), draw.Src)

	for col, k := range s.columns {
		var sum pixel

		for i, weight := range k.weights {
			offset := (k.start + i) * channels
			src := s.strip.Pix[offset : offset+channels]

			for c := range sum {
				sum[c] += float64(src[c]) * weight
			}
		}

		row[col] = sum
	}

	s.rowSource[slot] = y

	return row
}

func toChannel(v float64) uint8 {
	return uint8(min(max(math.Round(v), 0), maxChannel))
}

func encodeRow(top []rgb, bottom []rgb) string {
	var b strings.Builder
	b.Grow(len(top) * bytesPerCell)

	for i := range top {
		if i == 0 || top[i] != top[i-1] {
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm", top[i].r, top[i].g, top[i].b)
		}

		if i == 0 || bottom[i] != bottom[i-1] {
			fmt.Fprintf(&b, "\x1b[48;2;%d;%d;%dm", bottom[i].r, bottom[i].g, bottom[i].b)
		}

		b.WriteString(upperHalf)
	}

	b.WriteString(reset)

	return b.String()
}
