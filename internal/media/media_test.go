package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/media"
)

func writePNG(t *testing.T, path string, w int, h int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 10, B: 20, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	return buf.Bytes()
}

func writeJPEG(t *testing.T, path string, w int, h int) {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 10, G: 200, B: 30, A: 255})

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write jpeg: %v", err)
	}
}

func TestDiscoverDirectoryNaturalSort(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "frame10.png"), 4, 4)
	writePNG(t, filepath.Join(dir, "frame2.png"), 4, 4)
	writeJPEG(t, filepath.Join(dir, "frame1.JPG"), 4, 4)

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatalf("write notes: %v", err)
	}

	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	paths, idx, err := media.Discover(
		t.Context(),
		[]string{dir},
		media.DiscoverOptions{IncludeSiblings: true},
	)
	if err != nil {
		t.Fatalf("discover dir: %v", err)
	}

	if idx != 0 {
		t.Fatalf("initial index = %d, want 0", idx)
	}

	got := make([]string, len(paths))
	for i, p := range paths {
		got[i] = filepath.Base(p)
	}

	want := []string{"frame1.JPG", "frame2.png", "frame10.png"}
	if !slices.Equal(got, want) {
		t.Fatalf("discovered = %v, want %v", got, want)
	}
}

func TestDiscoverSingleFileSiblingsAndNoGallery(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.png")
	b := filepath.Join(dir, "b.png")
	c := filepath.Join(dir, "c.png")

	writePNG(t, a, 2, 2)
	writePNG(t, b, 2, 2)
	writePNG(t, c, 2, 2)

	paths, idx, err := media.Discover(
		t.Context(),
		[]string{b},
		media.DiscoverOptions{IncludeSiblings: true},
	)
	if err != nil {
		t.Fatalf("discover with siblings: %v", err)
	}

	if len(paths) != 3 || idx != 1 || paths[idx] != b {
		t.Fatalf("got paths=%v idx=%d, want 3 paths with idx=1 (%s)", paths, idx, b)
	}

	solo, idx, err := media.Discover(t.Context(), []string{b}, media.DiscoverOptions{})
	if err != nil {
		t.Fatalf("discover solo: %v", err)
	}

	if len(solo) != 1 || idx != 0 || solo[0] != b {
		t.Fatalf("got solo=%v idx=%d, want [%s] idx=0", solo, idx, b)
	}
}

func TestDiscoverMultipleExplicitPreservesOrderAndDeduplicates(t *testing.T) {
	dir := t.TempDir()
	after := filepath.Join(dir, "z_after.png")
	before := filepath.Join(dir, "a_before.png")

	writePNG(t, after, 2, 2)
	writePNG(t, before, 2, 2)

	paths, idx, err := media.Discover(t.Context(),
		[]string{after, before, after},
		media.DiscoverOptions{IncludeSiblings: true})
	if err != nil {
		t.Fatalf("discover explicit: %v", err)
	}

	if idx != 0 || !slices.Equal(paths, []string{after, before}) {
		t.Fatalf("got paths=%v idx=%d, want [%s %s] idx=0", paths, idx, after, before)
	}
}

func TestDiscoverErrorsOnEmptyDirOrMissingPath(t *testing.T) {
	emptyDir := t.TempDir()
	if _, _, err := media.Discover(t.Context(),
		[]string{emptyDir},
		media.DiscoverOptions{IncludeSiblings: true}); err == nil {
		t.Fatal("expected error for empty directory")
	}

	if _, _, err := media.Discover(t.Context(),
		[]string{filepath.Join(emptyDir, "missing.png")},
		media.DiscoverOptions{IncludeSiblings: true}); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func writeSized(t *testing.T, path string, size int, modTime time.Time) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}

	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("set mtime: %v", err)
	}
}

func relativePaths(t *testing.T, dir string, paths []string) []string {
	t.Helper()

	rel := make([]string, len(paths))
	for i, path := range paths {
		var err error
		if rel[i], err = filepath.Rel(dir, path); err != nil {
			t.Fatalf("relative path: %v", err)
		}
	}

	return rel
}

func TestDiscoverSortModes(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	writeSized(t, filepath.Join(dir, "a1.png"), 10, base)
	writeSized(t, filepath.Join(dir, "a2.png"), 30, base.Add(time.Hour))
	writeSized(t, filepath.Join(dir, "a10.png"), 30, base.Add(2*time.Hour))
	writeSized(t, filepath.Join(dir, "b.png"), 20, base.Add(time.Hour))

	tests := map[string]struct {
		sort    media.SortMode
		reverse bool
		want    []string
	}{
		"name":          {media.SortName, false, []string{"a1.png", "a2.png", "a10.png", "b.png"}},
		"name reverse":  {media.SortName, true, []string{"b.png", "a10.png", "a2.png", "a1.png"}},
		"mtime":         {media.SortMtime, false, []string{"a10.png", "a2.png", "b.png", "a1.png"}},
		"mtime reverse": {media.SortMtime, true, []string{"a1.png", "b.png", "a2.png", "a10.png"}},
		"size":          {media.SortSize, false, []string{"a2.png", "a10.png", "b.png", "a1.png"}},
		"size reverse":  {media.SortSize, true, []string{"a1.png", "b.png", "a10.png", "a2.png"}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			opts := media.DiscoverOptions{IncludeSiblings: true, Sort: tt.sort, Reverse: tt.reverse}

			paths, _, err := media.Discover(t.Context(), []string{dir}, opts)
			if err != nil {
				t.Fatalf("discover directory: %v", err)
			}

			if got := relativePaths(t, dir, paths); !slices.Equal(got, tt.want) {
				t.Fatalf("directory order = %v, want %v", got, tt.want)
			}

			requested := filepath.Join(dir, "b.png")

			paths, idx, err := media.Discover(t.Context(), []string{requested}, opts)
			if err != nil {
				t.Fatalf("discover siblings: %v", err)
			}

			if got := relativePaths(
				t,
				dir,
				paths,
			); !slices.Equal(got, tt.want) ||
				paths[idx] != requested {
				t.Fatalf("siblings = %v idx %d, want %v at b.png", got, idx, tt.want)
			}
		})
	}
}

func TestDiscoverSortsExplicitFilesOnRequest(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	b, a, c := filepath.Join(dir, "b.png"), filepath.Join(dir, "a.png"), filepath.Join(dir, "c.png")
	writeSized(t, b, 10, base)
	writeSized(t, a, 20, base.Add(2*time.Hour))
	writeSized(t, c, 30, base.Add(time.Hour))

	tests := map[string]struct {
		opts media.DiscoverOptions
		want []string
	}{
		"default": {media.DiscoverOptions{}, []string{b, a, c}},
		"none":    {media.DiscoverOptions{Sort: media.SortNone}, []string{b, a, c}},
		"none reverse": {
			media.DiscoverOptions{Sort: media.SortNone, Reverse: true},
			[]string{c, a, b},
		},
		"name reverse": {media.DiscoverOptions{Reverse: true}, []string{c, b, a}},
		"mtime":        {media.DiscoverOptions{Sort: media.SortMtime}, []string{a, c, b}},
		"size":         {media.DiscoverOptions{Sort: media.SortSize}, []string{c, a, b}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _, err := media.Discover(t.Context(), []string{b, a, c}, tt.opts)
			if err != nil {
				t.Fatalf("discover: %v", err)
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("order = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDiscoverRecursive(t *testing.T) {
	dir := t.TempDir()

	now := time.Now()
	names := []string{
		"top.png",
		"set2/x.png",
		"set10/x.png",
		"set2/deep/y.svg",
		".hidden/z.png",
		"set2/n.txt",
	}

	for _, name := range names {
		writeSized(t, filepath.Join(dir, name), 1, now)
	}

	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	want := []string{"set2/deep/y.svg", "set2/x.png", "set10/x.png", "top.png"}

	for _, root := range []string{dir, link} {
		paths, _, err := media.Discover(
			t.Context(),
			[]string{root},
			media.DiscoverOptions{Recursive: true},
		)
		if err != nil {
			t.Fatalf("discover recursive: %v", err)
		}

		if got := relativePaths(t, root, paths); !slices.Equal(got, want) {
			t.Fatalf("recursive = %v, want %v", got, want)
		}
	}

	top := filepath.Join(dir, "top.png")

	paths, idx, err := media.Discover(
		t.Context(),
		[]string{top},
		media.DiscoverOptions{IncludeSiblings: true},
	)
	if err != nil {
		t.Fatalf("discover siblings: %v", err)
	}

	if idx != 0 || !slices.Equal(paths, []string{top}) {
		t.Fatalf("siblings = %v, want only %s without Recursive", paths, top)
	}
}

func TestParseSortMode(t *testing.T) {
	for name, want := range map[string]media.SortMode{
		"name": media.SortName, "mtime": media.SortMtime, "size": media.SortSize, "none": media.SortNone,
	} {
		if got, err := media.ParseSortMode(name); err != nil || got != want {
			t.Errorf("ParseSortMode(%q) = %v, %v, want %v", name, got, err, want)
		}
	}

	if _, err := media.ParseSortMode("color"); err == nil {
		t.Error("expected error for unknown sort mode")
	}
}

func TestBytesAPIMatchesFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "photo.jpg")

	data := jpegWithEXIF(t, markedImage(6, 4), orientationEXIF(6))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write jpeg: %v", err)
	}

	modTime := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("set mtime: %v", err)
	}

	fromFile, err := media.Load(t.Context(), path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if !fromFile.ModTime.Equal(modTime) || fromFile.FileSize != int64(len(data)) {
		t.Fatalf("file metadata = %v, %d bytes", fromFile.ModTime, fromFile.FileSize)
	}

	fromBytes, err := media.LoadBytes(t.Context(), "stdin", data)
	if err != nil {
		t.Fatalf("load bytes: %v", err)
	}

	if fromBytes.Path != "stdin" || fromBytes.Format != "JPEG" ||
		fromBytes.ColorModel != fromFile.ColorModel ||
		!bytes.Equal(renderPNG(t, fromBytes), renderPNG(t, fromFile)) {
		t.Fatalf("bytes image %s %s differs from file image", fromBytes.Path, fromBytes.Format)
	}

	if w, h, err := media.DimensionsBytes(t.Context(), data); err != nil || w != 4 || h != 6 {
		t.Fatalf("dimensions = %dx%d, %v, want 4x6", w, h, err)
	}

	w, h, thumb, err := media.ThumbnailBytes(t.Context(), data, 3)
	if err != nil || w != 4 || h != 6 {
		t.Fatalf("thumbnail original = %dx%d, %v, want 4x6", w, h, err)
	}

	if size := decodePNG(t, thumb).Bounds().Size(); size.X != 2 || size.Y != 3 {
		t.Fatalf("thumbnail size = %v, want 2x3", size)
	}

	for _, junk := range [][]byte{nil, []byte("not an image"), []byte("<html><svg/></html>")} {
		if _, err := media.LoadBytes(
			t.Context(),
			"-",
			junk,
		); !errors.Is(
			err,
			media.ErrUnsupported,
		) {
			t.Fatalf("LoadBytes(%q) error = %v, want ErrUnsupported", junk, err)
		}
	}
}

func TestCanceledContextStopsBeforeReading(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	data := writePNG(t, filepath.Join(t.TempDir(), "sample.png"), 4, 4)
	missing := filepath.Join(t.TempDir(), "missing.png")

	_, loadErr := media.Load(ctx, missing)
	_, loadBytesErr := media.LoadBytes(ctx, "sample.png", data)
	_, _, dimensionsErr := media.Dimensions(ctx, missing)
	_, _, dimensionsBytesErr := media.DimensionsBytes(ctx, data)

	for name, err := range map[string]error{
		"Load":            loadErr,
		"LoadBytes":       loadBytesErr,
		"Dimensions":      dimensionsErr,
		"DimensionsBytes": dimensionsBytesErr,
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s error = %v, want context.Canceled", name, err)
		}
	}

	if _, _, _, err := media.Thumbnail(ctx, missing, 2); !errors.Is(err, context.Canceled) {
		t.Errorf("Thumbnail error = %v, want context.Canceled", err)
	}

	if _, _, _, err := media.ThumbnailBytes(ctx, data, 2); !errors.Is(err, context.Canceled) {
		t.Errorf("ThumbnailBytes error = %v, want context.Canceled", err)
	}
}

func TestLoadPNGPassThroughAndJPEGTranscode(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "sample.png")
	rawPNG := writePNG(t, pngPath, 32, 16)

	img, err := media.Load(t.Context(), pngPath)
	if err != nil {
		t.Fatalf("load png: %v", err)
	}

	if img.Width != 32 || img.Height != 16 || img.Format != "PNG" {
		t.Fatalf("unexpected png metadata: %+v", img)
	}

	if !bytes.Equal(img.PNGBytes, rawPNG) {
		t.Fatal("expected PNG file bytes to pass through unmodified")
	}

	jpgPath := filepath.Join(dir, "sample.jpg")
	writeJPEG(t, jpgPath, 24, 12)

	jpgImg, err := media.Load(t.Context(), jpgPath)
	if err != nil {
		t.Fatalf("load jpeg: %v", err)
	}

	if jpgImg.Width != 24 || jpgImg.Height != 12 || jpgImg.Format != "JPEG" {
		t.Fatalf("unexpected jpeg metadata: %+v", jpgImg)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(renderPNG(t, jpgImg)))
	if err != nil {
		t.Fatalf("transcoded jpeg is not valid png: %v", err)
	}

	if cfg.Width != 24 || cfg.Height != 12 {
		t.Fatalf("transcoded dimensions = %dx%d, want 24x12", cfg.Width, cfg.Height)
	}
}

func TestLoadRejectsCorruptFile(t *testing.T) {
	badPath := filepath.Join(t.TempDir(), "corrupt.png")
	if err := os.WriteFile(badPath, []byte("not an image"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	if _, err := media.Load(t.Context(), badPath); err == nil {
		t.Fatal("expected error loading corrupt image")
	}
}

func TestThumbnailDownscalesAndConvertsFormats(t *testing.T) {
	dir := t.TempDir()

	largePNG := filepath.Join(dir, "large.png")
	writePNG(t, largePNG, 2000, 1000)

	origW, origH, thumbPNG, err := media.Thumbnail(t.Context(), largePNG, 480)
	if err != nil {
		t.Fatalf("thumbnail large png: %v", err)
	}

	if origW != 2000 || origH != 1000 {
		t.Fatalf("orig dims = %dx%d, want 2000x1000", origW, origH)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(thumbPNG))
	if err != nil {
		t.Fatalf("decode thumb png: %v", err)
	}

	if cfg.Width != 480 || cfg.Height != 240 {
		t.Fatalf("thumb dims = %dx%d, want 480x240", cfg.Width, cfg.Height)
	}

	// Small JPEG converts to PNG without upscaling.
	smallJPG := filepath.Join(dir, "small.jpg")
	writeJPEG(t, smallJPG, 120, 80)

	origW, origH, jpgThumb, err := media.Thumbnail(t.Context(), smallJPG, 480)
	if err != nil {
		t.Fatalf("thumbnail small jpg: %v", err)
	}

	if origW != 120 || origH != 80 {
		t.Fatalf("orig jpg dims = %dx%d, want 120x80", origW, origH)
	}

	cfg, err = png.DecodeConfig(bytes.NewReader(jpgThumb))
	if err != nil {
		t.Fatalf("decode jpg thumb png: %v", err)
	}

	if cfg.Width != 120 || cfg.Height != 80 {
		t.Fatalf("jpg thumb dims = %dx%d, want 120x80", cfg.Width, cfg.Height)
	}

	if _, _, _, err := media.Thumbnail(t.Context(), largePNG, 0); err == nil {
		t.Fatal("expected error for non-positive maxDimension")
	}
}

func TestDiscoverOrdersSeveralDirectories(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	writeSized(t, filepath.Join(dir, "b", "2.png"), 40, base.Add(time.Hour))
	writeSized(t, filepath.Join(dir, "b", "10.png"), 10, base.Add(3*time.Hour))
	writeSized(t, filepath.Join(dir, "a", "1.png"), 30, base)
	writeSized(t, filepath.Join(dir, "a", "3.png"), 20, base.Add(2*time.Hour))

	tests := map[string]struct {
		opts media.DiscoverOptions
		want []string
	}{
		"name": {
			media.DiscoverOptions{},
			[]string{"b/2.png", "b/10.png", "a/1.png", "a/3.png"},
		},
		"name reverse": {
			media.DiscoverOptions{Reverse: true},
			[]string{"b/10.png", "b/2.png", "a/3.png", "a/1.png"},
		},
		"mtime": {
			media.DiscoverOptions{Sort: media.SortMtime},
			[]string{"b/10.png", "a/3.png", "b/2.png", "a/1.png"},
		},
		"size reverse": {
			media.DiscoverOptions{Sort: media.SortSize, Reverse: true},
			[]string{"b/10.png", "a/3.png", "a/1.png", "b/2.png"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			args := []string{
				filepath.Join(dir, "b"), filepath.Join(dir, "a"), filepath.Join(dir, "b", "2.png"),
			}

			paths, _, err := media.Discover(t.Context(), args, tt.opts)
			if err != nil {
				t.Fatalf("discover: %v", err)
			}

			if got := relativePaths(t, dir, paths); !slices.Equal(got, tt.want) {
				t.Fatalf("order = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDimensionsOfLargeFiles(t *testing.T) {
	filler := make([]byte, 70<<10)
	rotated := orientationEXIF(6)

	var plainPNG bytes.Buffer
	if err := png.Encode(&plainPNG, markedImage(3, 2)); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	latePNG := slices.Insert(
		plainPNG.Bytes(), plainPNG.Len()-pngIENDSize,
		append(pngChunk("juNk", filler), pngChunk("eXIf", rotated)...)...,
	)

	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe2}, 40_000)
	segment = append(segment, make([]byte, 40_000-2)...)
	lateJPEG := slices.Insert(
		jpegWithEXIF(t, markedImage(3, 2), rotated), 2, slices.Concat(segment, segment)...,
	)

	lateWebP := append(decodeFixture(t, webpFixture), "JUNK"...)
	lateWebP = binary.LittleEndian.AppendUint32(lateWebP, uint32(len(filler)))
	lateWebP = append(lateWebP, filler...)
	lateWebP = append(lateWebP, "EXIF"...)
	lateWebP = binary.LittleEndian.AppendUint32(lateWebP, uint32(len(rotated)))
	lateWebP = append(lateWebP, rotated...)

	comment := "<!--" + string(bytes.Repeat([]byte("x"), len(filler))) + "-->"
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="2000" height="1500">`

	tests := map[string]struct {
		data []byte
		w, h int
	}{
		"many chunks.png": {append(plainPNG.Bytes(), make([]byte, 1<<20)...), 3, 2},
		"late exif.png":   {latePNG, 2, 3},
		"early exif.jpg":  {append(jpegWithEXIF(t, markedImage(3, 2), rotated), filler...), 2, 3},
		"late exif.jpg":   {lateJPEG, 2, 3},
		"late exif.webp":  {lateWebP, 2, 3},
		"exif.tiff":       {append(tiffWithOrientation(6), filler...), 2, 3},
		"early root.svg":  {[]byte(svg + comment + "</svg>"), 2000, 1500},
		"late root.svg":   {[]byte(comment + svg + "</svg>"), 2000, 1500},
		"large entry.ico": {
			buildICO(
				icoImage{w: 1, h: 1, bpp: 32, data: buildDIB(1, 1, 32, make([]byte, 8))},
				icoImage{
					w:    200,
					h:    100,
					bpp:  32,
					data: buildDIB(200, 100, 32, make([]byte, 80_000)),
				},
			),
			200,
			100,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, tt.data, 0o600); err != nil {
				t.Fatalf("write image: %v", err)
			}

			w, h, err := media.Dimensions(t.Context(), path)
			if err != nil || w != tt.w || h != tt.h {
				t.Fatalf("dimensions = %dx%d, %v, want %dx%d", w, h, err, tt.w, tt.h)
			}
		})
	}
}

func TestDimensionsDoesNotLoadPixelData(t *testing.T) {
	const chunkSize, jpegSize, memoryLimit = 32 << 20, 32 << 20, 1 << 20

	dir := t.TempDir()
	pngPath, jpgPath := filepath.Join(dir, "big.png"), filepath.Join(dir, "big.jpg")
	writeJPEG(t, jpgPath, 4, 4)

	data := writePNG(t, pngPath, 4, 4)
	data = binary.BigEndian.AppendUint32(data[:len(data)-pngIENDSize], chunkSize)

	if err := os.WriteFile(pngPath, append(data, "IDAT"...), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	for path, size := range map[string]int64{
		pngPath: int64(len(data)) + 4 + chunkSize + 4,
		jpgPath: jpegSize,
	} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatalf("extend file: %v", err)
		}

		var before, after runtime.MemStats

		runtime.ReadMemStats(&before)

		if _, _, err := media.Dimensions(t.Context(), path); err != nil {
			t.Fatalf("dimensions: %v", err)
		}

		runtime.ReadMemStats(&after)

		if used := after.TotalAlloc - before.TotalAlloc; used > memoryLimit {
			t.Errorf("%s allocated %d bytes for its dimensions", filepath.Base(path), used)
		}
	}
}

func TestLoadRejectsDamagedPNG(t *testing.T) {
	valid := writePNG(t, filepath.Join(t.TempDir(), "valid.png"), 32, 16)
	flipped := bytes.Clone(valid)
	flipped[len(flipped)-pngIENDSize-6] ^= 0xff

	tests := map[string][]byte{
		"truncated pixels": valid[:len(valid)-pngIENDSize-8],
		"missing end":      valid[:len(valid)-pngIENDSize],
		"flipped byte":     flipped,
		"no pixels":        append(bytes.Clone(valid[:pngIHDREnd]), pngChunk("IEND", nil)...),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := media.LoadBytes(t.Context(), "damaged.png", data); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadDescribesPNGLikeADecoder(t *testing.T) {
	rect := image.Rect(0, 0, 2, 1)
	encode := func(img image.Image, extra ...byte) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("encode png: %v", err)
		}

		return slices.Insert(buf.Bytes(), pngIHDREnd, extra...)
	}
	opaqueRGB := image.NewNRGBA(rect)
	opaqueRGB.SetNRGBA(0, 0, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	opaqueRGB.SetNRGBA(1, 0, color.NRGBA{R: 9, G: 9, B: 9, A: 255})

	opaqueDeep := image.NewRGBA64(rect)
	opaqueDeep.Set(0, 0, color.White)
	opaqueDeep.Set(1, 0, color.White)

	tests := map[string]struct {
		data  []byte
		model string
		alpha bool
	}{
		"gray":    {encode(image.NewGray(rect)), "Gray", false},
		"gray 16": {encode(image.NewGray16(rect)), "Gray (16-bit)", false},
		"rgb":     {encode(opaqueRGB), "RGBA (8-bit)", false},
		"rgb 16":  {encode(opaqueDeep), "RGBA (16-bit)", false},
		"rgba":    {encode(image.NewNRGBA(rect)), "NRGBA (8-bit)", true},
		"rgba 16": {encode(image.NewNRGBA64(rect)), "NRGBA (16-bit)", true},
		"palette": {
			encode(image.NewPaletted(rect, color.Palette{redPx, bluePx})),
			"Paletted",
			false,
		},
		"gray key": {
			encode(image.NewGray(rect), pngChunk("tRNS", []byte{0, 0})...),
			"NRGBA (8-bit)",
			true,
		},
		"rgb key": {
			encode(opaqueRGB, pngChunk("tRNS", []byte{0, 1, 0, 2, 0, 3})...), "NRGBA (8-bit)", true,
		},
		"palette alpha": {
			encode(image.NewPaletted(rect, color.Palette{clearPx, bluePx})), "Paletted", true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			img, err := media.LoadBytes(t.Context(), "sample.png", tt.data)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			if img.ColorModel != tt.model || img.HasAlpha != tt.alpha {
				t.Fatalf("got %s alpha %v, want %s alpha %v",
					img.ColorModel, img.HasAlpha, tt.model, tt.alpha)
			}

			if img.Width != 2 || img.Height != 1 || !bytes.Equal(img.PNGBytes, tt.data) {
				t.Fatalf("got %dx%d, want 2x1 with the original bytes", img.Width, img.Height)
			}
		})
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func loadLazy(t *testing.T, path string) *media.Image {
	t.Helper()

	img, err := media.LoadWithOptions(t.Context(), path, media.LoadOptions{LazyFilePNG: true})
	if err != nil {
		t.Fatalf("load lazily: %v", err)
	}

	return img
}

func requireSameImage(t *testing.T, got image.Image, want image.Image) {
	t.Helper()

	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds = %v, want %v", got.Bounds(), want.Bounds())
	}

	for y := want.Bounds().Min.Y; y < want.Bounds().Max.Y; y++ {
		for x := want.Bounds().Min.X; x < want.Bounds().Max.X; x++ {
			g := color.NRGBA64Model.Convert(got.At(x, y))
			w := color.NRGBA64Model.Convert(want.At(x, y))

			if g != w {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, g, w)
			}
		}
	}
}

func TestLoadLazyFilePNGMatchesEagerLoad(t *testing.T) {
	rect := image.Rect(0, 0, 3, 2)
	encode := func(img image.Image, extra ...byte) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("encode png: %v", err)
		}

		return slices.Insert(buf.Bytes(), pngIHDREnd, extra...)
	}

	rgba := numberedImage()
	rgba.SetNRGBA(1, 1, color.NRGBA{R: 9, G: 8, B: 7, A: 100})

	opaque := image.NewRGBA(rect)
	for i := range opaque.Pix {
		opaque.Pix[i] = max(uint8(i*20), uint8(i%4/3*255))
	}

	deep := image.NewNRGBA64(rect)
	deep.SetNRGBA64(2, 1, color.NRGBA64{R: 0xffff, G: 0x1234, A: 0x8000})

	paletted := image.NewPaletted(rect, color.Palette{redPx, bluePx})
	paletted.SetColorIndex(1, 0, 1)

	clearPalette := image.NewPaletted(rect, color.Palette{clearPx, bluePx})
	clearPalette.SetColorIndex(2, 1, 1)

	tests := map[string]struct {
		data  []byte
		model string
		alpha bool
	}{
		"gray":    {encode(image.NewGray(rect)), "Gray", false},
		"gray 16": {encode(image.NewGray16(rect)), "Gray (16-bit)", false},
		"rgb":     {encode(opaque), "RGBA (8-bit)", false},
		"rgba":    {encode(rgba), "NRGBA (8-bit)", true},
		"rgba 16": {encode(deep), "NRGBA (16-bit)", true},
		"palette": {encode(paletted), "Paletted", false},
		"palette alpha": {
			encode(clearPalette), "Paletted", true,
		},
		"gray key": {
			encode(image.NewGray(rect), pngChunk("tRNS", []byte{0, 0})...),
			"NRGBA (8-bit)",
			true,
		},
		"camera exif": {
			encode(opaque, pngChunk("eXIf", appendIFD(
				binary.BigEndian,
				tiffHeader(binary.BigEndian),
				asciiTag(0x010f, "Acme"),
			))...),
			"RGBA (8-bit)",
			false,
		},
	}

	modTime := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sample.png")
			writeFile(t, path, tt.data)

			if err := os.Chtimes(path, modTime, modTime); err != nil {
				t.Fatalf("set mtime: %v", err)
			}

			eager, err := media.Load(t.Context(), path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			lazy := loadLazy(t, path)

			if lazy.PNGBytes != nil || lazy.SourceImage != nil {
				t.Fatal("expected no bytes or pixels right after a lazy load")
			}

			if lazy.Path != path || lazy.Format != "PNG" || lazy.Width != 3 || lazy.Height != 2 ||
				lazy.ColorModel != tt.model || lazy.HasAlpha != tt.alpha ||
				lazy.FileSize != int64(len(tt.data)) || !lazy.ModTime.Equal(modTime) ||
				lazy.EXIF != eager.EXIF || strings.Contains(name, "exif") != (lazy.EXIF.Make == "Acme") {
				t.Fatalf("lazy load = %+v, want %+v", lazy, eager)
			}

			if _, data, err := lazy.Render(
				0,
				media.Transform{},
				media.BackgroundDark,
			); err != nil || !bytes.Equal(data, tt.data) {
				t.Fatalf("untransformed render = %d bytes, %v, want the file bytes", len(data), err)
			}

			requireSameImage(t, lazy.FrameImage(0), eager.FrameImage(0))

			rotate := media.Transform{Rotate: 90}

			_, want, err := eager.Render(0, rotate, media.BackgroundLight)
			if err != nil {
				t.Fatalf("render eager: %v", err)
			}

			if _, got, err := lazy.Render(
				0,
				rotate,
				media.BackgroundLight,
			); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("rotated render differs from eager load: %v", err)
			}
		})
	}
}

func TestLoadLazyFilePNGReadsBytesOnFirstUse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")
	writePNG(t, path, 4, 3)

	img := loadLazy(t, path)

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if _, _, err := img.Render(0, media.Transform{}, media.BackgroundDark); err == nil {
		t.Fatal("expected render to read the removed file")
	}
}

func TestLoadLazyFilePNGAppliesEXIFRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rotated.png")
	writeFile(t, path, pngWithEXIF(t, markedImage(3, 2), orientationEXIF(6)))

	img := loadLazy(t, path)

	if img.Width != 2 || img.Height != 3 || img.EXIF.Orientation != 6 {
		t.Fatalf("got %dx%d orientation %d, want 2x3 orientation 6",
			img.Width, img.Height, img.EXIF.Orientation)
	}

	requireMarker(t, img.FrameImage(0), 2, 3, image.Pt(1, 0))
	requireMarker(t, decodePNG(t, renderPNG(t, img)), 2, 3, image.Pt(1, 0))
}

func TestLoadLazyFilePNGRejectsDamagedFiles(t *testing.T) {
	valid := writePNG(t, filepath.Join(t.TempDir(), "valid.png"), 32, 16)
	badIHDR := bytes.Clone(valid)
	badIHDR[pngIHDREnd-5] ^= 0xff

	oversized := bytes.Clone(valid)
	binary.BigEndian.PutUint32(oversized[pngIHDREnd:], 1<<30)

	tests := map[string][]byte{
		"truncated header": valid[:pngIHDREnd-2],
		"bad header crc":   badIHDR,
		"truncated pixels": valid[:len(valid)-pngIENDSize-8],
		"missing end":      valid[:len(valid)-pngIENDSize],
		"oversized chunk":  oversized,
		"no pixels":        append(bytes.Clone(valid[:pngIHDREnd]), pngChunk("IEND", nil)...),
		"tRNS after IDAT": slices.Insert(
			bytes.Clone(valid),
			len(valid)-pngIENDSize,
			pngChunk("tRNS", []byte{0, 1, 0, 2, 0, 3})...,
		),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "damaged.png")
			writeFile(t, path, data)

			if _, err := media.LoadWithOptions(
				t.Context(),
				path,
				media.LoadOptions{LazyFilePNG: true},
			); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadLazyFilePNGReportsCorruptPixelsOnDecode(t *testing.T) {
	data := writePNG(t, filepath.Join(t.TempDir(), "valid.png"), 32, 16)
	data[len(data)-pngIENDSize-6] ^= 0xff

	path := filepath.Join(t.TempDir(), "corrupt.png")
	writeFile(t, path, data)

	img := loadLazy(t, path)

	if _, _, err := img.Render(0, media.Transform{Rotate: 90}, media.BackgroundDark); err == nil {
		t.Fatal("expected render error for corrupt pixel data")
	}
}

func TestLoadLazyFilePNGUnderConcurrentUse(t *testing.T) {
	src := numberedImage()
	src.SetNRGBA(0, 0, color.NRGBA{})

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	path := filepath.Join(t.TempDir(), "sample.png")
	writeFile(t, path, buf.Bytes())

	img := loadLazy(t, path)
	frames := make([]image.Image, 8)

	var wg sync.WaitGroup
	for i := range frames {
		wg.Go(func() {
			if i%2 == 0 {
				frames[i] = img.FrameImage(i)
			}

			_, data, err := img.Render(0, media.Transform{}, media.BackgroundDark)
			if err != nil || !bytes.Equal(data, buf.Bytes()) {
				t.Errorf("untransformed render changed the PNG: %v", err)
			}

			if _, _, err := img.Render(
				0,
				media.Transform{FlipH: true},
				media.BackgroundChecker,
			); err != nil {
				t.Errorf("render: %v", err)
			}

			if i%2 == 1 {
				frames[i] = img.FrameImage(i)
			}
		})
	}

	wg.Wait()

	for _, frame := range frames {
		if frame != frames[0] {
			t.Fatal("expected every caller to share one decoded image")
		}
	}

	requireSameImage(t, frames[0], src)
}

func TestResolvePath(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.png")
	writePNG(t, file, 2, 2)

	t.Chdir(dir)

	for raw, wantDir := range map[string]bool{"a.png": false, ".": true} {
		abs, isDir, err := media.ResolvePath(raw)
		if err != nil || isDir != wantDir || !filepath.IsAbs(abs) {
			t.Errorf("ResolvePath(%q) = %q, %v, %v, want absolute, dir %v",
				raw, abs, isDir, err, wantDir)
		}
	}

	if abs, _, _ := media.ResolvePath("a.png"); abs != file {
		t.Errorf("resolved %q, want %q", abs, file)
	}

	if _, _, err := media.ResolvePath("missing.png"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file error = %v, want os.ErrNotExist", err)
	}
}

func TestDiscoverSiblings(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	writeSized(t, filepath.Join(dir, "a1.png"), 10, base)
	writeSized(t, filepath.Join(dir, "a2.png"), 30, base.Add(time.Hour))
	writeSized(t, filepath.Join(dir, "a10.png"), 40, base.Add(2*time.Hour))
	writeSized(t, filepath.Join(dir, "b.png"), 20, base.Add(3*time.Hour))
	writeSized(t, filepath.Join(dir, "notes.txt"), 50, base)
	writeSized(t, filepath.Join(dir, "sub", "c.png"), 60, base)

	requested := filepath.Join(dir, "a2.png")

	tests := map[string]struct {
		opts media.DiscoverOptions
		want []string
	}{
		"name": {media.DiscoverOptions{}, []string{"a1.png", "a2.png", "a10.png", "b.png"}},
		"name reverse": {
			media.DiscoverOptions{Reverse: true},
			[]string{"b.png", "a10.png", "a2.png", "a1.png"},
		},
		"mtime": {
			media.DiscoverOptions{Sort: media.SortMtime},
			[]string{"b.png", "a10.png", "a2.png", "a1.png"},
		},
		"size": {
			media.DiscoverOptions{Sort: media.SortSize},
			[]string{"a10.png", "a2.png", "b.png", "a1.png"},
		},
		"size reverse": {
			media.DiscoverOptions{Sort: media.SortSize, Reverse: true},
			[]string{"a1.png", "b.png", "a2.png", "a10.png"},
		},
		"recursive": {
			media.DiscoverOptions{Recursive: true},
			[]string{"a1.png", "a2.png", "a10.png", "b.png", "sub/c.png"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			paths, idx, err := media.DiscoverSiblings(t.Context(), requested, tt.opts)
			if err != nil {
				t.Fatalf("discover siblings: %v", err)
			}

			if got := relativePaths(t, dir, paths); !slices.Equal(got, tt.want) ||
				paths[idx] != requested {
				t.Fatalf("siblings = %v idx %d, want %v at a2.png", got, idx, tt.want)
			}
		})
	}
}

func TestDiscoverSiblingsFallsBackToTheFile(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "other.png"), 2, 2)

	unlisted := filepath.Join(dir, "unlisted.txt")
	writeSized(t, unlisted, 1, time.Now())

	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	hidden := filepath.Join(locked, "hidden.png")
	writePNG(t, hidden, 2, 2)

	if err := os.Chmod(locked, 0o300); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	if entries, err := os.ReadDir(locked); err == nil {
		t.Skipf("directory permissions are not enforced: read %d entries", len(entries))
	}

	for _, path := range []string{unlisted, hidden} {
		paths, idx, err := media.DiscoverSiblings(t.Context(), path, media.DiscoverOptions{})
		if err != nil || idx != 0 || !slices.Equal(paths, []string{path}) {
			t.Errorf("DiscoverSiblings(%s) = %v, %d, %v, want only the file", path, paths, idx, err)
		}
	}
}

func TestDiscoverSiblingsStopsWhenCanceled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.png")
	writePNG(t, path, 2, 2)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	for name, opts := range map[string]media.DiscoverOptions{
		"name":      {},
		"mtime":     {Sort: media.SortMtime},
		"recursive": {Recursive: true},
	} {
		if paths, _, err := media.DiscoverSiblings(ctx, path, opts); !errors.Is(
			err,
			context.Canceled,
		) || paths != nil {
			t.Errorf("%s: DiscoverSiblings = %v, %v, want context.Canceled", name, paths, err)
		}
	}
}

func TestLoadLazyFilePNGDoesNotReadPixelData(t *testing.T) {
	const chunkSize, memoryLimit = 32 << 20, 1 << 20

	path := filepath.Join(t.TempDir(), "big.png")
	data := writePNG(t, path, 4, 4)
	data = binary.BigEndian.AppendUint32(data[:len(data)-pngIENDSize], chunkSize)
	data = append(data, "IDAT"...)
	writeFile(t, path, data)

	// The pixel chunk stays sparse; its checksum is never read.
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	_, err = f.WriteAt(pngChunk("IEND", nil), int64(len(data))+chunkSize+4)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("write end chunk: %v, %v", err, closeErr)
	}

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)

	img := loadLazy(t, path)

	runtime.ReadMemStats(&after)

	if used := after.TotalAlloc - before.TotalAlloc; used > memoryLimit {
		t.Errorf("lazy load allocated %d bytes", used)
	}

	if img.Width != 4 || img.Height != 4 {
		t.Errorf("size = %dx%d, want 4x4", img.Width, img.Height)
	}
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()

	for _, path := range paths {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatalf("create directory: %v", err)
		}
	}
}

func TestListDirectorySubdirectories(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	mkdirs(t,
		filepath.Join(dir, "dir10"),
		filepath.Join(dir, "dir2"),
		filepath.Join(dir, ".hidden"),
		filepath.Join(dir, "Album"),
		filepath.Join(outside, "target"),
	)
	writeSized(t, filepath.Join(dir, "dir2.png"), 1, time.Now())
	writeSized(t, filepath.Join(outside, "pic.png"), 1, time.Now())

	for link, target := range map[string]string{
		"linked":     filepath.Join(outside, "target"),
		"broken":     filepath.Join(outside, "missing"),
		"broken.png": filepath.Join(outside, "missing.png"),
		"alias.png":  filepath.Join(outside, "pic.png"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatalf("symlink: %v", err)
		}
	}

	listing, err := media.ListDirectory(t.Context(), dir, media.DiscoverOptions{})
	if err != nil {
		t.Fatalf("list directory: %v", err)
	}

	want := []media.DirectoryEntry{
		{Name: ".hidden", Path: filepath.Join(dir, ".hidden"), Hidden: true},
		{Name: "Album", Path: filepath.Join(dir, "Album"), Hidden: false},
		{Name: "dir2", Path: filepath.Join(dir, "dir2"), Hidden: false},
		{Name: "dir10", Path: filepath.Join(dir, "dir10"), Hidden: false},
		{Name: "linked", Path: filepath.Join(dir, "linked"), Hidden: false},
	}
	if !slices.Equal(listing.Subdirs, want) {
		t.Errorf("subdirs = %+v, want %+v", listing.Subdirs, want)
	}

	if got := relativePaths(t, dir, listing.Images); !slices.Equal(
		got,
		[]string{"alias.png", "dir2.png"},
	) {
		t.Errorf("images = %v, want alias.png and dir2.png", got)
	}
}

func TestListDirectoryImagesFollowOptionsWithoutRecursing(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	writeSized(t, filepath.Join(dir, "a1.png"), 10, base)
	writeSized(t, filepath.Join(dir, "a2.jpg"), 30, base.Add(time.Hour))
	writeSized(t, filepath.Join(dir, "a10.png"), 40, base.Add(2*time.Hour))
	writeSized(t, filepath.Join(dir, "b.png"), 20, base.Add(3*time.Hour))
	writeSized(t, filepath.Join(dir, "notes.txt"), 50, base)
	writeSized(t, filepath.Join(dir, "sub", "c.png"), 60, base)
	mkdirs(t, filepath.Join(dir, "folder.png"))

	tests := map[string]struct {
		opts media.DiscoverOptions
		want []string
	}{
		"name": {media.DiscoverOptions{}, []string{"a1.png", "a2.jpg", "a10.png", "b.png"}},
		"name reverse": {
			media.DiscoverOptions{Reverse: true},
			[]string{"b.png", "a10.png", "a2.jpg", "a1.png"},
		},
		"mtime": {
			media.DiscoverOptions{Sort: media.SortMtime},
			[]string{"b.png", "a10.png", "a2.jpg", "a1.png"},
		},
		"mtime reverse": {
			media.DiscoverOptions{Sort: media.SortMtime, Reverse: true},
			[]string{"a1.png", "a2.jpg", "a10.png", "b.png"},
		},
		"recursive is ignored": {
			media.DiscoverOptions{Recursive: true},
			[]string{"a1.png", "a2.jpg", "a10.png", "b.png"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			listing, err := media.ListDirectory(t.Context(), dir, tt.opts)
			if err != nil {
				t.Fatalf("list directory: %v", err)
			}

			if got := relativePaths(t, dir, listing.Images); !slices.Equal(got, tt.want) {
				t.Fatalf("images = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListDirectoryResolvesDirAndParent(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "a", "b")
	mkdirs(t, nested)

	listing, err := media.ListDirectory(
		t.Context(),
		filepath.Join(dir, "a", "b", "..", "b")+string(filepath.Separator),
		media.DiscoverOptions{},
	)
	if err != nil {
		t.Fatalf("list nested directory: %v", err)
	}

	if listing.Dir != nested || listing.Parent != filepath.Join(dir, "a") {
		t.Errorf("dir, parent = %q, %q, want %q, %q",
			listing.Dir, listing.Parent, nested, filepath.Join(dir, "a"))
	}

	t.Chdir(filepath.Join(dir, "a"))

	listing, err = media.ListDirectory(t.Context(), "b", media.DiscoverOptions{})
	if err != nil || listing.Dir != nested {
		t.Errorf("relative listing dir = %q, %v, want %q", listing.Dir, err, nested)
	}

	root, err := media.ListDirectory(t.Context(), "/", media.DiscoverOptions{})
	if err != nil {
		t.Fatalf("list root: %v", err)
	}

	if root.Dir != "/" || root.Parent != "" {
		t.Errorf("root dir, parent = %q, %q, want \"/\", \"\"", root.Dir, root.Parent)
	}
}

func TestListDirectoryErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.png")
	writePNG(t, file, 2, 2)

	for name, path := range map[string]string{
		"missing": filepath.Join(dir, "missing"),
		"file":    file,
	} {
		if _, err := media.ListDirectory(t.Context(), path, media.DiscoverOptions{}); err == nil {
			t.Errorf("%s: ListDirectory succeeded, want an error", name)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := media.ListDirectory(ctx, dir, media.DiscoverOptions{}); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Errorf("canceled ListDirectory error = %v, want context.Canceled", err)
	}
}

func TestEmptyPathRejected(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "a.png"), 2, 2)
	t.Chdir(dir)

	if _, _, err := media.ResolvePath(""); err == nil {
		t.Fatal("ResolvePath(\"\") succeeded, want error")
	}

	for _, includeSiblings := range []bool{false, true} {
		paths, _, err := media.Discover(
			t.Context(),
			[]string{""},
			media.DiscoverOptions{IncludeSiblings: includeSiblings},
		)
		if err == nil {
			t.Fatalf("Discover([\"\"], IncludeSiblings=%v) = %v, nil error", includeSiblings, paths)
		}
	}

	if paths, _, err := media.Discover(
		t.Context(),
		[]string{"", "a.png"},
		media.DiscoverOptions{},
	); err == nil {
		t.Fatalf("Discover([\"\", a.png]) = %v, nil error", paths)
	}
}

func TestDiscoverSkipsSymlinkToDirBrokenLinksAndFIFOs(t *testing.T) {
	dir := t.TempDir()
	realDir := t.TempDir()
	writePNG(t, filepath.Join(realDir, "inside.png"), 2, 2)

	if err := os.Symlink(realDir, filepath.Join(dir, "dirlink.png")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(
		filepath.Join(dir, "missing.png"),
		filepath.Join(dir, "broken.png"),
	); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, recursive := range []bool{false, true} {
		paths, _, err := media.Discover(
			t.Context(),
			[]string{dir},
			media.DiscoverOptions{Recursive: recursive},
		)
		if !errors.Is(err, media.ErrNoImages) {
			t.Fatalf("Discover(recursive=%v) = %v, %v; want ErrNoImages", recursive, paths, err)
		}
	}

	validTarget := filepath.Join(realDir, "inside.png")

	validLink := filepath.Join(dir, "valid.png")
	if err := os.Symlink(validTarget, validLink); err != nil {
		t.Fatal(err)
	}

	for _, recursive := range []bool{false, true} {
		paths, _, err := media.Discover(
			t.Context(),
			[]string{dir},
			media.DiscoverOptions{Recursive: recursive},
		)
		if err != nil || !slices.Equal(paths, []string{validLink}) {
			t.Fatalf(
				"Discover(recursive=%v) with valid symlink = %v, %v; want [%s]",
				recursive,
				paths,
				err,
				validLink,
			)
		}
	}
}

func TestLoadThumbnailDimensionsRejectNonRegularFiles(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe.png")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{fifo, "/dev/zero"} {
		if _, err := media.Load(t.Context(), path); err == nil ||
			!strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Load(%q) error = %v, want not a regular file", path, err)
		}

		if _, _, _, err := media.Thumbnail(t.Context(), path, 64); err == nil ||
			!strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Thumbnail(%q) error = %v, want not a regular file", path, err)
		}

		if _, _, err := media.Dimensions(t.Context(), path); err == nil ||
			!strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Dimensions(%q) error = %v, want not a regular file", path, err)
		}
	}
}

func TestFrameImageFailureDoesNotAllocateDeclaredDimensions(t *testing.T) {
	// Build a minimal valid 1x1 PNG, then rewrite IHDR to 6000x6000 with corrupt IDAT.
	path := filepath.Join(t.TempDir(), "forged.png")
	raw := writePNG(t, path, 1, 1)

	ihdrPayload := bytes.Clone(raw[8+4+4 : 8+4+4+13])
	binary.BigEndian.PutUint32(ihdrPayload[0:4], 6000)
	binary.BigEndian.PutUint32(ihdrPayload[4:8], 6000)
	forged := slices.Concat(
		raw[:8],
		pngChunk("IHDR", ihdrPayload),
		pngChunk("IDAT", []byte{0x78, 0x9c, 0x00}),
		pngChunk("IEND", nil),
	)
	writeFile(t, path, forged)

	img := loadLazy(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	frame := img.FrameImage(0)

	runtime.ReadMemStats(&after)

	if frame.Bounds().Dx() != 1 || frame.Bounds().Dy() != 1 {
		t.Fatalf("fallback frame = %v, want 1x1", frame.Bounds())
	}

	if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
		t.Fatalf("failed FrameImage allocated %d MiB", used>>20)
	}
}

func TestOverBudgetStillImageRejectedBeforeDecode(t *testing.T) {
	// Minimal PNG with IHDR declaring 12000x12000 (> 512 MiB) and tiny IDAT.
	raw := writePNG(t, filepath.Join(t.TempDir(), "small.png"), 1, 1)
	ihdrPayload := bytes.Clone(raw[8+4+4 : 8+4+4+13])
	binary.BigEndian.PutUint32(ihdrPayload[0:4], 12000)
	binary.BigEndian.PutUint32(ihdrPayload[4:8], 12000)
	forged := slices.Concat(
		raw[:8],
		pngChunk("IHDR", ihdrPayload),
		pngChunk("IDAT", []byte{0x78, 0x9c, 0x00}),
		pngChunk("IEND", nil),
	)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	if _, err := media.LoadBytes(
		t.Context(),
		"huge.png",
		forged,
	); !errors.Is(
		err,
		media.ErrUnsupported,
	) {
		t.Fatalf("LoadBytes(12000x12000) error = %v, want ErrUnsupported", err)
	}

	runtime.ReadMemStats(&after)

	if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
		t.Fatalf("over-budget PNG allocated %d MiB before rejection", used>>20)
	}
}
