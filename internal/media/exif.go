package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
)

const (
	tagMake             = 0x010f
	tagModel            = 0x0110
	tagOrientation      = 0x0112
	tagDateTime         = 0x0132
	tagEXIFIFD          = 0x8769
	tagExposureTime     = 0x829a
	tagFNumber          = 0x829d
	tagISO              = 0x8827
	tagDateTimeOriginal = 0x9003
	tagFocalLength      = 0x920a
	tagLensModel        = 0xa434

	typeASCII    = 2
	typeShort    = 3
	typeLong     = 4
	typeRational = 5

	shortSize    = 2
	longSize     = 4
	rationalSize = 8

	tiffHeaderSize = 8
	ifdEntrySize   = 12
	ifdInlineSize  = 4
	maxIFDEntries  = 1024
	maxTextLength  = 256

	maxOrientation = 8

	jpegMarkerPrefix = 0xff
	jpegSOI          = 0xd8
	jpegEOI          = 0xd9
	jpegSOS          = 0xda
	jpegAPP1         = 0xe1
	jpegTEM          = 0x01
	jpegRST0         = 0xd0

	jpegSegmentHeaderSize = 4
	// jpegMarkerSize is the prefix byte plus the marker byte of a JPEG segment.
	jpegMarkerSize = 2

	// riffChunkAlignment is the even byte boundary RIFF chunks are padded to.
	riffChunkAlignment = 2

	pngChunkHeaderSize = 8
	pngChunkCRCSize    = 4
)

var exifPrefix = []byte("Exif\x00\x00")

// EXIF holds the camera metadata shown for an image. Absent fields are zero.
type EXIF struct {
	Orientation int // 1..8 as stored in the file; pixels are already oriented
	Make        string
	Model       string
	Lens        string
	DateTime    string
	Exposure    string // e.g. "1/250s" or "2s"
	FNumber     string // e.g. "f/2.8"
	ISO         int
	FocalLength string // e.g. "50mm"
}

type exifReader struct {
	data  []byte
	order binary.ByteOrder
}

type exifValue struct {
	kind  uint16
	data  []byte
	order binary.ByteOrder
}

// ParseEXIF extracts metadata from a JPEG, TIFF, WebP, or PNG file, or from a
// bare EXIF block. Malformed or missing metadata yields zero fields.
func ParseEXIF(data []byte) EXIF {
	find := exifFinder(data)
	if find == nil {
		return parseEXIFBlock(data)
	}

	block, err := find(io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))))
	if err != nil {
		return EXIF{}
	}

	return parseEXIFBlock(block)
}

func parseEXIFBlock(data []byte) EXIF {
	block := bytes.TrimPrefix(data, exifPrefix)
	if len(block) < tiffHeaderSize {
		return EXIF{}
	}

	r := exifReader{data: block, order: nil}

	switch string(block[:4]) {
	case "II*\x00":
		r.order = binary.LittleEndian
	case "MM\x00*":
		r.order = binary.BigEndian
	default:
		return EXIF{}
	}

	var (
		meta    EXIF
		exifIFD uint32
	)

	r.walkIFD(r.order.Uint32(block[4:]), func(tag uint16, value exifValue) {
		if tag == tagEXIFIFD {
			exifIFD = value.integer()

			return
		}

		meta.setImageTag(tag, value)
	})

	if exifIFD != 0 {
		r.walkIFD(exifIFD, meta.setPhotoTag)
	}

	return meta
}

func (m *EXIF) setImageTag(tag uint16, value exifValue) {
	switch tag {
	case tagMake:
		m.Make = value.text()
	case tagModel:
		m.Model = value.text()
	case tagDateTime:
		m.DateTime = value.text()
	case tagOrientation:
		if o := value.integer(); o <= maxOrientation {
			m.Orientation = int(o)
		}
	}
}

func (m *EXIF) setPhotoTag(tag uint16, value exifValue) {
	switch tag {
	case tagExposureTime:
		m.Exposure = formatExposure(value.rational())
	case tagFNumber:
		if f := value.rational(); f > 0 {
			m.FNumber = "f/" + formatDecimal(f)
		}
	case tagFocalLength:
		if f := value.rational(); f > 0 {
			m.FocalLength = formatDecimal(f) + "mm"
		}
	case tagISO:
		m.ISO = int(value.integer())
	case tagLensModel:
		m.Lens = value.text()
	case tagDateTimeOriginal:
		if taken := value.text(); taken != "" {
			m.DateTime = taken
		}
	}
}

func (r exifReader) walkIFD(offset uint32, visit func(tag uint16, value exifValue)) {
	start := uint64(offset)
	if start+shortSize > uint64(len(r.data)) {
		return
	}

	count := min(int(r.order.Uint16(r.data[start:])), maxIFDEntries)
	entries := r.data[start+shortSize:]

	for range count {
		if len(entries) < ifdEntrySize {
			return
		}

		if value, ok := r.value(entries[:ifdEntrySize]); ok {
			visit(r.order.Uint16(entries), value)
		}

		entries = entries[ifdEntrySize:]
	}
}

func (r exifReader) value(entry []byte) (exifValue, bool) {
	kind := r.order.Uint16(entry[2:])

	var unit uint64

	switch kind {
	case typeASCII:
		unit = 1
	case typeShort:
		unit = shortSize
	case typeLong:
		unit = longSize
	case typeRational:
		unit = rationalSize
	default:
		return exifValue{}, false
	}

	size := unit * uint64(r.order.Uint32(entry[4:]))
	raw := entry[8:]

	if size > ifdInlineSize {
		offset := uint64(r.order.Uint32(raw))
		if offset+size > uint64(len(r.data)) {
			return exifValue{}, false
		}

		raw = r.data[offset:]
	}

	return exifValue{kind: kind, data: raw[:size], order: r.order}, true
}

func (v exifValue) integer() uint32 {
	switch {
	case v.kind == typeShort && len(v.data) >= shortSize:
		return uint32(v.order.Uint16(v.data))
	case v.kind == typeLong && len(v.data) >= longSize:
		return v.order.Uint32(v.data)
	default:
		return 0
	}
}

func (v exifValue) rational() float64 {
	if v.kind != typeRational || len(v.data) < rationalSize {
		return 0
	}

	num, den := v.order.Uint32(v.data), v.order.Uint32(v.data[longSize:])
	if den == 0 {
		return 0
	}

	return float64(num) / float64(den)
}

// text drops unprintable characters so metadata cannot inject terminal escapes.
func (v exifValue) text() string {
	if v.kind != typeASCII {
		return ""
	}

	raw, _, _ := bytes.Cut(v.data[:min(len(v.data), maxTextLength)], []byte{0})
	printable := strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}

		return r
	}, string(raw))

	return strings.TrimSpace(printable)
}

func formatExposure(seconds float64) string {
	switch {
	case seconds <= 0:
		return ""
	case seconds < 1:
		return fmt.Sprintf("1/%.0fs", 1/seconds)
	default:
		return formatDecimal(seconds) + "s"
	}
}

func formatDecimal(v float64) string {
	const tenths = 10

	return strconv.FormatFloat(math.Round(v*tenths)/tenths, 'f', -1, 64)
}

func exifFinder(head []byte) func(*io.SectionReader) ([]byte, error) {
	switch {
	case bytes.HasPrefix(head, []byte{jpegMarkerPrefix, jpegSOI}):
		return jpegEXIF
	case bytes.HasPrefix(head, pngSignature):
		return pngEXIF
	case isWebP(head):
		return webpEXIF
	default:
		return nil
	}
}

func jpegEXIF(r *io.SectionReader) ([]byte, error) {
	header := make([]byte, jpegSegmentHeaderSize)

	for offset := int64(jpegMarkerSize); r.Size()-offset >= jpegSegmentHeaderSize; {
		if err := readInto(r, header, offset); err != nil {
			return nil, err
		}

		if header[0] != jpegMarkerPrefix {
			return nil, nil
		}

		marker := header[1]

		switch {
		case marker == jpegMarkerPrefix: // fill byte
			offset++

			continue
		case isBareJPEGMarker(marker):
			offset += 2

			continue
		case marker == jpegSOS, marker == jpegEOI:
			return nil, nil
		}

		size := int64(binary.BigEndian.Uint16(header[2:]))
		if size < shortSize || size > r.Size()-offset-2 {
			return nil, nil
		}

		if marker == jpegAPP1 {
			segment, err := readRange(r, offset+jpegSegmentHeaderSize, size-shortSize)
			if err != nil || bytes.HasPrefix(segment, exifPrefix) {
				return segment, err
			}
		}

		offset += jpegMarkerSize + size
	}

	return nil, nil
}

func isBareJPEGMarker(marker byte) bool {
	return marker == jpegTEM || marker >= jpegRST0 && marker <= jpegSOI
}

func pngEXIF(r *io.SectionReader) ([]byte, error) {
	offset := int64(len(pngSignature))
	header := make([]byte, pngChunkHeaderSize)

	for r.Size()-offset >= pngChunkHeaderSize {
		if err := readInto(r, header, offset); err != nil {
			return nil, err
		}

		size := int64(binary.BigEndian.Uint32(header))
		if size+pngChunkHeaderSize+pngChunkCRCSize > r.Size()-offset {
			return nil, nil
		}

		if string(header[4:]) == "eXIf" {
			return readRange(r, offset+pngChunkHeaderSize, size)
		}

		offset += pngChunkHeaderSize + size + pngChunkCRCSize
	}

	return nil, nil
}

func webpEXIF(r *io.SectionReader) ([]byte, error) {
	offset := int64(riffHeaderSize)
	header := make([]byte, riffChunkHeaderSize)

	for r.Size()-offset >= riffChunkHeaderSize {
		if err := readInto(r, header, offset); err != nil {
			return nil, err
		}

		size := int64(binary.LittleEndian.Uint32(header[4:]))
		offset += riffChunkHeaderSize

		if size > r.Size()-offset {
			return nil, nil
		}

		if string(header[:4]) == "EXIF" {
			return readRange(r, offset, size)
		}

		offset += size + size%riffChunkAlignment
	}

	return nil, nil
}
