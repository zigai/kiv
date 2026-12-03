package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"slices"
	"sync"
)

const (
	pngIDATChunk = "IDAT"

	pngFirstChunkIDOffset = 12
	pngDepthOffset        = 24
	pngColorTypeOffset    = 25
	pngDeepChannel        = 16 // bits

	pngGray     = 0
	pngRGB      = 2
	pngPaletted = 3

	pngGrayTransparencySize = 2
	pngRGBTransparencySize  = 6
)

var (
	pngSignature = []byte("\x89PNG\r\n\x1a\n")

	pngBufferPool = encoderBufferPool{buffers: sync.Pool{New: nil}}

	pngChunkOrder = []string{"IHDR", "PLTE", "tRNS", pngIDATChunk, "IEND"}
)

type pngHeader struct {
	width      int
	height     int
	colorModel string
	hasAlpha   bool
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

func inspectPNG(data []byte) (pngHeader, bool) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || string(data[pngFirstChunkIDOffset:][:4]) != pngChunkOrder[0] {
		return pngHeader{}, false
	}

	colorType, depth := data[pngColorTypeOffset], data[pngDepthOffset]

	transparency, ok := checkPNGChunks(data[len(pngSignature):], colorType)
	if !ok {
		return pngHeader{}, false
	}

	info := pngHeader{width: cfg.Width, height: cfg.Height, colorModel: "", hasAlpha: false}
	deep := depth == pngDeepChannel

	switch {
	case colorType == pngPaletted:
		info.colorModel = colorModelName((*image.Paletted)(nil))
		info.hasAlpha = slices.ContainsFunc(transparency, func(a byte) bool { return a != opaque })
	case colorType == pngGray && transparency == nil:
		info.colorModel = pickColorModel(deep, (*image.Gray)(nil), (*image.Gray16)(nil))
	case colorType == pngRGB && transparency == nil:
		info.colorModel = pickColorModel(deep, (*image.RGBA)(nil), (*image.RGBA64)(nil))
	default:
		info.colorModel = pickColorModel(deep, (*image.NRGBA)(nil), (*image.NRGBA64)(nil))
		info.hasAlpha = true
	}

	return info, true
}

func pickColorModel(deep bool, shallow image.Image, wide image.Image) string {
	if deep {
		return colorModelName(wide)
	}

	return colorModelName(shallow)
}

func checkPNGChunks(rest []byte, colorType byte) ([]byte, bool) {
	var (
		transparency []byte
		previous     string
		hasPixels    bool
	)

	stage := -1

	for {
		id, payload, ok := readPNGChunk(rest)
		if !ok {
			return nil, false
		}

		rest = rest[pngChunkHeaderSize+len(payload)+pngChunkCRCSize:]

		if next := slices.Index(pngChunkOrder, id); next >= 0 {
			repeatedIDAT := id == pngIDATChunk && previous == pngIDATChunk
			if next <= stage && !repeatedIDAT {
				return nil, false
			}

			stage = next
		}

		if !validPNGChunk(id, payload, colorType) {
			return nil, false
		}

		switch id {
		case "tRNS":
			transparency = payload
		case pngIDATChunk:
			hasPixels = true
		case "IEND":
			return transparency, hasPixels && len(payload) == 0
		}

		previous = id
	}
}

func readPNGChunk(data []byte) (string, []byte, bool) {
	if len(data) < pngChunkHeaderSize+pngChunkCRCSize {
		return "", nil, false
	}

	size := uint64(binary.BigEndian.Uint32(data))
	if size > uint64(len(data)-pngChunkHeaderSize-pngChunkCRCSize) {
		return "", nil, false
	}

	end := pngChunkHeaderSize + size
	checked := data[4:end]

	if crc32.ChecksumIEEE(checked) != binary.BigEndian.Uint32(data[end:]) {
		return "", nil, false
	}

	return string(checked[:4]), checked[4:], true
}

func validPNGChunk(id string, payload []byte, colorType byte) bool {
	switch {
	case id != "PLTE" && id != "tRNS", colorType == pngPaletted:
		return true
	case id == "tRNS" && colorType == pngGray:
		return len(payload) == pngGrayTransparencySize
	case id == "tRNS" && colorType == pngRGB:
		return len(payload) == pngRGBTransparencySize
	default:
		return false
	}
}

func lazyPNGDecoder(data []byte) func() (image.Image, error) {
	return sync.OnceValues(func() (image.Image, error) {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode pixels: %w", err)
		}

		return img, nil
	})
}
