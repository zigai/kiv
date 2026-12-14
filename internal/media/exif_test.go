package media_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/zigai/kiv/internal/media"
)

const (
	tiffASCII    = 2
	tiffShort    = 3
	tiffLong     = 4
	tiffRational = 5

	pngIHDREnd  = 8 + 8 + 13 + 4
	pngIENDSize = 12

	// 3x2 lossless WebP, black with a white top-left pixel.
	webpFixture = "UklGRiAAAABXRUJQVlA4TBMAAAAvAkAAAA8w//M///MfeJiAiP5HAA=="
)

type tiffTag struct {
	id    uint16
	kind  uint16
	count uint32
	value []byte
}

func asciiTag(id uint16, s string) tiffTag {
	return tiffTag{id: id, kind: tiffASCII, count: uint32(len(s) + 1), value: append([]byte(s), 0)}
}

func shortTag(order binary.AppendByteOrder, id uint16, v uint16) tiffTag {
	return tiffTag{id: id, kind: tiffShort, count: 1, value: order.AppendUint16(nil, v)}
}

func longTag(order binary.AppendByteOrder, id uint16, v uint32) tiffTag {
	return tiffTag{id: id, kind: tiffLong, count: 1, value: order.AppendUint32(nil, v)}
}

func rationalTag(order binary.AppendByteOrder, id uint16, num uint32, den uint32) tiffTag {
	return tiffTag{
		id: id, kind: tiffRational, count: 1,
		value: order.AppendUint32(order.AppendUint32(nil, num), den),
	}
}

// appendIFD encodes an IFD at the current end of buf, followed by its values.
func appendIFD(order binary.AppendByteOrder, buf []byte, tags ...tiffTag) []byte {
	extraStart := len(buf) + 2 + 12*len(tags) + 4

	var extra []byte

	buf = order.AppendUint16(buf, uint16(len(tags)))
	for _, tag := range tags {
		buf = order.AppendUint16(buf, tag.id)
		buf = order.AppendUint16(buf, tag.kind)
		buf = order.AppendUint32(buf, tag.count)

		if len(tag.value) <= 4 {
			buf = append(buf, tag.value...)
			buf = append(buf, make([]byte, 4-len(tag.value))...)

			continue
		}

		buf = order.AppendUint32(buf, uint32(extraStart+len(extra)))
		extra = append(extra, tag.value...)
	}

	return append(order.AppendUint32(buf, 0), extra...)
}

func tiffHeader(order binary.AppendByteOrder) []byte {
	if order == binary.AppendByteOrder(binary.BigEndian) {
		return []byte("MM\x00*\x00\x00\x00\x08")
	}

	return []byte("II*\x00\x08\x00\x00\x00")
}

func orientationEXIF(orientation int) []byte {
	order := binary.LittleEndian

	return appendIFD(order, tiffHeader(order), shortTag(order, 0x0112, uint16(orientation)))
}

func cameraEXIF(order binary.AppendByteOrder) []byte {
	ifd0 := func(exifOffset uint32) []byte {
		return appendIFD(
			order, tiffHeader(order),
			asciiTag(0x010f, "Acme"),
			asciiTag(0x0110, "Model \x1b[31mX100"),
			shortTag(order, 0x0112, 6),
			asciiTag(0x0132, "2024:05:02 10:00:00"),
			longTag(order, 0x8769, exifOffset),
		)
	}
	block := ifd0(uint32(len(ifd0(0))))

	return appendIFD(
		order, block,
		rationalTag(order, 0x829a, 10, 2500),
		rationalTag(order, 0x829d, 28, 10),
		shortTag(order, 0x8827, 400),
		asciiTag(0x9003, "2024:05:01 12:30:00"),
		rationalTag(order, 0x920a, 500, 10),
		asciiTag(0xa434, "Acme 50mm F2"),
	)
}

func jpegWithEXIF(t *testing.T, img image.Image, block []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}

	return insertEXIF(buf.Bytes(), block)
}

func insertEXIF(jpegData []byte, block []byte) []byte {
	payload := append([]byte("Exif\x00\x00"), block...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(payload)+2))
	out = append(out, payload...)

	return append(out, jpegData[2:]...)
}

func pngWithEXIF(t *testing.T, img image.Image, block []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return slices.Insert(buf.Bytes(), pngIHDREnd, pngChunk("eXIf", block)...)
}

func pngChunk(id string, payload []byte) []byte {
	checked := append([]byte(id), payload...)
	out := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))

	return binary.BigEndian.AppendUint32(append(out, checked...), crc32.ChecksumIEEE(checked))
}

func webpWithEXIF(t *testing.T, block []byte) []byte {
	t.Helper()

	out := decodeFixture(t, webpFixture)
	out = append(out, "EXIF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(block)))
	out = append(out, block...)

	if len(block)%2 == 1 {
		out = append(out, 0)
	}

	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))

	return out
}

func tiffWithOrientation(orientation uint16) []byte {
	order := binary.LittleEndian
	build := func(stripOffset uint32) []byte {
		return appendIFD(
			order, tiffHeader(order),
			shortTag(order, 0x0100, 3),
			shortTag(order, 0x0101, 2),
			shortTag(order, 0x0102, 8),
			shortTag(order, 0x0103, 1),
			shortTag(order, 0x0106, 1),
			longTag(order, 0x0111, stripOffset),
			shortTag(order, 0x0112, orientation),
			shortTag(order, 0x0115, 1),
			shortTag(order, 0x0116, 2),
			longTag(order, 0x0117, 6),
		)
	}

	return append(build(uint32(len(build(0)))), 255, 0, 0, 0, 0, 0)
}

func decodeFixture(t *testing.T, encoded string) []byte {
	t.Helper()

	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	return data
}

// markedImage is black with a white top-left pixel.
func markedImage(w int, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	img.SetGray(0, 0, color.Gray{Y: 255})

	return img
}

func requireMarker(t *testing.T, img image.Image, w int, h int, marker image.Point) {
	t.Helper()

	if got := img.Bounds().Size(); got != image.Pt(w, h) {
		t.Fatalf("size = %v, want %dx%d", got, w, h)
	}

	for y := range h {
		for x := range w {
			gray, ok := color.GrayModel.Convert(img.At(x, y)).(color.Gray)
			if !ok {
				t.Fatalf("pixel (%d,%d) does not convert to gray", x, y)
			}

			if bright := gray.Y > 128; bright != (image.Pt(x, y) == marker) {
				t.Fatalf(
					"pixel (%d,%d) luminance = %d, want marker only at %v",
					x, y, gray.Y, marker,
				)
			}
		}
	}
}

func decodePNG(t *testing.T, data []byte) image.Image {
	t.Helper()

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}

	return img
}

func renderPNG(t *testing.T, img *media.Image) []byte {
	t.Helper()

	_, data, err := img.Render(0, media.Transform{}, media.BackgroundDark)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	return data
}

func requireOriented(t *testing.T, path string, w int, h int, marker image.Point) *media.Image {
	t.Helper()

	gotW, gotH, err := media.Dimensions(t.Context(), path)
	if err != nil {
		t.Fatalf("dimensions: %v", err)
	}

	if gotW != w || gotH != h {
		t.Fatalf("dimensions = %dx%d, want %dx%d", gotW, gotH, w, h)
	}

	img, err := media.Load(t.Context(), path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if img.Width != w || img.Height != h {
		t.Fatalf("loaded size = %dx%d, want %dx%d", img.Width, img.Height, w, h)
	}

	requireMarker(t, img.SourceImage, w, h, marker)
	requireMarker(t, decodePNG(t, renderPNG(t, img)), w, h, marker)

	gotW, gotH, thumb, err := media.Thumbnail(t.Context(), path, 64)
	if err != nil {
		t.Fatalf("thumbnail: %v", err)
	}

	if gotW != w || gotH != h {
		t.Fatalf("thumbnail original size = %dx%d, want %dx%d", gotW, gotH, w, h)
	}

	requireMarker(t, decodePNG(t, thumb), w, h, marker)

	return img
}

func TestJPEGOrientationIsApplied(t *testing.T) {
	tests := []struct {
		orientation int
		w, h        int
		marker      image.Point
	}{
		{1, 6, 4, image.Pt(0, 0)},
		{2, 6, 4, image.Pt(5, 0)},
		{3, 6, 4, image.Pt(5, 3)},
		{4, 6, 4, image.Pt(0, 3)},
		{5, 4, 6, image.Pt(0, 0)},
		{6, 4, 6, image.Pt(3, 0)},
		{7, 4, 6, image.Pt(3, 5)},
		{8, 4, 6, image.Pt(0, 5)},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.orientation), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "photo.jpg")

			data := jpegWithEXIF(t, markedImage(6, 4), orientationEXIF(tt.orientation))
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatalf("write jpeg: %v", err)
			}

			img := requireOriented(t, path, tt.w, tt.h, tt.marker)
			if img.EXIF.Orientation != tt.orientation {
				t.Fatalf("EXIF orientation = %d, want %d", img.EXIF.Orientation, tt.orientation)
			}
		})
	}
}

func TestOrientationIsAppliedToOtherContainers(t *testing.T) {
	tests := map[string][]byte{
		"photo.tiff": tiffWithOrientation(6),
		"photo.webp": webpWithEXIF(t, orientationEXIF(6)),
		"photo.png":  pngWithEXIF(t, markedImage(3, 2), orientationEXIF(6)),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatalf("write image: %v", err)
			}

			requireOriented(t, path, 2, 3, image.Pt(1, 0))
		})
	}
}

func TestParseEXIFReadsCameraMetadata(t *testing.T) {
	want := media.EXIF{
		Orientation: 6,
		Make:        "Acme",
		Model:       "Model [31mX100",
		Lens:        "Acme 50mm F2",
		DateTime:    "2024:05:01 12:30:00",
		Exposure:    "1/250s",
		FNumber:     "f/2.8",
		ISO:         400,
		FocalLength: "50mm",
	}
	little, big := cameraEXIF(binary.LittleEndian), cameraEXIF(binary.BigEndian)

	tests := map[string][]byte{
		"tiff little endian": little,
		"tiff big endian":    big,
		"jpeg":               jpegWithEXIF(t, markedImage(6, 4), big),
		"webp":               webpWithEXIF(t, little),
		"webp with prefix":   webpWithEXIF(t, append([]byte("Exif\x00\x00"), little...)),
		"png":                pngWithEXIF(t, markedImage(6, 4), little),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if got := media.ParseEXIF(data); got != want {
				t.Fatalf("ParseEXIF = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseEXIFFormatsExposure(t *testing.T) {
	order := binary.LittleEndian
	tests := []struct {
		num, den uint32
		want     string
	}{
		{2, 1, "2s"},
		{25, 10, "2.5s"},
		{1, 3, "1/3s"},
		{1, 0, ""},
		{0, 1, ""},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d over %d", tt.num, tt.den), func(t *testing.T) {
			head := appendIFD(order, tiffHeader(order), longTag(order, 0x8769, 26))

			block := appendIFD(order, head, rationalTag(order, 0x829a, tt.num, tt.den))
			if got := media.ParseEXIF(block).Exposure; got != tt.want {
				t.Fatalf("exposure = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseEXIFSurvivesMalformedData(t *testing.T) {
	valid := [][]byte{
		cameraEXIF(binary.LittleEndian),
		cameraEXIF(binary.BigEndian),
		jpegWithEXIF(t, markedImage(6, 4), cameraEXIF(binary.BigEndian)),
		webpWithEXIF(t, cameraEXIF(binary.LittleEndian)),
		pngWithEXIF(t, markedImage(6, 4), cameraEXIF(binary.LittleEndian)),
	}

	for _, data := range valid {
		for n := range data {
			media.ParseEXIF(data[:n])

			corrupt := bytes.Clone(data)
			corrupt[n] = 0xff
			media.ParseEXIF(corrupt)
		}
	}

	order := binary.LittleEndian
	empty := map[string][]byte{
		"nil":                 nil,
		"text":                []byte("not an image at all"),
		"ifd offset past end": []byte("II*\x00\xff\xff\xff\xff"),
		"value past end": appendIFD(order, tiffHeader(order), tiffTag{
			id: 0x010f, kind: tiffASCII, count: 0xffffffff, value: []byte{0xff, 0xff, 0xff, 0xff},
		}),
		"exif ifd points at itself": appendIFD(order, tiffHeader(order), longTag(order, 0x8769, 8)),
		"orientation out of range":  orientationEXIF(9),
	}

	for name, data := range empty {
		t.Run(name, func(t *testing.T) {
			if got := media.ParseEXIF(data); got != (media.EXIF{}) {
				t.Fatalf("ParseEXIF = %+v, want zero value", got)
			}
		})
	}
}
