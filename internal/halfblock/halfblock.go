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
	chromaPair     = 2
	chromaQuad     = 4
)

const (
	lumaScale   = 0x10101
	chromaBias  = 128
	redFromCr   = 91881
	greenFromCb = 22554
	greenFromCr = 46802
	blueFromCb  = 116130
	fixedShift  = 16
	clampBias   = 256
	clampSize   = 1024
	redBias     = clampBias<<fixedShift - chromaBias*redFromCr
	greenBias   = clampBias<<fixedShift + chromaBias*(greenFromCb+greenFromCr)
	blueBias    = clampBias<<fixedShift - chromaBias*blueFromCb
)

var clampTable = makeClampTable()

type rgb struct{ r, g, b uint8 }

type pixel [channels]float64

type channelSums struct{ r, g, b, a uint64 }

type chroma struct{ r, g, b uint32 }

type ycbcrRow struct {
	luma       []uint8
	cb         []uint8
	cr         []uint8
	left       int
	leftChroma int
	subsample  int
}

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
	ycbcr     *image.YCbCr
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
		ycbcr:     nil,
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
	case *image.YCbCr:
		s.ycbcr = src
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

	if s.ycbcr != nil {
		s.sampleYCbCr(row, y)
	} else {
		s.samplePixels(row, y)
	}

	s.rowSource[slot] = y

	return row
}

func (s *sampler) samplePixels(row []pixel, y int) {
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
}

func (s *sampler) sampleYCbCr(row []pixel, y int) {
	src := newYCbCrRow(s.ycbcr, s.crop, s.crop.Min.Y+y)

	for col := range s.columns {
		k := &s.columns[col]
		tail := k.end - 1
		innerStart := k.start + 1
		k.blend(
			&row[col],
			src.sum(k.start, innerStart),
			src.sum(innerStart, max(tail, innerStart)),
			src.sum(tail, k.end),
		)
		row[col][alphaChannel] = maxChannel
	}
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

func newYCbCrRow(img *image.YCbCr, crop image.Rectangle, y int) ycbcrRow {
	lumaOffset := img.YOffset(crop.Min.X, y)
	chromaOffset := img.COffset(crop.Min.X, y)
	row := ycbcrRow{
		luma:       img.Y[lumaOffset : lumaOffset+crop.Dx()],
		cb:         img.Cb[chromaOffset:],
		cr:         img.Cr[chromaOffset:],
		left:       crop.Min.X,
		leftChroma: 0,
		subsample:  1,
	}

	switch img.SubsampleRatio {
	case image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420:
		row.subsample = chromaPair
	case image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410:
		row.subsample = chromaQuad
	case image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio440:
	}

	row.leftChroma = crop.Min.X / row.subsample

	return row
}

func (r *ycbcrRow) sum(from int, to int) channelSums {
	if r.subsample != chromaPair || to-from < chromaPair {
		return r.sumSingles(from, to)
	}

	// image.YCbCr truncates toward zero, so chroma pairs only start at even
	// coordinates from zero onward.
	pairs := from + max(-(r.left+from), (r.left+from)%chromaPair)
	if pairs >= to {
		return r.sumSingles(from, to)
	}

	tail := to - (to-pairs)%chromaPair
	total := r.sumPairs(pairs, tail)

	if pairs > from {
		total = total.plus(r.sumSingles(from, pairs))
	}

	if tail < to {
		total = total.plus(r.sumSingles(tail, to))
	}

	return total
}

func (r *ycbcrRow) sumPairs(from int, to int) channelSums {
	var red, green, blue uint64

	luma := r.luma[from:to]
	offset := r.chromaIndex(from)
	cb := r.cb[offset:]
	cr := r.cr[offset:][:len(cb)]

	for i := 0; i < len(cb) && len(luma) >= chromaPair; i++ {
		c := chromaOf(cb[i], cr[i])
		y0, y1 := uint32(luma[0])*lumaScale, uint32(luma[1])*lumaScale
		luma = luma[chromaPair:]
		red += clampFixed(y0+c.r) + clampFixed(y1+c.r)
		green += clampFixed(y0+c.g) + clampFixed(y1+c.g)
		blue += clampFixed(y0+c.b) + clampFixed(y1+c.b)
	}

	return channelSums{r: red, g: green, b: blue, a: 0}
}

func (r *ycbcrRow) sumSingles(from int, to int) channelSums {
	var red, green, blue uint64

	for x := from; x < to; x++ {
		i := r.chromaIndex(x)
		c := chromaOf(r.cb[i], r.cr[i])
		y := uint32(r.luma[x]) * lumaScale
		red += clampFixed(y + c.r)
		green += clampFixed(y + c.g)
		blue += clampFixed(y + c.b)
	}

	return channelSums{r: red, g: green, b: blue, a: 0}
}

func (r *ycbcrRow) chromaIndex(x int) int {
	switch r.subsample {
	case chromaPair:
		return (r.left+x)/chromaPair - r.leftChroma
	case chromaQuad:
		return (r.left+x)/chromaQuad - r.leftChroma
	default:
		return x
	}
}

func chromaOf(cb uint8, cr uint8) chroma {
	return chroma{
		r: redBias + redFromCr*uint32(cr),
		g: greenBias - greenFromCb*uint32(cb) - greenFromCr*uint32(cr),
		b: blueBias + blueFromCb*uint32(cb),
	}
}

func clampFixed(v uint32) uint64 {
	// Comparing against the bounds mispredicts on saturated and noisy images.
	return uint64(clampTable[v>>fixedShift%clampSize])
}

func makeClampTable() [clampSize]uint8 {
	var table [clampSize]uint8

	for i := range table {
		table[i] = uint8(min(max(i-clampBias, 0), maxChannel))
	}

	return table
}

func (c channelSums) plus(other channelSums) channelSums {
	return channelSums{r: c.r + other.r, g: c.g + other.g, b: c.b + other.b, a: c.a + other.a}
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
