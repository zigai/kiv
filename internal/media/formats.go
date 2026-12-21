package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"iter"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"  // register decoder
	_ "golang.org/x/image/tiff" // register decoder
	_ "golang.org/x/image/webp" // register decoder
)

const (
	formatPNG  = "PNG"
	formatJPEG = "JPEG"
	formatGIF  = "GIF"
	formatWebP = "WEBP"
	formatICO  = "ICO"
	formatSVG  = "SVG"
	formatAVIF = "AVIF"
	formatHEIC = "HEIC"
	formatHEIF = "HEIF"

	riffHeaderSize      = 12
	riffChunkHeaderSize = 8
	riffFormOffset      = 8

	ftypBrandOffset = 8
	ftypBrandSize   = 4
)

var jpegSignature = []byte{jpegMarkerPrefix, jpegSOI, jpegMarkerPrefix}

type source struct {
	file   string // absolute path on disk; empty for in-memory data
	data   []byte
	format string
}

//exhaustruct:optional
type picture struct {
	still           image.Image
	png             []byte // PNG encoding of still, when the decoder already has one
	colorModel      string
	frames          []Frame
	loopCount       int
	exif            EXIF
	opaque          bool
	hasAlpha        bool
	decodeAnimFrame func(int) (image.Image, error)
	closeFn         func()
}

func IsSupportedExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff",
		".svg", ".avif", ".heic", ".heif", ".ico":
		return true
	default:
		return false
	}
}

func newSource(path string, data []byte) (source, error) {
	format := detectFormat(path, data)
	if format == "" {
		if path == "" {
			return source{}, ErrUnsupported
		}

		return source{}, fmt.Errorf("%w: %q", ErrUnsupported, path)
	}

	return source{file: "", data: data, format: format}, nil
}

func detectFormat(path string, data []byte) string {
	// A 256-byte ftyp box starts with the ICO signature, so it is ruled out first.
	if format := isoBMFFFormat(data); format != "" {
		return format
	}

	if isICO(data) {
		return formatICO
	}

	if bytes.HasPrefix(data, pngSignature) {
		return formatPNG
	}

	if bytes.HasPrefix(data, jpegSignature) {
		return formatJPEG
	}

	// The name is set even when a known format has a corrupt header.
	if _, name, _ := image.DecodeConfig(bytes.NewReader(data)); name != "" {
		return strings.ToUpper(name)
	}

	if isSVG(data) {
		return formatSVG
	}

	switch strings.ToLower(filepath.Ext(path)) {
	case ".svg":
		return formatSVG
	case ".avif":
		return formatAVIF
	case ".heic":
		return formatHEIC
	case ".heif":
		return formatHEIF
	default:
		return ""
	}
}

func (s source) dimensions(ctx context.Context) (int, int, error) {
	switch s.format {
	case formatICO:
		return icoDimensions(io.NewSectionReader(bytes.NewReader(s.data), 0, int64(len(s.data))))
	case formatSVG:
		return svgDimensions(ctx, s)
	case formatAVIF, formatHEIC, formatHEIF:
		return isoBMFFDimensions(ctx, s)
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(s.data))
	if err != nil {
		return 0, 0, fmt.Errorf("decode config: %w", err)
	}

	if err := checkDimensions(cfg.Width, cfg.Height); err != nil {
		return 0, 0, err
	}

	w, h := orientationTransform(ParseEXIF(s.data).Orientation).Dimensions(cfg.Width, cfg.Height)

	return w, h, nil
}

func (s source) decode(ctx context.Context, maxFrames int) (picture, error) {
	pic, err := s.decodeUnoriented(ctx, maxFrames)
	if err != nil {
		return picture{}, err
	}

	bounds := pic.still.Bounds()
	if err := checkDimensions(bounds.Dx(), bounds.Dy()); err != nil {
		return picture{}, err
	}

	if pic.colorModel == "" {
		pic.colorModel = colorModelName(pic.still)
	}

	switch s.format {
	case formatAVIF, formatHEIC, formatHEIF:
		// The converter already applied the container's rotation, which takes
		// precedence over the EXIF orientation it copies into the PNG.
		if len(pic.png) > 0 {
			pic.exif = ParseEXIF(pic.png)
		}

		return pic, nil
	}

	pic.exif = ParseEXIF(s.data)

	tr := orientationTransform(pic.exif.Orientation)
	if tr.IsIdentity() {
		return pic, nil
	}

	pic.png = nil
	for i := range pic.frames {
		pic.frames[i].Image = ApplyTransform(pic.frames[i].Image, tr)
	}

	if len(pic.frames) > 0 {
		pic.still = pic.frames[0].Image
	} else {
		pic.still = ApplyTransform(pic.still, tr)
	}

	return pic, nil
}

func (s source) decodeUnoriented(ctx context.Context, maxFrames int) (picture, error) {
	switch s.format {
	case formatICO:
		img, err := decodeICO(s.data)

		return picture{still: img}, err
	case formatJPEG:
		return decodeJPEG(s.data)
	case formatGIF:
		return decodeGIF(s.data, maxFrames)
	case formatSVG:
		return decodeConverted(rasterizeSVG(ctx, s))
	case formatAVIF:
		return s.decodeAVIF(ctx, maxFrames)
	case formatHEIC, formatHEIF:
		return decodeConverted(convertISOBMFF(ctx, s))
	case formatWebP:
		if anim, ok := parseWebPAnimation(s.data); ok {
			return decodeAnimatedWebP(ctx, s.data, anim, maxFrames)
		}
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(s.data))
	if err != nil {
		return picture{}, fmt.Errorf("decode header: %w", err)
	}

	if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
		return picture{}, err
	}

	img, _, err := image.Decode(bytes.NewReader(s.data))
	if err != nil {
		return picture{}, fmt.Errorf("decode pixels: %w", err)
	}

	pic := picture{still: img}
	if s.format == formatPNG {
		pic.png = s.data
	}

	return pic, nil
}

func (s source) decodeAVIF(ctx context.Context, maxFrames int) (picture, error) {
	if pic, ok, err := decodeLibAVIF(s.data, maxFrames); ok {
		return pic, err
	}

	if maxFrames > 1 {
		if seq, ok := parseAVIFSequence(s.data); ok {
			pic, err := decodeAnimatedAVIF(ctx, s, seq, maxFrames)
			// The still path can show the first frame with whichever
			// converter is installed.
			if !errors.Is(err, ErrNoConverter) {
				return pic, err
			}
		}
	}

	return decodeConverted(convertISOBMFF(ctx, s))
}

func decodeStdJPEG(data []byte) (picture, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode header: %w", err)
	}

	if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
		return picture{}, err
	}

	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode pixels: %w", err)
	}

	return picture{still: img, opaque: true}, nil
}

func decodeConverted(pngBytes []byte, err error) (picture, error) {
	if err != nil {
		return picture{}, err
	}

	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return picture{}, fmt.Errorf("decode converted png: %w", err)
	}

	return picture{still: img, png: pngBytes}, nil
}

func isoBMFFFormat(data []byte) string {
	if len(data) < ftypBrandOffset+ftypBrandSize || string(data[4:ftypBrandOffset]) != "ftyp" {
		return ""
	}

	boxSize := min(int(binary.BigEndian.Uint32(data)), len(data))
	format := ""

	for off := ftypBrandOffset; off+ftypBrandSize <= boxSize; off += ftypBrandSize {
		switch string(data[off : off+ftypBrandSize]) {
		case "avif", "avis":
			return formatAVIF
		case "heic", "heix", "hevc", "hevx":
			return formatHEIC
		case "mif1":
			format = formatHEIF
		}
	}

	return format
}

func isoBMFFDimensions(ctx context.Context, s source) (int, int, error) {
	if s.format == formatAVIF {
		if w, h, ok, err := avifDimensionsNative(s); ok {
			return w, h, err
		}
	}

	var out bytes.Buffer

	err := runConverter(ctx, s, &out, converter{
		name: "magick",
		args: []string{"identify", "-ping", "-format", "%w %h", magickInput(s.format, "[0]")},
	})
	if err == nil {
		var w, h int
		if _, err := fmt.Sscan(out.String(), &w, &h); err == nil && w > 0 && h > 0 {
			return w, h, nil
		}
	}

	pngBytes, err := convertISOBMFF(ctx, s)
	if err != nil {
		return 0, 0, err
	}

	return pngDimensions(bytes.NewReader(pngBytes))
}

func convertISOBMFF(ctx context.Context, s source) ([]byte, error) {
	var out bytes.Buffer

	err := runConverter(
		ctx,
		s,
		&out,
		converter{name: "magick", args: []string{magickInput(s.format, "[0]"), "png:-"}},
		converter{name: "ffmpeg", args: []string{
			// The HEIF demuxer seeks, which a bare pipe cannot do.
			"-v", "error", "-i", "cache:pipe:0",
			"-frames:v", "1", "-f", "image2pipe", "-vcodec", "png", "-",
		}},
	)
	if err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

func pngDimensions(r io.Reader) (int, int, error) {
	cfg, err := png.DecodeConfig(r)
	if err != nil {
		return 0, 0, fmt.Errorf("decode png header: %w", err)
	}

	return cfg.Width, cfg.Height, nil
}

func checkDimensions(w int, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: invalid dimensions %dx%d", ErrUnsupported, w, h)
	}

	return nil
}

func isWebP(data []byte) bool {
	return len(data) >= riffHeaderSize &&
		string(data[:4]) == "RIFF" &&
		string(data[riffFormOffset:riffHeaderSize]) == "WEBP"
}

func webpChunks(data []byte) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		rest := data[riffHeaderSize:]
		for len(rest) >= riffChunkHeaderSize {
			id := string(rest[:4])
			size := uint64(binary.LittleEndian.Uint32(rest[4:]))
			rest = rest[riffChunkHeaderSize:]

			if size > uint64(len(rest)) {
				return
			}

			if !yield(id, rest[:size]) {
				return
			}

			padded := min(size+size%2, uint64(len(rest)))
			rest = rest[padded:]
		}
	}
}

func colorModelName(img image.Image) string {
	switch img.(type) {
	case *image.RGBA:
		return "RGBA (8-bit)"
	case *image.NRGBA:
		return "NRGBA (8-bit)"
	case *image.RGBA64:
		return "RGBA (16-bit)"
	case *image.NRGBA64:
		return "NRGBA (16-bit)"
	case *image.Gray:
		return "Gray"
	case *image.Gray16:
		return "Gray (16-bit)"
	case *image.YCbCr:
		return "YCbCr"
	case *image.NYCbCrA:
		return "NYCbCrA"
	case *image.CMYK:
		return "CMYK"
	case *image.Paletted:
		return "Paletted"
	default:
		return "Unknown"
	}
}
