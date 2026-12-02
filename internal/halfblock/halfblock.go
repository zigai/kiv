package halfblock

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"

	"github.com/zigai/kiv/internal/viewport"
)

const (
	upperHalf      = "▀"
	reset          = "\x1b[0m"
	foreground     = "\x1b[38;2;"
	background     = "\x1b[48;2;"
	decimal        = 10
	subRows        = 2
	channels       = 4
	alphaChannel   = 3
	cachedRows     = 2
	edgeSamples    = 2
	maxChannel     = 255
	pixelCenter    = 0.5
	bytesPerCell   = 41
	widen8To16     = 0x101
	narrowShift    = 8
	invalidRowSlot = -1
)

type rgb struct{ r, g, b uint8 }

type pixel [channels]float64

type channelSums struct{ r, g, b, a uint64 }

type kernel struct {
	start int
	end   int
	first float64
	inner float64
	last  float64
}

type sampler struct {
	img       image.Image
	crop      image.Rectangle
	columns   []kernel
	pix       []uint8
	stride    int
	straight  bool
	strip     *image.RGBA
	sums      []pixel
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
	indent := max(p.DstCol, 0)
	top := make([]rgb, len(columns))
	bottom := make([]rgb, len(columns))
	line := make([]byte, 0, indent+len(columns)*bytesPerCell+len(reset))

	for row := firstRow; row < endRow; row++ {
		sub := (row - firstRow) * subRows
		s.sample(&subpixels[sub], bgColor, top)
		s.sample(&subpixels[sub+1], bgColor, bottom)
		line = encodeRow(line[:0], indent, top, bottom)
		lines[p.DstRow+row] = string(line)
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
		return kernel{start: start, end: start + 1, first: 1, inner: 0, last: 0}
	}

	return kernel{
		start: start,
		end:   start + edgeSamples,
		first: 1 - fraction,
		inner: 0,
		last:  fraction,
	}
}

func boxKernel(i int, scale float64, srcSize int) kernel {
	from := float64(i) * scale
	to := float64(i+1) * scale
	start := min(int(from), srcSize-1)
	end := max(min(int(math.Ceil(to)), srcSize), start+1)

	if end-start == 1 {
		return kernel{start: start, end: end, first: 1, inner: 0, last: 0}
	}

	first := float64(start+1) - from
	last := min(to, float64(end)) - float64(end-1)
	total := first + float64(end-start-edgeSamples) + last

	return kernel{
		start: start,
		end:   end,
		first: first / total,
		inner: 1 / total,
		last:  last / total,
	}
}

func (k *kernel) weight(i int) float64 {
	switch i {
	case k.start:
		return k.first
	case k.end - 1:
		return k.last
	default:
		return k.inner
	}
}

func newSampler(img image.Image, crop image.Rectangle, columns []kernel) *sampler {
	s := &sampler{
		img:       img,
		crop:      crop,
		columns:   columns,
		pix:       nil,
		stride:    0,
		straight:  false,
		strip:     nil,
		sums:      make([]pixel, len(columns)),
		rows:      [cachedRows][]pixel{},
		rowSource: [cachedRows]int{},
	}

	switch src := img.(type) {
	case *image.RGBA:
		s.pix = src.Pix[src.PixOffset(crop.Min.X, crop.Min.Y):]
		s.stride = src.Stride
	case *image.NRGBA:
		s.pix = src.Pix[src.PixOffset(crop.Min.X, crop.Min.Y):]
		s.stride = src.Stride
		s.straight = true
	default:
		s.strip = image.NewRGBA(image.Rect(0, 0, crop.Dx(), 1))
	}

	for i := range s.rows {
		s.rows[i] = make([]pixel, len(columns))
		s.rowSource[i] = invalidRowSlot
	}

	return s
}

func (s *sampler) sample(vertical *kernel, bg color.RGBA, out []rgb) {
	clear(s.sums)

	for y := vertical.start; y < vertical.end; y++ {
		weight := vertical.weight(y)
		row := s.sourceRow(y)
		sums := s.sums[:len(row)]

		for col := range row {
			px, sum := &row[col], &sums[col]
			sum[0] += px[0] * weight
			sum[1] += px[1] * weight
			sum[2] += px[2] * weight
			sum[3] += px[3] * weight
		}
	}

	for col, px := range s.sums {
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

	pix := s.sourcePixels(y)

	for col := range s.columns {
		k := &s.columns[col]
		span := pix[k.start*channels : k.end*channels]
		tail := len(span) - channels
		first, inner, last := span[:channels], span[channels:max(tail, channels)], span[tail:]

		if s.straight {
			k.blend(&row[col], sumStraight(first), sumStraight(inner), sumStraight(last))
		} else {
			k.blend(
				&row[col],
				sumPremultiplied(first),
				sumPremultiplied(inner),
				sumPremultiplied(last),
			)
		}
	}

	s.rowSource[slot] = y

	return row
}

func (s *sampler) sourcePixels(y int) []uint8 {
	if s.strip == nil {
		offset := y * s.stride

		return s.pix[offset : offset+s.crop.Dx()*channels]
	}

	// draw.Draw has fast paths for the standard image types and premultiplies alpha.
	draw.Draw(s.strip, s.strip.Rect, s.img, s.crop.Min.Add(image.Pt(0, y)), draw.Src)

	return s.strip.Pix
}

func (k *kernel) blend(out *pixel, first channelSums, inner channelSums, last channelSums) {
	out[0] = float64(first.r)*k.first + float64(inner.r)*k.inner + float64(last.r)*k.last
	out[1] = float64(first.g)*k.first + float64(inner.g)*k.inner + float64(last.g)*k.last
	out[2] = float64(first.b)*k.first + float64(inner.b)*k.inner + float64(last.b)*k.last
	out[3] = float64(first.a)*k.first + float64(inner.a)*k.inner + float64(last.a)*k.last
}

func sumPremultiplied(pix []uint8) channelSums {
	var r, g, b, a uint64

	for i := 0; i <= len(pix)-channels; i += channels {
		px := pix[i : i+channels : i+channels]
		r += uint64(px[0])
		g += uint64(px[1])
		b += uint64(px[2])
		a += uint64(px[3])
	}

	return channelSums{r: r, g: g, b: b, a: a}
}

func sumStraight(pix []uint8) channelSums {
	var r, g, b, a uint64

	for i := 0; i <= len(pix)-channels; i += channels {
		px := pix[i : i+channels : i+channels]
		alpha := uint64(px[3])
		a += alpha

		if alpha == maxChannel {
			r += uint64(px[0])
			g += uint64(px[1])
			b += uint64(px[2])

			continue
		}

		// Truncating to 8 bits matches the premultiplication draw.Draw does for other image types.
		alpha *= widen8To16
		r += uint64(px[0]) * alpha / maxChannel >> narrowShift
		g += uint64(px[1]) * alpha / maxChannel >> narrowShift
		b += uint64(px[2]) * alpha / maxChannel >> narrowShift
	}

	return channelSums{r: r, g: g, b: b, a: a}
}

func toChannel(v float64) uint8 {
	return uint8(min(max(math.Round(v), 0), maxChannel))
}

func encodeRow(line []byte, indent int, top []rgb, bottom []rgb) []byte {
	for range indent {
		line = append(line, ' ')
	}

	for i := range top {
		if i == 0 || top[i] != top[i-1] {
			line = appendColor(line, foreground, top[i])
		}

		if i == 0 || bottom[i] != bottom[i-1] {
			line = appendColor(line, background, bottom[i])
		}

		line = append(line, upperHalf...)
	}

	return append(line, reset...)
}

func appendColor(line []byte, prefix string, c rgb) []byte {
	line = append(line, prefix...)
	line = strconv.AppendUint(line, uint64(c.r), decimal)
	line = append(line, ';')
	line = strconv.AppendUint(line, uint64(c.g), decimal)
	line = append(line, ';')
	line = strconv.AppendUint(line, uint64(c.b), decimal)

	return append(line, 'm')
}
