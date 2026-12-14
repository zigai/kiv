package kitty

import (
	"encoding/binary"
	"image"
	"image/draw"
	"runtime"
	"sync"
)

const (
	rgbaBytes  = 4
	opaqueBits = 0xff << 24
	greenShift = 8
	blueShift  = 16

	maxBands          = 4
	parallelThreshold = 512 * 512 // pixels

	chromaPair = 2
	chromaQuad = 4

	// Fixed-point terms of [color.YCbCrToRGB].
	lumaScale    = 0x10101
	chromaCenter = 128
	redCr        = 91881
	greenCb      = 22554
	greenCr      = 46802
	blueCb       = 116130
	channelMax   = 0xffffff
	channelShift = 16
)

type chromaTerms struct {
	red, green, blue int32
}

func newChromaTerms(cb uint8, cr uint8) chromaTerms {
	cb1 := int32(cb) - chromaCenter
	cr1 := int32(cr) - chromaCenter

	return chromaTerms{
		red:   redCr * cr1,
		green: -greenCb*cb1 - greenCr*cr1,
		blue:  blueCb * cb1,
	}
}

func (c chromaTerms) pixel(luma uint8) uint32 {
	scaled := int32(luma) * lumaScale
	red := uint32(min(max(scaled+c.red, 0), channelMax)) >> channelShift
	green := uint32(min(max(scaled+c.green, 0), channelMax)) >> channelShift
	blue := uint32(min(max(scaled+c.blue, 0), channelMax)) >> channelShift

	return red | green<<greenShift | blue<<blueShift | opaqueBits
}

func contiguousStraightRGBA(img image.Image) []byte {
	switch src := img.(type) {
	case *image.NRGBA:
		rowBytes := src.Rect.Dx() * rgbaBytes
		if src.Stride == rowBytes {
			return src.Pix[:rowBytes*src.Rect.Dy()]
		}
	case *image.RGBA:
		rowBytes := src.Rect.Dx() * rgbaBytes
		if src.Stride == rowBytes && src.Opaque() {
			return src.Pix[:rowBytes*src.Rect.Dy()]
		}
	}

	return nil
}

func writeStraightRGBA(dst []byte, img image.Image) {
	size := img.Bounds().Size()

	switch src := img.(type) {
	case *image.NRGBA:
		copyPixels(dst, src.Pix, src.Stride, size)

		return
	case *image.YCbCr:
		writeYCbCr(dst, src)

		return
	}

	stride := size.X * rgbaBytes
	rect := image.Rect(0, 0, size.X, size.Y)

	// Premultiplied and straight alpha are identical for opaque pixels, and
	// image/draw only has fast paths for *image.RGBA destinations.
	if src, ok := img.(interface{ Opaque() bool }); ok && src.Opaque() {
		if rgba, isRGBA := img.(*image.RGBA); isRGBA {
			copyPixels(dst, rgba.Pix, rgba.Stride, size)

			return
		}

		shared := &image.RGBA{Pix: dst, Stride: stride, Rect: rect}
		draw.Draw(shared, rect, img, img.Bounds().Min, draw.Src)

		return
	}

	shared := &image.NRGBA{Pix: dst, Stride: stride, Rect: rect}
	draw.Draw(shared, rect, img, img.Bounds().Min, draw.Src)
}

func copyPixels(dst []byte, pix []byte, stride int, size image.Point) {
	rowBytes := size.X * rgbaBytes
	if stride == rowBytes {
		copy(dst, pix[:rowBytes*size.Y])

		return
	}

	for y := range size.Y {
		copy(dst[y*rowBytes:(y+1)*rowBytes], pix[y*stride:])
	}
}

func writeYCbCr(dst []byte, src *image.YCbCr) {
	size := src.Rect.Size()
	if size.X*size.Y < parallelThreshold {
		writeYCbCrRows(dst, src, 0, size.Y)

		return
	}

	var wg sync.WaitGroup

	bands := min(runtime.GOMAXPROCS(0), maxBands)
	for band := range bands {
		wg.Go(func() {
			writeYCbCrRows(dst, src, band*size.Y/bands, (band+1)*size.Y/bands)
		})
	}

	wg.Wait()
}

func writeYCbCrRows(dst []byte, src *image.YCbCr, fromRow int, toRow int) {
	minX, width := src.Rect.Min.X, src.Rect.Dx()
	rowBytes := width * rgbaBytes
	columns := chromaColumns(src.SubsampleRatio)
	chromaWidth := src.COffset(src.Rect.Max.X-1, src.Rect.Min.Y) + 1

	for row := fromRow; row < toRow; row++ {
		lumaStart := row * src.YStride
		luma := src.Y[lumaStart : lumaStart+width]
		chromaStart := src.COffset(minX, src.Rect.Min.Y+row)
		cb := src.Cb[chromaStart : chromaStart+chromaWidth]
		cr := src.Cr[chromaStart : chromaStart+chromaWidth]
		out := dst[row*rowBytes : (row+1)*rowBytes]

		switch {
		case columns == 1:
			writeFullChroma(out, luma, cb, cr)
		case columns == chromaPair && minX >= 0:
			lead := minX % chromaPair
			writeChromaRun(out, luma[:lead], newChromaTerms(cb[0], cr[0]))
			writeChromaPairs(out[lead*rgbaBytes:], luma[lead:], cb[lead:], cr[lead:])
		default:
			writeChromaRuns(out, luma, cb, cr, minX, columns)
		}
	}
}

func chromaColumns(ratio image.YCbCrSubsampleRatio) int {
	switch ratio {
	case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422:
		return chromaPair
	case image.YCbCrSubsampleRatio410, image.YCbCrSubsampleRatio411:
		return chromaQuad
	case image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio444:
		return 1
	}

	return 1
}

func writeFullChroma(out []byte, luma []byte, cb []byte, cr []byte) {
	cb = cb[:len(luma)]
	cr = cr[:len(luma)]

	for i, y := range luma {
		pixel := newChromaTerms(cb[i], cr[i]).pixel(y)
		binary.LittleEndian.PutUint32(out[i*rgbaBytes:], pixel)
	}
}

func writeChromaPairs(out []byte, luma []byte, cb []byte, cr []byte) {
	for len(luma) >= chromaPair && len(out) >= chromaPair*rgbaBytes && len(cb) > 0 && len(cr) > 0 {
		terms := newChromaTerms(cb[0], cr[0])
		binary.LittleEndian.PutUint32(out, terms.pixel(luma[0]))
		binary.LittleEndian.PutUint32(out[rgbaBytes:], terms.pixel(luma[1]))

		out, luma, cb, cr = out[chromaPair*rgbaBytes:], luma[chromaPair:], cb[1:], cr[1:]
	}

	if len(luma) > 0 {
		writeChromaRun(out, luma, newChromaTerms(cb[0], cr[0]))
	}
}

func writeChromaRuns(out []byte, luma []byte, cb []byte, cr []byte, minX int, columns int) {
	for i := 0; len(luma) > 0; i++ {
		run := min(chromaRunEnd(minX, columns)-minX, len(luma))
		writeChromaRun(out, luma[:run], newChromaTerms(cb[i], cr[i]))

		out, luma = out[run*rgbaBytes:], luma[run:]
		minX += run
	}
}

// [image.YCbCr.COffset] divides toward zero, so the columns on both sides of
// x = 0 share one chroma sample.
func chromaRunEnd(x int, columns int) int {
	sample := x / columns
	if sample < 0 {
		return sample*columns + 1
	}

	return (sample + 1) * columns
}

func writeChromaRun(out []byte, luma []byte, terms chromaTerms) {
	for i, y := range luma {
		binary.LittleEndian.PutUint32(out[i*rgbaBytes:], terms.pixel(y))
	}
}
