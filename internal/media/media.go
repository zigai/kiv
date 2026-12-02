package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/image/draw"
)

var (
	ErrNoImages    = errors.New("no supported images found")
	ErrUnsupported = errors.New("unsupported image format")
	ErrInvalidSize = errors.New("invalid thumbnail size")
)

// Image holds a decoded, auto-oriented image ready for Kitty graphics upload.
// Width and Height describe the pixels after EXIF orientation.
type Image struct {
	Path        string
	Width       int
	Height      int
	Format      string
	FileSize    int64
	ModTime     time.Time // zero for images loaded from bytes
	ColorModel  string    // pixel format of the source, such as "YCbCr"
	HasAlpha    bool      // some pixels may not be fully opaque; PNG alpha channels are not scanned
	EXIF        EXIF
	PNGBytes    []byte      // untransformed PNG; frame 0 for animations
	SourceImage image.Image // nil when pixels are decoded on demand; use FrameImage
	Frames      []Frame     // set only for animated images
	LoopCount   int         // total number of plays; 0 = infinite

	decodeStill func() (image.Image, error)
	framePNGMu  sync.Mutex
}

// Dimensions returns the pixel width and height after EXIF orientation. SVG
// files report the size they are rasterized at.
func Dimensions(path string) (int, int, error) {
	w, h, err := probeDimensions(path)
	if errors.Is(err, errNeedsWholeFile) {
		src, openErr := openSource(path)
		if openErr != nil {
			return 0, 0, openErr
		}

		w, h, err = src.dimensions()
	}

	if err != nil {
		return 0, 0, fmt.Errorf("decode header %q: %w", path, err)
	}

	return w, h, nil
}

// DimensionsBytes is [Dimensions] for in-memory image data.
func DimensionsBytes(data []byte) (int, int, error) {
	src, err := newSource("", data)
	if err != nil {
		return 0, 0, err
	}

	w, h, err := src.dimensions()
	if err != nil {
		return 0, 0, fmt.Errorf("decode header: %w", err)
	}

	return w, h, nil
}

// Load reads and decodes an image file, producing PNG bytes suitable for Kitty
// f=100 transmission. PNG files that need no EXIF rotation are passed through
// without re-encoding, and their pixels are decoded on first use.
func Load(path string) (*Image, error) {
	src, err := openSource(path)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", path, err)
	}

	img, err := src.load(path)
	if err != nil {
		return nil, err
	}

	img.ModTime = info.ModTime()

	return img, nil
}

// LoadBytes is [Load] for in-memory image data. displayPath becomes Image.Path
// and its extension identifies formats that the content does not.
func LoadBytes(displayPath string, data []byte) (*Image, error) {
	src, err := newSource(displayPath, data)
	if err != nil {
		return nil, err
	}

	return src.load(displayPath)
}

// Thumbnail decodes an image of any supported format, scales it down to fit
// within maxDim pixels on its longest side without upscaling, and encodes it
// as a compact PNG alongside the original image dimensions.
func Thumbnail(path string, maxDim int) (int, int, []byte, error) {
	src, err := openSource(path)
	if err != nil {
		return 0, 0, nil, err
	}

	w, h, pngBytes, err := src.thumbnail(maxDim)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("thumbnail %q: %w", path, err)
	}

	return w, h, pngBytes, nil
}

// ThumbnailBytes is [Thumbnail] for in-memory image data.
func ThumbnailBytes(data []byte, maxDim int) (int, int, []byte, error) {
	src, err := newSource("", data)
	if err != nil {
		return 0, 0, nil, err
	}

	return src.thumbnail(maxDim)
}

func openSource(path string) (source, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return source{}, fmt.Errorf("read %q: %w", path, err)
	}

	src, err := newSource(path, data)
	if err != nil {
		return source{}, err
	}

	src.file, err = filepath.Abs(path)
	if err != nil {
		return source{}, fmt.Errorf("resolve path %q: %w", path, err)
	}

	return src, nil
}

func (s source) load(displayPath string) (*Image, error) {
	if img, ok := s.lazyPNG(displayPath); ok {
		return img, nil
	}

	pic, err := s.decode(MaxAnimationFrames)
	if err != nil {
		return nil, fmt.Errorf("decode image %q: %w", displayPath, err)
	}

	pngBytes := pic.png
	if pngBytes == nil {
		pngBytes, err = encodePNG(pic.still, png.BestSpeed)
		if err != nil {
			return nil, fmt.Errorf("encode %q: %w", displayPath, err)
		}
	}

	hasAlpha := !isOpaque(pic.still) || slices.ContainsFunc(pic.frames, func(f Frame) bool {
		return !isOpaque(f.Image)
	})
	bounds := pic.still.Bounds()

	return &Image{
		Path:        displayPath,
		Width:       bounds.Dx(),
		Height:      bounds.Dy(),
		Format:      s.format,
		FileSize:    int64(len(s.data)),
		ModTime:     time.Time{},
		ColorModel:  pic.colorModel,
		HasAlpha:    hasAlpha,
		EXIF:        pic.exif,
		PNGBytes:    pngBytes,
		SourceImage: pic.still,
		Frames:      pic.frames,
		LoopCount:   pic.loopCount,
		decodeStill: nil,
		framePNGMu:  sync.Mutex{},
	}, nil
}

func (s source) lazyPNG(displayPath string) (*Image, bool) {
	if s.format != formatPNG {
		return nil, false
	}

	exif := ParseEXIF(s.data)
	if !orientationTransform(exif.Orientation).IsIdentity() {
		return nil, false
	}

	// Damaged or unusual files get a full decode, so errors still surface here.
	info, ok := inspectPNG(s.data)
	if !ok {
		return nil, false
	}

	return &Image{
		Path:        displayPath,
		Width:       info.width,
		Height:      info.height,
		Format:      s.format,
		FileSize:    int64(len(s.data)),
		ModTime:     time.Time{},
		ColorModel:  info.colorModel,
		HasAlpha:    info.hasAlpha,
		EXIF:        exif,
		PNGBytes:    s.data,
		SourceImage: nil,
		Frames:      nil,
		LoopCount:   0,
		decodeStill: lazyPNGDecoder(s.data),
		framePNGMu:  sync.Mutex{},
	}, true
}

func (s source) thumbnail(maxDim int) (int, int, []byte, error) {
	if maxDim <= 0 {
		return 0, 0, nil, fmt.Errorf("%w %d", ErrInvalidSize, maxDim)
	}

	pic, err := s.decode(1)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("decode image: %w", err)
	}

	out := pic.still
	bounds := out.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()

	if longest := max(origW, origH); longest > maxDim {
		scale := float64(maxDim) / float64(longest)
		dstW := max(1, int(math.Round(float64(origW)*scale)))
		dstH := max(1, int(math.Round(float64(origH)*scale)))
		dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
		draw.BiLinear.Scale(dst, dst.Bounds(), out, bounds, draw.Over, nil)
		out = dst
	}

	pngBytes, err := encodePNG(out, png.DefaultCompression)
	if err != nil {
		return 0, 0, nil, err
	}

	return origW, origH, pngBytes, nil
}

func encodePNG(img image.Image, level png.CompressionLevel) ([]byte, error) {
	switch img.(type) {
	case *image.RGBA, *image.NRGBA, *image.RGBA64, *image.NRGBA64,
		*image.Gray, *image.Gray16, *image.Paletted:
	default:
		// The encoder reads other types, such as the YCbCr of every JPEG, through
		// one allocating At call per pixel and writes them with 16-bit channels.
		img = toNRGBA(img)
	}

	var buf bytes.Buffer

	enc := png.Encoder{CompressionLevel: level, BufferPool: &pngBufferPool}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}

	return buf.Bytes(), nil
}
