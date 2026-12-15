package media

import (
	"image"
	"runtime"
	"sync"

	"golang.org/x/image/draw"
)

const (
	maxBands          = 4
	minParallelPixels = 512 * 512

	// Fixed-point factors of [color.YCbCrToRGB].
	lumaFactor    = 0x10101
	crToRed       = 91881
	cbToGreen     = 22554
	crToGreen     = 46802
	cbToBlue      = 116130
	chromaCenter  = 128
	fixedShift    = 16
	fixedOverflow = 0xff000000
	fixedSignBit  = 31
)

type box struct {
	start     int
	end       int
	full      int64 // weight of a source pixel entirely inside the box
	trimStart int64 // weight of the part of the first pixel outside the box
	trimEnd   int64 // weight of the part of the last pixel outside the box
}

type colorSums [rgbaPixelSize]int64 // alpha-weighted red, green, and blue, then alpha

type boxScaler struct {
	columns []box
	rows    []box
	readRow func(y int, strip []uint8) []uint8
	sum     func(pix []uint8) colorSums
}

func downscale(src image.Image, opaqueSrc bool, dstW int, dstH int) image.Image {
	bounds := src.Bounds()
	rect := image.Rect(0, 0, dstW, dstH)

	scaler := boxScaler{
		columns: makeBoxes(bounds.Dx(), dstW),
		rows:    makeBoxes(bounds.Dy(), dstH),
		readRow: nil,
		sum:     sumPremultiplied,
	}

	switch img := src.(type) {
	case *image.YCbCr:
		scaler.readRow = ycbcrRows(img)
	case *image.RGBA:
		scaler.readRow = packedRows(img.Pix, img.Stride, bounds.Dx())
	case *image.NRGBA:
		scaler.readRow = packedRows(img.Pix, img.Stride, bounds.Dx())
		if !opaqueSrc {
			scaler.sum = sumStraight
		}
	default:
		var dst draw.Image = image.NewNRGBA(rect)
		if opaqueSrc {
			dst = image.NewRGBA(rect)
		}

		draw.BiLinear.Scale(dst, rect, src, bounds, draw.Src, nil)

		return dst
	}

	out := image.NewNRGBA(rect)

	eachBand(dstH, bounds.Dx()*bounds.Dy(), func(from int, to int) {
		scaler.scaleRows(out, from, to)
	})

	if opaqueSrc {
		return &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: rect}
	}

	return out
}

func eachBand(rows int, pixels int, work func(from int, to int)) {
	bands := 1
	if pixels >= minParallelPixels {
		bands = min(runtime.GOMAXPROCS(0), maxBands, rows)
	}

	var wg sync.WaitGroup
	for i := range bands {
		wg.Go(func() { work(i*rows/bands, (i+1)*rows/bands) })
	}

	wg.Wait()
}

func makeBoxes(srcSize int, dstSize int) []box {
	boxes := make([]box, dstSize)

	for i := range boxes {
		// On a grid of srcSize*dstSize units, source pixels are dstSize wide and
		// destination pixels are srcSize wide.
		from, to := i*srcSize, (i+1)*srcSize
		start, end := from/dstSize, (to+dstSize-1)/dstSize

		boxes[i] = box{
			start:     start,
			end:       end,
			full:      int64(dstSize),
			trimStart: int64(from - start*dstSize),
			trimEnd:   int64(end*dstSize - to),
		}
	}

	return boxes
}

func (b *box) weight(i int) int64 {
	weight := b.full
	if i == b.start {
		weight -= b.trimStart
	}

	if i == b.end-1 {
		weight -= b.trimEnd
	}

	return weight
}

func (s *boxScaler) scaleRows(out *image.NRGBA, from int, to int) {
	strip := make([]uint8, s.columns[len(s.columns)-1].end*rgbaPixelSize)
	line := make([]colorSums, len(s.columns))
	totals := make([]colorSums, len(s.columns))
	loadedRow := -1

	for y := from; y < to; y++ {
		clear(totals)

		rows := &s.rows[y]
		for srcY := rows.start; srcY < rows.end; srcY++ {
			// Neighboring boxes can share a source row.
			if srcY != loadedRow {
				s.sumColumns(s.readRow(srcY, strip), line)
				loadedRow = srcY
			}

			addWeighted(totals, line, rows.weight(srcY))
		}

		s.storeRow(out.Pix[y*out.Stride:], totals)
	}
}

func (s *boxScaler) sumColumns(pix []uint8, line []colorSums) {
	for i := range s.columns {
		b := &s.columns[i]
		span := pix[b.start*rgbaPixelSize : b.end*rgbaPixelSize]

		sums := s.sum(span)
		for c := range sums {
			sums[c] *= b.full
		}

		if b.trimStart > 0 {
			sums.subtract(s.sum(span[:rgbaPixelSize]), b.trimStart)
		}

		if b.trimEnd > 0 {
			sums.subtract(s.sum(span[len(span)-rgbaPixelSize:]), b.trimEnd)
		}

		line[i] = sums
	}
}

func (s *boxScaler) storeRow(pix []uint8, totals []colorSums) {
	area := int64(s.columns[len(s.columns)-1].end) * int64(s.rows[len(s.rows)-1].end)

	for i := range totals {
		total := &totals[i]

		alpha := total[3]
		if alpha == 0 {
			continue
		}

		px := pix[i*rgbaPixelSize:][:rgbaPixelSize]
		px[0] = divideChannel(total[0], alpha)
		px[1] = divideChannel(total[1], alpha)
		px[2] = divideChannel(total[2], alpha)
		px[3] = divideChannel(alpha, area)
	}
}

func (s *colorSums) subtract(other colorSums, weight int64) {
	for c := range s {
		s[c] -= other[c] * weight
	}
}

func addWeighted(totals []colorSums, line []colorSums, weight int64) {
	line = line[:len(totals)]

	for i := range totals {
		total, sums := &totals[i], &line[i]
		total[0] += sums[0] * weight
		total[1] += sums[1] * weight
		total[2] += sums[2] * weight
		total[3] += sums[3] * weight
	}
}

func divideChannel(sum int64, weight int64) uint8 {
	// Damaged files can hold premultiplied colors brighter than their alpha.
	return uint8(min((sum+weight/2)/weight, opaqueAlpha)) //nolint:gosec // capped at 255
}

func sumPremultiplied(pix []uint8) colorSums {
	var r, g, b, a int64

	for ; len(pix) >= rgbaPixelSize; pix = pix[rgbaPixelSize:] {
		r += int64(pix[0])
		g += int64(pix[1])
		b += int64(pix[2])
		a += int64(pix[3])
	}

	return colorSums{r * opaqueAlpha, g * opaqueAlpha, b * opaqueAlpha, a}
}

func sumStraight(pix []uint8) colorSums {
	var r, g, b, a int64

	for ; len(pix) >= rgbaPixelSize; pix = pix[rgbaPixelSize:] {
		alpha := int64(pix[3])
		r += int64(pix[0]) * alpha
		g += int64(pix[1]) * alpha
		b += int64(pix[2]) * alpha
		a += alpha
	}

	return colorSums{r, g, b, a}
}

func packedRows(pix []uint8, stride int, width int) func(int, []uint8) []uint8 {
	return func(y int, _ []uint8) []uint8 {
		return pix[y*stride:][:width*rgbaPixelSize]
	}
}

func ycbcrRows(src *image.YCbCr) func(int, []uint8) []uint8 {
	left, top := src.Rect.Min.X, src.Rect.Min.Y
	runEnds := chromaRunEnds(src)

	return func(y int, strip []uint8) []uint8 {
		luma := src.Y[src.YOffset(left, top+y):]
		chroma := src.COffset(left, top+y)
		convertYCbCrRow(strip, luma, src.Cb[chroma:], src.Cr[chroma:], runEnds)

		return strip
	}
}

func chromaRunEnds(src *image.YCbCr) []int {
	rect := src.Rect
	ends := make([]int, 0, rect.Dx())

	for x := rect.Min.X + 1; x < rect.Max.X; x++ {
		if src.COffset(x, rect.Min.Y) != src.COffset(x-1, rect.Min.Y) {
			ends = append(ends, x-rect.Min.X)
		}
	}

	return append(ends, rect.Dx())
}

func convertYCbCrRow(dst []uint8, luma []uint8, cb []uint8, cr []uint8, runEnds []int) {
	luma = luma[:len(dst)/rgbaPixelSize]
	cb, cr = cb[:len(runEnds)], cr[:len(runEnds)]
	x := 0

	for i, end := range runEnds {
		blue := int32(cb[i]) - chromaCenter
		red := int32(cr[i]) - chromaCenter
		addRed := crToRed * red
		addGreen := -cbToGreen*blue - crToGreen*red
		addBlue := cbToBlue * blue

		for ; x < end; x++ {
			level := int32(luma[x]) * lumaFactor
			px := dst[x*rgbaPixelSize:][:rgbaPixelSize]
			px[0] = fixedToChannel(level + addRed)
			px[1] = fixedToChannel(level + addGreen)
			px[2] = fixedToChannel(level + addBlue)
			px[3] = opaqueAlpha
		}
	}
}

func fixedToChannel(v int32) uint8 {
	if uint32(v)&fixedOverflow == 0 { //nolint:gosec // reinterprets the sign bit
		return uint8(v >> fixedShift) //nolint:gosec // fits after the overflow check
	}

	return uint8(^(v >> fixedSignBit)) //nolint:gosec // saturates to 0 or 255
}
