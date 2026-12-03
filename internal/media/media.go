package media

import (
	"bytes"
	"context"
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
	SourceImage image.Image // nil when pixels are decoded on demand; use FrameImage
	LoopCount   int         // total number of plays; 0 = infinite

	decodeStill func() (image.Image, error)

	framePNGMu sync.Mutex // guards PNGBytes and Frames[i].PNGBytes
	PNGBytes   []byte     // untransformed still PNG; Render fills it on first use, so read it there
	Frames     []Frame    // set only for animated images
}

// Dimensions returns the pixel width and height after EXIF orientation. SVG
// files report the size they are rasterized at.
func Dimensions(ctx context.Context, path string) (int, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, fmt.Errorf("decode header %q: %w", path, err)
	}

	w, h, err := probeDimensions(ctx, path)
	if errors.Is(err, errNeedsWholeFile) {
		src, readErr := readSource(path)
		if readErr != nil {
			return 0, 0, readErr
		}

		w, h, err = src.dimensions(ctx)
	}

	if err != nil {
		return 0, 0, fmt.Errorf("decode header %q: %w", path, err)
	}

	return w, h, nil
}

// DimensionsBytes is [Dimensions] for in-memory image data.
func DimensionsBytes(ctx context.Context, data []byte) (int, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, fmt.Errorf("decode header: %w", err)
	}

	src, err := newSource("", data)
	if err != nil {
		return 0, 0, err
	}

	w, h, err := src.dimensions(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("decode header: %w", err)
	}

	return w, h, nil
}

// Load reads and decodes an image file. [Image.Render] produces PNG bytes
// suitable for Kitty f=100 transmission. PNG files that need no EXIF rotation
// keep their original bytes, and their pixels are decoded on first use.
func Load(ctx context.Context, path string) (*Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("load %q: %w", path, err)
	}

	src, err := readSource(path)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", path, err)
	}

	img, err := src.load(ctx, path)
	if err != nil {
		return nil, err
	}

	img.ModTime = info.ModTime()

	return img, nil
}

// LoadBytes is [Load] for in-memory image data. displayPath becomes Image.Path
// and its extension identifies formats that the content does not.
func LoadBytes(ctx context.Context, displayPath string, data []byte) (*Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("load %q: %w", displayPath, err)
	}

	src, err := newSource(displayPath, data)
	if err != nil {
		return nil, err
	}

	return src.load(ctx, displayPath)
}

// Thumbnail decodes an image of any supported format, scales it down to fit
// within maxDim pixels on its longest side without upscaling, and encodes it
// as a compact PNG alongside the original image dimensions.
func Thumbnail(ctx context.Context, path string, maxDim int) (int, int, []byte, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, nil, fmt.Errorf("thumbnail %q: %w", path, err)
	}

	src, err := readSource(path)
	if err != nil {
		return 0, 0, nil, err
	}

	w, h, pngBytes, err := src.thumbnail(ctx, maxDim)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("thumbnail %q: %w", path, err)
	}

	return w, h, pngBytes, nil
}

// ThumbnailBytes is [Thumbnail] for in-memory image data.
func ThumbnailBytes(ctx context.Context, data []byte, maxDim int) (int, int, []byte, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, nil, fmt.Errorf("thumbnail: %w", err)
	}

	src, err := newSource("", data)
	if err != nil {
		return 0, 0, nil, err
	}

	return src.thumbnail(ctx, maxDim)
}

func readSource(path string) (source, error) {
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

func (s source) load(ctx context.Context, displayPath string) (*Image, error) {
	if img, ok := s.lazyPNG(displayPath); ok {
		return img, nil
	}

	pic, err := s.decode(ctx, MaxAnimationFrames)
	if err != nil {
		return nil, fmt.Errorf("decode image %q: %w", displayPath, err)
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
		PNGBytes:    pic.png,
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

func (s source) thumbnail(ctx context.Context, maxDim int) (int, int, []byte, error) {
	if maxDim <= 0 {
		return 0, 0, nil, fmt.Errorf("%w %d", ErrInvalidSize, maxDim)
	}

	pic, err := s.decode(ctx, 1)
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
		out = downscaleThumbnail(out, dstW, dstH)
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
