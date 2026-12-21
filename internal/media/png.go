package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"slices"
	"sync"
)

const (
	pngIDATChunk = "IDAT"
	pngIHDRChunk = "IHDR"
	pngPLTEChunk = "PLTE"
	pngTRNSChunk = "tRNS"
	pngEXIFChunk = "eXIf"
	pngIENDChunk = "IEND"

	pngIHDRSize           = 13
	pngIHDREnd            = 8 + pngChunkHeaderSize + pngIHDRSize + pngChunkCRCSize
	minPNGFileSize        = pngIHDREnd + pngChunkHeaderSize + pngChunkCRCSize
	pngFirstChunkIDOffset = 12
	pngDepthOffset        = 24
	pngColorTypeOffset    = 25
	pngDeepChannel        = 16 // bits

	pngGray     = 0
	pngRGB      = 2
	pngPaletted = 3

	pngGrayTransparencySize = 2
	pngRGBTransparencySize  = 6
	pngMaxTransparencySize  = 256
	pngMaxPaletteSize       = 3 * 256

	// Larger EXIF blocks are left to the whole-file path.
	pngMaxEXIFSize = 256 << 10
)

var (
	pngSignature = []byte("\x89PNG\r\n\x1a\n")

	pngBufferPool = encoderBufferPool{buffers: sync.Pool{New: nil}}

	pngIDATHeader = []byte("\x00\x00\x00\x00" + pngIDATChunk)

	pngChunkOrder = []string{pngIHDRChunk, pngPLTEChunk, pngTRNSChunk, pngIDATChunk, pngIENDChunk}
)

type pngHeader struct {
	width      int
	height     int
	colorModel string
	hasAlpha   bool
}

// pngMetadata holds the chunks that describe a PNG beyond its header.
type pngMetadata struct {
	transparency []byte
	exif         []byte // first eXIf payload
}

type pngChunkCheck struct {
	colorType byte
	stage     int
	previous  string
	hasPixels bool
	ended     bool
}

type pngFileScan struct {
	r          io.ReaderAt
	size       int64
	check      pngChunkCheck
	meta       pngMetadata
	configData []byte // signature and the chunks png.DecodeConfig reads
}

type encoderBufferPool struct {
	buffers sync.Pool
}

func (p *encoderBufferPool) Get() *png.EncoderBuffer {
	buf, _ := p.buffers.Get().(*png.EncoderBuffer)

	return buf
}

func (p *encoderBufferPool) Put(buf *png.EncoderBuffer) {
	p.buffers.Put(buf)
}

func inspectPNG(data []byte) (pngHeader, pngMetadata, bool) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || string(data[pngFirstChunkIDOffset:][:4]) != pngIHDRChunk {
		return pngHeader{}, pngMetadata{}, false
	}

	colorType, depth := data[pngColorTypeOffset], data[pngDepthOffset]

	meta, ok := checkPNGChunks(data[len(pngSignature):], colorType)
	if !ok {
		return pngHeader{}, pngMetadata{}, false
	}

	return describePNG(cfg, colorType, depth, meta.transparency), meta, true
}

// inspectPNGFile is [inspectPNG] for a file of the given size. It reads only
// the chunk headers and small metadata chunks, so the pixel data and its
// checksums go unchecked until the pixels are decoded.
func inspectPNGFile(r io.ReaderAt, size int64) (pngHeader, pngMetadata, bool) {
	head := make([]byte, pngIHDREnd)
	if readInto(r, head, 0) != nil ||
		!bytes.HasPrefix(head, pngSignature) ||
		string(head[pngFirstChunkIDOffset:][:4]) != pngIHDRChunk ||
		binary.BigEndian.Uint32(head[len(pngSignature):]) != pngIHDRSize {
		return pngHeader{}, pngMetadata{}, false
	}

	colorType, depth := head[pngColorTypeOffset], head[pngDepthOffset]
	scan := pngFileScan{
		r:    r,
		size: size,
		check: pngChunkCheck{
			colorType: colorType,
			stage:     -1,
			previous:  "",
			hasPixels: false,
			ended:     false,
		},
		meta:       pngMetadata{transparency: nil, exif: nil},
		configData: head,
	}

	if !scan.walk() {
		return pngHeader{}, pngMetadata{}, false
	}

	// The decoder stops at the first pixel chunk header without reading on.
	cfg, err := png.DecodeConfig(bytes.NewReader(append(scan.configData, pngIDATHeader...)))
	if err != nil {
		return pngHeader{}, pngMetadata{}, false
	}

	if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
		return pngHeader{}, pngMetadata{}, false
	}

	return describePNG(cfg, colorType, depth, scan.meta.transparency), scan.meta, true
}

func (s *pngFileScan) walk() bool {
	header := make([]byte, pngChunkHeaderSize)

	for offset := int64(len(pngSignature)); !s.check.ended; {
		if s.size-offset < pngChunkHeaderSize+pngChunkCRCSize ||
			readInto(s.r, header, offset) != nil {
			return false
		}

		id := string(header[4:])
		payloadSize := int64(binary.BigEndian.Uint32(header))
		chunkSize := pngChunkHeaderSize + payloadSize + pngChunkCRCSize

		if chunkSize > s.size-offset || !s.check.accept(id, int(payloadSize)) ||
			!s.readMetadata(id, offset, chunkSize) {
			return false
		}

		offset += chunkSize
	}

	return s.check.complete()
}

func (s *pngFileScan) readMetadata(id string, offset int64, chunkSize int64) bool {
	var (
		chunk []byte
		ok    = true
	)

	// The header decoder reads the palette chunks of paletted images.
	switch {
	case id == pngPLTEChunk:
		chunk, _, ok = readPNGChunkAt(s.r, offset, chunkSize, pngMaxPaletteSize)
		s.configData = append(s.configData, chunk...)
	case id == pngTRNSChunk:
		chunk, s.meta.transparency, ok = readPNGChunkAt(
			s.r,
			offset,
			chunkSize,
			pngMaxTransparencySize,
		)
		s.configData = append(s.configData, chunk...)
	case id == pngEXIFChunk && s.meta.exif == nil:
		_, s.meta.exif, ok = readPNGChunkAt(s.r, offset, chunkSize, pngMaxEXIFSize)
	}

	return ok
}

func readPNGChunkAt(
	r io.ReaderAt,
	offset int64,
	chunkSize int64,
	maxPayload int64,
) ([]byte, []byte, bool) {
	if chunkSize-pngChunkHeaderSize-pngChunkCRCSize > maxPayload {
		return nil, nil, false
	}

	chunk, err := readRange(r, offset, chunkSize)
	if err != nil {
		return nil, nil, false
	}

	_, payload, ok := readPNGChunk(chunk)

	return chunk, payload, ok
}

func describePNG(cfg image.Config, colorType byte, depth byte, transparency []byte) pngHeader {
	info := pngHeader{width: cfg.Width, height: cfg.Height, colorModel: "", hasAlpha: false}
	deep := depth == pngDeepChannel

	switch {
	case colorType == pngPaletted:
		info.colorModel = colorModelName((*image.Paletted)(nil))
		info.hasAlpha = slices.ContainsFunc(
			transparency,
			func(a byte) bool { return a != opaqueAlpha },
		)
	case colorType == pngGray && transparency == nil:
		info.colorModel = pickColorModel(deep, (*image.Gray)(nil), (*image.Gray16)(nil))
	case colorType == pngRGB && transparency == nil:
		info.colorModel = pickColorModel(deep, (*image.RGBA)(nil), (*image.RGBA64)(nil))
	default:
		info.colorModel = pickColorModel(deep, (*image.NRGBA)(nil), (*image.NRGBA64)(nil))
		info.hasAlpha = true
	}

	return info
}

func pickColorModel(deep bool, shallow image.Image, wide image.Image) string {
	if deep {
		return colorModelName(wide)
	}

	return colorModelName(shallow)
}

func checkPNGChunks(rest []byte, colorType byte) (pngMetadata, bool) {
	check := pngChunkCheck{
		colorType: colorType,
		stage:     -1,
		previous:  "",
		hasPixels: false,
		ended:     false,
	}

	var meta pngMetadata

	for !check.ended {
		id, payload, ok := readPNGChunk(rest)
		if !ok || !check.accept(id, len(payload)) {
			return pngMetadata{}, false
		}

		rest = rest[pngChunkHeaderSize+len(payload)+pngChunkCRCSize:]

		switch {
		case id == pngTRNSChunk:
			meta.transparency = payload
		case id == pngEXIFChunk && meta.exif == nil:
			meta.exif = payload
		}
	}

	return meta, check.complete()
}

// accept reports whether a chunk may follow the chunks accepted so far.
func (c *pngChunkCheck) accept(id string, size int) bool {
	if next := slices.Index(pngChunkOrder, id); next >= 0 {
		repeatedIDAT := id == pngIDATChunk && c.previous == pngIDATChunk
		if next <= c.stage && !repeatedIDAT {
			return false
		}

		c.stage = next
	}

	if !validPNGChunk(id, size, c.colorType) {
		return false
	}

	switch id {
	case pngIDATChunk:
		c.hasPixels = true
	case pngIENDChunk:
		c.ended = size == 0
		if !c.ended {
			return false
		}
	}

	c.previous = id

	return true
}

func (c *pngChunkCheck) complete() bool {
	return c.ended && c.hasPixels
}

func readPNGChunk(data []byte) (string, []byte, bool) {
	if len(data) < pngChunkHeaderSize+pngChunkCRCSize {
		return "", nil, false
	}

	size := uint64(binary.BigEndian.Uint32(data))

	// The length check above keeps the remainder non-negative.
	remaining := len(data) - pngChunkHeaderSize - pngChunkCRCSize
	if size > uint64(remaining) { //nolint:gosec // G115: remaining is non-negative here.
		return "", nil, false
	}

	end := pngChunkHeaderSize + size
	checked := data[4:end]

	if crc32.ChecksumIEEE(checked) != binary.BigEndian.Uint32(data[end:]) {
		return "", nil, false
	}

	return string(checked[:4]), checked[4:], true
}

func validPNGChunk(id string, size int, colorType byte) bool {
	switch {
	case id != pngPLTEChunk && id != pngTRNSChunk, colorType == pngPaletted:
		return true
	case id == pngTRNSChunk && colorType == pngGray:
		return size == pngGrayTransparencySize
	case id == pngTRNSChunk && colorType == pngRGB:
		return size == pngRGBTransparencySize
	default:
		return false
	}
}

func lazyPNGDecoder(load func() ([]byte, error)) func() (image.Image, error) {
	return sync.OnceValues(func() (image.Image, error) {
		data, err := load()
		if err != nil {
			return nil, err
		}

		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode pixels: %w", err)
		}

		return img, nil
	})
}
