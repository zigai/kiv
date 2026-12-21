package media

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"slices"
)

const (
	icoHeaderSize   = 6
	icoEntrySize    = 16
	icoFullSize     = 256 // a stored width or height of 0
	icoMaxDimension = 1 << 14

	dibHeaderSize    = 40
	paletteEntrySize = 4
	dibRowAlign      = 32 // bits
	dibHeightRows    = 2  // the stored height covers the XOR and AND bitmaps

	bitsPerByte = 8
	bpp1        = 1
	bpp4        = 4
	bpp8        = 8
	bpp16       = 16
	bpp24       = 24
	bpp32       = 32

	fiveBitMax  = 0x1f
	opaqueAlpha = 0xff
)

var errICO = errors.New("invalid ico")

type icoEntry struct {
	width  int
	height int
	bpp    int
	offset int64
	size   int64
}

type dibLayout struct {
	width        int
	height       int
	bpp          int
	paletteStart uint64
	pixelStart   uint64
	pixelEnd     uint64
}

type dib struct {
	dibLayout

	palette []byte
	pixels  []byte // bottom-up XOR rows
	mask    []byte // bottom-up AND rows; empty when absent
}

func isICO(data []byte) bool {
	return len(data) >= icoHeaderSize+icoEntrySize &&
		bytes.HasPrefix(data, []byte{0, 0, 1, 0}) &&
		binary.LittleEndian.Uint16(data[4:]) > 0
}

func decodeICO(data []byte) (image.Image, error) {
	entry, err := bestICOEntry(io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))))
	if err != nil {
		return nil, err
	}

	content := data[entry.offset:][:entry.size]
	if bytes.HasPrefix(content, pngSignature) {
		cfg, err := png.DecodeConfig(bytes.NewReader(content))
		if err != nil {
			return nil, fmt.Errorf("decode ico png header: %w", err)
		}

		if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
			return nil, err
		}

		img, err := png.Decode(bytes.NewReader(content))
		if err != nil {
			return nil, fmt.Errorf("decode ico png: %w", err)
		}

		return img, nil
	}

	bitmap, err := parseDIB(content)
	if err != nil {
		return nil, err
	}

	return bitmap.decode(), nil
}

func icoDimensions(r *io.SectionReader) (int, int, error) {
	entry, err := bestICOEntry(r)
	if err != nil {
		return 0, 0, err
	}

	content := io.NewSectionReader(r, entry.offset, entry.size)

	header, err := readRange(content, 0, min(entry.size, dibHeaderSize))
	if err != nil {
		return 0, 0, err
	}

	if bytes.HasPrefix(header, pngSignature) {
		return pngDimensions(content)
	}

	layout, err := parseDIBLayout(header, entry.size)
	if err != nil {
		return 0, 0, err
	}

	return layout.width, layout.height, nil
}

func bestICOEntry(r *io.SectionReader) (icoEntry, error) {
	header, err := readRange(r, 0, min(r.Size(), icoHeaderSize+icoEntrySize))
	if err != nil {
		return icoEntry{}, err
	}

	if !isICO(header) {
		return icoEntry{}, fmt.Errorf("%w: missing header", errICO)
	}

	count := int(binary.LittleEndian.Uint16(header[4:]))
	entries := make([]icoEntry, 0, count)

	directory, err := readRange(
		r, icoHeaderSize, min(r.Size()-icoHeaderSize, int64(count)*icoEntrySize),
	)
	if err != nil {
		return icoEntry{}, err
	}

	for raw := range slices.Chunk(directory, icoEntrySize) {
		if len(raw) < icoEntrySize {
			break
		}

		entry := icoEntry{
			width:  int(raw[0]),
			height: int(raw[1]),
			bpp:    int(binary.LittleEndian.Uint16(raw[6:])),
			offset: 0,
			size:   0,
		}
		if entry.width == 0 {
			entry.width = icoFullSize
		}

		if entry.height == 0 {
			entry.height = icoFullSize
		}

		size := int64(binary.LittleEndian.Uint32(raw[8:]))
		offset := int64(binary.LittleEndian.Uint32(raw[12:]))

		// Entries outside the file keep a zero size and lose to readable ones.
		if offset+size <= r.Size() {
			entry.offset, entry.size = offset, size
		}

		entries = append(entries, entry)
	}

	best := slices.MaxFunc(entries, func(a, b icoEntry) int {
		return cmp.Or(
			cmp.Compare(min(a.size, 1), min(b.size, 1)),
			cmp.Compare(a.width*a.height, b.width*b.height),
			cmp.Compare(a.bpp, b.bpp),
		)
	})
	if best.size == 0 {
		return icoEntry{}, fmt.Errorf("%w: no readable entries", errICO)
	}

	return best, nil
}

func parseDIB(data []byte) (dib, error) {
	layout, err := parseDIBLayout(data, int64(len(data)))
	if err != nil {
		return dib{}, err
	}

	mask := data[layout.pixelEnd:]
	if len(mask) < dibStride(layout.width, 1)*layout.height {
		mask = nil
	}

	return dib{
		dibLayout: layout,
		palette:   data[layout.paletteStart:layout.pixelStart],
		pixels:    data[layout.pixelStart:layout.pixelEnd],
		mask:      mask,
	}, nil
}

func parseDIBLayout(data []byte, size int64) (dibLayout, error) {
	if len(data) < dibHeaderSize {
		return dibLayout{}, fmt.Errorf("%w: truncated bitmap header", errICO)
	}

	headerSize := uint64(binary.LittleEndian.Uint32(data))
	width := int(binary.LittleEndian.Uint32(data[4:]))
	height := int(binary.LittleEndian.Uint32(data[8:])) / dibHeightRows
	bpp := int(binary.LittleEndian.Uint16(data[14:]))
	compression := binary.LittleEndian.Uint32(data[16:])
	paletteSize := uint64(binary.LittleEndian.Uint32(data[32:]))

	if headerSize < dibHeaderSize || compression != 0 {
		return dibLayout{}, fmt.Errorf("%w: unsupported bitmap encoding", errICO)
	}

	if width <= 0 || height <= 0 || width > icoMaxDimension || height > icoMaxDimension {
		return dibLayout{}, fmt.Errorf("%w: bitmap size %dx%d", errICO, width, height)
	}

	if _, err := frameLimit(width, height, 1); err != nil {
		return dibLayout{}, err
	}

	if !slices.Contains([]int{bpp1, bpp4, bpp8, bpp16, bpp24, bpp32}, bpp) {
		return dibLayout{}, fmt.Errorf("%w: %d bits per pixel", errICO, bpp)
	}

	if paletteSize == 0 && bpp <= bpp8 {
		paletteSize = 1 << bpp
	}

	pixelStart := headerSize + paletteSize*paletteEntrySize

	// Width and height were validated above as positive and at most
	// icoMaxDimension, so the stride and row count fit in uint64.
	//nolint:gosec // G115: dimensions are bounded above.
	pixelEnd := pixelStart + uint64(dibStride(width, bpp))*uint64(height)

	// size is len(data) or a uint32 directory entry, so it is never negative.
	//nolint:gosec // G115: size comes from an unsigned length.
	if pixelEnd > uint64(size) {
		return dibLayout{}, fmt.Errorf("%w: truncated bitmap", errICO)
	}

	return dibLayout{
		width:        width,
		height:       height,
		bpp:          bpp,
		paletteStart: headerSize,
		pixelStart:   pixelStart,
		pixelEnd:     pixelEnd,
	}, nil
}

func (d dib) decode() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, d.width, d.height))
	stride := dibStride(d.width, d.bpp)
	hasAlpha := false

	for y := range d.height {
		row := d.pixels[(d.height-1-y)*stride:][:stride]
		for x := range d.width {
			px := d.pixel(row, x)
			hasAlpha = hasAlpha || px.A != 0
			img.SetNRGBA(x, y, px)
		}
	}

	// A 32-bit bitmap with an all-zero alpha channel stores its transparency
	// in the AND mask, like the lower bit depths.
	if d.bpp != bpp32 || !hasAlpha {
		d.applyMask(img)
	}

	return img
}

func (d dib) pixel(row []byte, x int) color.NRGBA {
	switch d.bpp {
	case bpp16:
		v := binary.LittleEndian.Uint16(row[x*2:])

		return color.NRGBA{
			R: expand5(v >> 10),
			G: expand5(v >> 5),
			B: expand5(v),
			A: opaqueAlpha,
		}
	case bpp24:
		px := row[x*3:]

		return color.NRGBA{R: px[2], G: px[1], B: px[0], A: opaqueAlpha}
	case bpp32:
		px := row[x*4:]

		return color.NRGBA{R: px[2], G: px[1], B: px[0], A: px[3]}
	}

	bit := x * d.bpp
	shift := bitsPerByte - d.bpp - bit%bitsPerByte
	index := int(row[bit/bitsPerByte]>>shift) & (1<<d.bpp - 1)

	px := color.NRGBA{R: 0, G: 0, B: 0, A: opaqueAlpha}
	if entry := index * paletteEntrySize; entry+3 < len(d.palette) {
		px.B, px.G, px.R = d.palette[entry], d.palette[entry+1], d.palette[entry+2]
	}

	return px
}

func (d dib) applyMask(img *image.NRGBA) {
	stride := dibStride(d.width, 1)

	for y := range d.height {
		for x := range d.width {
			alpha := uint8(opaqueAlpha)

			if d.mask != nil {
				row := d.mask[(d.height-1-y)*stride:]
				if row[x/bitsPerByte]>>(bitsPerByte-1-x%bitsPerByte)&1 == 1 {
					alpha = 0
				}
			}

			img.Pix[img.PixOffset(x, y)+3] = alpha
		}
	}
}

func dibStride(width int, bpp int) int {
	return (width*bpp + dibRowAlign - 1) / dibRowAlign * (dibRowAlign / bitsPerByte)
}

func expand5(v uint16) uint8 {
	return uint8((v & fiveBitMax) * opaqueAlpha / fiveBitMax)
}
