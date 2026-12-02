package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

var (
	ErrNoImages    = errors.New("no supported images found")
	ErrUnsupported = errors.New("unsupported image format")
)

// Image holds a decoded image ready for Kitty graphics upload.
type Image struct {
	Path     string
	Width    int
	Height   int
	Format   string
	FileSize int64
	PNGBytes []byte
}

func IsSupportedExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff":
		return true
	default:
		return false
	}
}

// Discover resolves file and directory arguments into an ordered list of image
// paths and the starting index. When a single file is passed and
// includeSiblings is true, natural-sorted sibling images in the same directory
// are included so gallery navigation works immediately.
func Discover(paths []string, includeSiblings bool) ([]string, int, error) {
	if len(paths) == 0 {
		return nil, 0, ErrNoImages
	}

	if len(paths) == 1 {
		abs, err := filepath.Abs(paths[0])
		if err != nil {
			return nil, 0, fmt.Errorf("resolve path %q: %w", paths[0], err)
		}

		info, err := os.Stat(abs)
		if err != nil {
			return nil, 0, fmt.Errorf("stat %q: %w", paths[0], err)
		}

		if !info.IsDir() {
			if !includeSiblings {
				return []string{abs}, 0, nil
			}

			siblings, err := listDirImages(filepath.Dir(abs))
			if err != nil {
				return []string{abs}, 0, nil
			}

			idx := slices.Index(siblings, abs)
			if idx < 0 {
				return []string{abs}, 0, nil
			}

			return siblings, idx, nil
		}

		imgs, err := listDirImages(abs)
		if err != nil {
			return nil, 0, err
		}

		if len(imgs) == 0 {
			return nil, 0, fmt.Errorf("%w in %s", ErrNoImages, paths[0])
		}

		return imgs, 0, nil
	}

	seen := make(map[string]struct{}, len(paths))
	result := make([]string, 0, len(paths))

	addUnique := func(p string) {
		if _, ok := seen[p]; ok {
			return
		}

		seen[p] = struct{}{}
		result = append(result, p)
	}

	for _, raw := range paths {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("resolve path %q: %w", raw, err)
		}

		info, err := os.Stat(abs)
		if err != nil {
			return nil, 0, fmt.Errorf("stat %q: %w", raw, err)
		}

		if info.IsDir() {
			imgs, err := listDirImages(abs)
			if err != nil {
				return nil, 0, err
			}

			for _, img := range imgs {
				addUnique(img)
			}

			continue
		}

		addUnique(abs)
	}

	if len(result) == 0 {
		return nil, 0, ErrNoImages
	}

	return result, 0, nil
}

// Dimensions reads only the image header to return pixel width and height.
func Dimensions(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, fmt.Errorf("decode header %q: %w", path, err)
	}

	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, fmt.Errorf("%w: invalid dimensions %dx%d", ErrUnsupported, cfg.Width, cfg.Height)
	}

	return cfg.Width, cfg.Height, nil
}

// Load reads and decodes an image file, producing PNG bytes suitable for Kitty
// f=100 transmission. Valid PNG files are passed through without re-encoding.
func Load(path string) (*Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode header %q: %w", path, err)
	}

	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("%w: invalid dimensions %dx%d", ErrUnsupported, cfg.Width, cfg.Height)
	}

	pngBytes := data
	if format != "png" {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode image %q: %w", path, err)
		}

		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, fmt.Errorf("encode png %q: %w", path, err)
		}

		pngBytes = buf.Bytes()
	}

	return &Image{
		Path:     path,
		Width:    cfg.Width,
		Height:   cfg.Height,
		Format:   strings.ToUpper(format),
		FileSize: int64(len(data)),
		PNGBytes: pngBytes,
	}, nil
}

// Thumbnail decodes an image of any supported format, scales it down to fit
// within maxDim pixels on its longest side without upscaling, and encodes it
// as a compact PNG alongside the original image dimensions.
func Thumbnail(path string, maxDim int) (int, int, []byte, error) {
	if maxDim <= 0 {
		return 0, 0, nil, fmt.Errorf("invalid thumbnail size %d", maxDim)
	}

	f, err := os.Open(path)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("decode image %q: %w", path, err)
	}

	bounds := img.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()
	if origW <= 0 || origH <= 0 {
		return 0, 0, nil, fmt.Errorf("%w: invalid dimensions %dx%d", ErrUnsupported, origW, origH)
	}

	out := img
	if origW > maxDim || origH > maxDim {
		scale := math.Min(float64(maxDim)/float64(origW), float64(maxDim)/float64(origH))
		dstW := max(1, int(math.Round(float64(origW)*scale)))
		dstH := max(1, int(math.Round(float64(origH)*scale)))
		dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
		draw.BiLinear.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)
		out = dst
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, out); err != nil {
		return 0, 0, nil, fmt.Errorf("encode thumbnail %q: %w", path, err)
	}

	return origW, origH, buf.Bytes(), nil
}

// NaturalCompare compares strings treating embedded unsigned integers
// numerically (case-insensitive for letters, tie-breaking by raw string).
func NaturalCompare(a, b string) int {
	ai, bi := 0, 0
	al, bl := len(a), len(b)

	for ai < al && bi < bl {
		ac, bc := a[ai], b[bi]
		if isDigit(ac) && isDigit(bc) {
			aStart, bStart := ai, bi
			for ai < al && isDigit(a[ai]) {
				ai++
			}
			for bi < bl && isDigit(b[bi]) {
				bi++
			}

			if cmp := compareNumericRun(a[aStart:ai], b[bStart:bi]); cmp != 0 {
				return cmp
			}

			continue
		}

		la, lb := toLowerASCII(ac), toLowerASCII(bc)
		if la != lb {
			if la < lb {
				return -1
			}

			return 1
		}

		ai++
		bi++
	}

	if ai < al {
		return 1
	}

	if bi < bl {
		return -1
	}

	return strings.Compare(a, b)
}

func listDirImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read directory %q: %w", dir, err)
	}

	imgs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if !IsSupportedExtension(name) {
			continue
		}

		imgs = append(imgs, filepath.Join(dir, name))
	}

	slices.SortFunc(imgs, func(a, b string) int {
		return NaturalCompare(filepath.Base(a), filepath.Base(b))
	})

	return imgs, nil
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}

	return b
}

func compareNumericRun(a, b string) int {
	ta := strings.TrimLeft(a, "0")
	tb := strings.TrimLeft(b, "0")

	if len(ta) != len(tb) {
		if len(ta) < len(tb) {
			return -1
		}

		return 1
	}

	if cmp := strings.Compare(ta, tb); cmp != 0 {
		return cmp
	}

	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}

		return 1
	}

	return 0
}
