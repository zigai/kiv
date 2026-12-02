package media_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/media"
)

func writePNG(t *testing.T, path string, w, h int) []byte {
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

func writeJPEG(t *testing.T, path string, w, h int) {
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

	paths, idx, err := media.Discover([]string{dir}, media.DiscoverOptions{IncludeSiblings: true})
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

	paths, idx, err := media.Discover([]string{b}, media.DiscoverOptions{IncludeSiblings: true})
	if err != nil {
		t.Fatalf("discover with siblings: %v", err)
	}

	if len(paths) != 3 || idx != 1 || paths[idx] != b {
		t.Fatalf("got paths=%v idx=%d, want 3 paths with idx=1 (%s)", paths, idx, b)
	}

	solo, idx, err := media.Discover([]string{b}, media.DiscoverOptions{})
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

	paths, idx, err := media.Discover(
		[]string{after, before, after},
		media.DiscoverOptions{IncludeSiblings: true},
	)
	if err != nil {
		t.Fatalf("discover explicit: %v", err)
	}

	if idx != 0 || !slices.Equal(paths, []string{after, before}) {
		t.Fatalf("got paths=%v idx=%d, want [%s %s] idx=0", paths, idx, after, before)
	}
}

func TestDiscoverErrorsOnEmptyDirOrMissingPath(t *testing.T) {
	emptyDir := t.TempDir()
	if _, _, err := media.Discover(
		[]string{emptyDir},
		media.DiscoverOptions{IncludeSiblings: true},
	); err == nil {
		t.Fatal("expected error for empty directory")
	}

	if _, _, err := media.Discover(
		[]string{filepath.Join(emptyDir, "missing.png")},
		media.DiscoverOptions{IncludeSiblings: true},
	); err == nil {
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

			paths, _, err := media.Discover([]string{dir}, opts)
			if err != nil {
				t.Fatalf("discover directory: %v", err)
			}

			if got := relativePaths(t, dir, paths); !slices.Equal(got, tt.want) {
				t.Fatalf("directory order = %v, want %v", got, tt.want)
			}

			requested := filepath.Join(dir, "b.png")

			paths, idx, err := media.Discover([]string{requested}, opts)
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
			got, _, err := media.Discover([]string{b, a, c}, tt.opts)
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
	for _, name := range []string{"top.png", "set2/x.png", "set10/x.png", "set2/deep/y.svg", ".hidden/z.png", "set2/n.txt"} {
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
		paths, _, err := media.Discover([]string{root}, media.DiscoverOptions{Recursive: true})
		if err != nil {
			t.Fatalf("discover recursive: %v", err)
		}

		if got := relativePaths(t, root, paths); !slices.Equal(got, want) {
			t.Fatalf("recursive = %v, want %v", got, want)
		}
	}

	top := filepath.Join(dir, "top.png")

	paths, idx, err := media.Discover([]string{top}, media.DiscoverOptions{IncludeSiblings: true})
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

	fromFile, err := media.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if !fromFile.ModTime.Equal(modTime) || fromFile.FileSize != int64(len(data)) {
		t.Fatalf("file metadata = %v, %d bytes", fromFile.ModTime, fromFile.FileSize)
	}

	fromBytes, err := media.LoadBytes("stdin", data)
	if err != nil {
		t.Fatalf("load bytes: %v", err)
	}

	if fromBytes.Path != "stdin" || fromBytes.Format != "JPEG" ||
		fromBytes.ColorModel != fromFile.ColorModel ||
		!bytes.Equal(fromBytes.PNGBytes, fromFile.PNGBytes) {
		t.Fatalf("bytes image %s %s differs from file image", fromBytes.Path, fromBytes.Format)
	}

	if w, h, err := media.DimensionsBytes(data); err != nil || w != 4 || h != 6 {
		t.Fatalf("dimensions = %dx%d, %v, want 4x6", w, h, err)
	}

	w, h, thumb, err := media.ThumbnailBytes(data, 3)
	if err != nil || w != 4 || h != 6 {
		t.Fatalf("thumbnail original = %dx%d, %v, want 4x6", w, h, err)
	}

	if size := decodePNG(t, thumb).Bounds().Size(); size.X != 2 || size.Y != 3 {
		t.Fatalf("thumbnail size = %v, want 2x3", size)
	}

	for _, junk := range [][]byte{nil, []byte("not an image"), []byte("<html><svg/></html>")} {
		if _, err := media.LoadBytes("-", junk); !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("LoadBytes(%q) error = %v, want ErrUnsupported", junk, err)
		}
	}
}

func TestLoadPNGPassThroughAndJPEGTranscode(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "sample.png")
	rawPNG := writePNG(t, pngPath, 32, 16)

	img, err := media.Load(pngPath)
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

	jpgImg, err := media.Load(jpgPath)
	if err != nil {
		t.Fatalf("load jpeg: %v", err)
	}

	if jpgImg.Width != 24 || jpgImg.Height != 12 || jpgImg.Format != "JPEG" {
		t.Fatalf("unexpected jpeg metadata: %+v", jpgImg)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(jpgImg.PNGBytes))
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

	if _, err := media.Load(badPath); err == nil {
		t.Fatal("expected error loading corrupt image")
	}
}

func TestThumbnailDownscalesAndConvertsFormats(t *testing.T) {
	dir := t.TempDir()

	largePNG := filepath.Join(dir, "large.png")
	writePNG(t, largePNG, 2000, 1000)

	origW, origH, thumbPNG, err := media.Thumbnail(largePNG, 480)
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

	origW, origH, jpgThumb, err := media.Thumbnail(smallJPG, 480)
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

	if _, _, _, err := media.Thumbnail(largePNG, 0); err == nil {
		t.Fatal("expected error for non-positive maxDim")
	}
}
