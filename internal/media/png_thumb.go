package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"io"
	"math"
)

const (
	pngRGBA            = 6
	pngInterlaceOffset = 28
	pngRGBPixelSize    = 3

	pngFilterNone    = 0
	pngFilterSub     = 1
	pngFilterUp      = 2
	pngFilterAverage = 3
	pngFilterPaeth   = 4

	streamBatchRows = 64
	streamBatches   = 4

	// pngAverageDivisor is the 2 of the Average filter's floor((left+above)/2).
	pngAverageDivisor = 2
)

type rowBatch struct {
	pix  []byte // filter byte plus pixels, per row
	rows int
	err  error
}

type scaledPNG struct {
	image  *image.NRGBA
	opaque bool
	width  int
	height int
}

type pngStream struct {
	width     int
	height    int
	pixelSize int
	stride    int
	scaler    boxScaler
}

// thumbnailPNG scales a non-interlaced 8-bit RGB or RGBA PNG while it is
// inflated, overlapping inflation, unfiltering, and scaling, and never holds
// the full-size image. ok is false for files it leaves to the full decoder,
// which also reports their errors.
func thumbnailPNG(ctx context.Context, data []byte, maxDimension int) (*scaledPNG, bool, error) {
	info, meta, ok := inspectPNG(data)
	if !ok || !canStreamScalePNG(data, meta) {
		return nil, false, nil
	}

	pixelSize, ok := pngPixelSize(data[pngColorTypeOffset])
	if !ok {
		return nil, false, nil
	}

	w, h := info.width, info.height

	dstW, dstH := w, h
	if longest := max(w, h); longest > maxDimension {
		scale := float64(maxDimension) / float64(longest)
		dstW = max(1, int(math.Round(float64(w)*scale)))
		dstH = max(1, int(math.Round(float64(h)*scale)))
	}

	stream := pngStream{
		width:     w,
		height:    h,
		pixelSize: pixelSize,
		stride:    1 + w*pixelSize,
		scaler: boxScaler{
			columns: makeBoxes(w, dstW),
			rows:    makeBoxes(h, dstH),
			readRow: nil,
			sum:     sumStraight,
		},
	}
	if pixelSize == pngRGBPixelSize {
		stream.scaler.sum = sumPremultiplied
	}

	out, err := stream.scale(ctx, idatReader(data))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr //nolint:wrapcheck // context.Canceled stays matchable by errors.Is.
		}

		return nil, false, nil
	}

	return &scaledPNG{
		image:  out,
		opaque: pixelSize == pngRGBPixelSize,
		width:  w,
		height: h,
	}, true, nil
}

// canStreamScalePNG reports whether the streaming scaler handles this PNG: an
// 8-bit non-interlaced image with no transparency chunk and no orientation
// baked into its EXIF block.
func canStreamScalePNG(data []byte, meta pngMetadata) bool {
	if data[pngDepthOffset] != 8 || data[pngInterlaceOffset] != 0 || meta.transparency != nil {
		return false
	}

	return orientationTransform(parseEXIFBlock(meta.exif).Orientation).IsIdentity()
}

func pngPixelSize(colorType byte) (int, bool) {
	switch colorType {
	case pngRGB:
		return pngRGBPixelSize, true
	case pngRGBA:
		return rgbaPixelSize, true
	default:
		return 0, false
	}
}

func (s *scaledPNG) result() image.Image {
	if s.opaque {
		return &image.RGBA{Pix: s.image.Pix, Stride: s.image.Stride, Rect: s.image.Rect}
	}

	return s.image
}

func idatReader(data []byte) io.Reader {
	var parts []io.Reader

	rest := data[len(pngSignature):]
	for {
		id, payload, ok := readPNGChunk(rest)
		if !ok || id == pngIENDChunk {
			break
		}

		if id == pngIDATChunk {
			parts = append(parts, bytes.NewReader(payload))
		}

		rest = rest[pngChunkHeaderSize+len(payload)+pngChunkCRCSize:]
	}

	return io.MultiReader(parts...)
}

func (p *pngStream) scale(ctx context.Context, compressed io.Reader) (*image.NRGBA, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	free := make(chan []byte, streamBatches)
	for range streamBatches {
		free <- make([]byte, streamBatchRows*p.stride)
	}

	inflated := make(chan rowBatch)
	unfiltered := make(chan rowBatch)

	inflateDone := make(chan struct{})
	go func() {
		defer close(inflateDone)

		p.inflate(ctx, compressed, free, inflated)
	}()

	unfilterDone := make(chan struct{})
	go func() {
		defer close(unfilterDone)

		p.unfilter(ctx, inflated, unfiltered)
	}()

	out, err := p.accumulate(unfiltered, free)

	cancel()
	<-inflateDone
	<-unfilterDone

	return out, err
}

func (p *pngStream) inflate(
	ctx context.Context,
	compressed io.Reader,
	free chan []byte,
	out chan<- rowBatch,
) {
	defer close(out)

	send := func(batch rowBatch) bool {
		select {
		case out <- batch:
			return true
		case <-ctx.Done():
			return false
		}
	}

	zr, err := zlib.NewReader(compressed)
	if err != nil {
		send(rowBatch{pix: nil, rows: 0, err: fmt.Errorf("inflate: %w", err)})

		return
	}

	for y := 0; y < p.height; {
		var buf []byte
		select {
		case buf = <-free:
		case <-ctx.Done():
			return
		}

		rows := min(streamBatchRows, p.height-y)
		if _, err := io.ReadFull(zr, buf[:rows*p.stride]); err != nil {
			send(rowBatch{pix: nil, rows: 0, err: fmt.Errorf("inflate: %w", err)})

			return
		}

		if !send(rowBatch{pix: buf, rows: rows, err: nil}) {
			return
		}

		y += rows
	}

	// Reading to the end checks the zlib checksum, as image/png does. A valid
	// stream ends with the last row, so trailing output is rejected instead of
	// being inflated without bound.
	n, err := io.Copy(io.Discard, io.LimitReader(zr, 1))
	if err != nil {
		send(rowBatch{pix: nil, rows: 0, err: fmt.Errorf("inflate: %w", err)})
	} else if n > 0 {
		send(rowBatch{
			pix:  nil,
			rows: 0,
			err:  fmt.Errorf("%w: png trailing image data", ErrUnsupported),
		})
	}
}

func (p *pngStream) unfilter(ctx context.Context, in <-chan rowBatch, out chan<- rowBatch) {
	defer close(out)

	prev := make([]byte, p.stride-1)

	for batch := range in {
		for r := range batch.rows {
			if batch.err != nil {
				break
			}

			row := batch.pix[r*p.stride:][:p.stride]
			if err := unfilterRow(row[0], row[1:], prev, p.pixelSize); err != nil {
				batch.err = err
			}

			copy(prev, row[1:])
		}

		select {
		case out <- batch:
		case <-ctx.Done():
			return
		}

		if batch.err != nil {
			return
		}
	}
}

func (p *pngStream) accumulate(in <-chan rowBatch, free chan<- []byte) (*image.NRGBA, error) {
	s := &p.scaler
	out := image.NewNRGBA(image.Rect(0, 0, len(s.columns), len(s.rows)))

	var strip []byte
	if p.pixelSize == pngRGBPixelSize {
		strip = make([]byte, p.width*rgbaPixelSize)
	}

	line := make([]colorSums, len(s.columns))
	current := make([]colorSums, len(s.columns))
	next := make([]colorSums, len(s.columns))
	dst, y := 0, 0

	for batch := range in {
		if batch.err != nil {
			return nil, batch.err
		}

		for r := range batch.rows {
			pix := batch.pix[r*p.stride+1:][:p.stride-1]
			if strip != nil {
				expandRGB(strip, pix)
				pix = strip
			}

			s.sumColumns(pix, line)

			for s.rows[dst].end <= y {
				s.storeRow(out.Pix[dst*out.Stride:], current)
				current, next = next, current
				clear(next)

				dst++
			}

			addWeighted(current, line, s.rows[dst].weight(y))

			// Neighboring boxes can share a source row.
			if dst+1 < len(s.rows) && s.rows[dst+1].start <= y {
				addWeighted(next, line, s.rows[dst+1].weight(y))
			}

			y++
		}

		free <- batch.pix
	}

	if y != p.height {
		return nil, fmt.Errorf("inflate: %w", io.ErrUnexpectedEOF)
	}

	s.storeRow(out.Pix[dst*out.Stride:], current)

	return out, nil
}

func unfilterRow(filter byte, cur []byte, prev []byte, pixelSize int) error {
	switch filter {
	case pngFilterNone:
	case pngFilterSub:
		for i := pixelSize; i < len(cur); i++ {
			cur[i] += cur[i-pixelSize]
		}
	case pngFilterUp:
		for i, p := range prev[:len(cur)] {
			cur[i] += p
		}
	case pngFilterAverage:
		for i := range pixelSize {
			cur[i] += prev[i] / pngAverageDivisor
		}

		for i := pixelSize; i < len(cur); i++ {
			avg := (int(cur[i-pixelSize]) + int(prev[i])) / pngAverageDivisor
			cur[i] += uint8(avg) //nolint:gosec // at most 255
		}
	case pngFilterPaeth:
		unfilterPaeth(cur, prev, pixelSize)
	default:
		return fmt.Errorf("%w: png filter %d", ErrUnsupported, filter)
	}

	return nil
}

// unfilterPaeth walks each channel separately so its left and upper-left
// neighbors stay in registers.
func unfilterPaeth(cur []byte, prev []byte, pixelSize int) {
	prev = prev[:len(cur)]

	for ch := range pixelSize {
		var a, c int32

		for i := ch; i < len(cur); i += pixelSize {
			b := int32(prev[i])
			pa, pb := b-c, a-c
			pc := abs32(pa + pb)
			pa, pb = abs32(pa), abs32(pb)

			pred := c
			if pa <= pb && pa <= pc {
				pred = a
			} else if pb <= pc {
				pred = b
			}

			cur[i] += uint8(pred)
			a, c = int32(cur[i]), b
		}
	}
}

func abs32(v int32) int32 {
	mask := v >> 31

	return (v ^ mask) - mask
}

func expandRGB(dst []byte, src []byte) {
	for len(src) >= pngRGBPixelSize {
		dst[0], dst[1], dst[2], dst[3] = src[0], src[1], src[2], opaqueAlpha
		src, dst = src[pngRGBPixelSize:], dst[rgbaPixelSize:]
	}
}
