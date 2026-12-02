package media_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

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

	paths, idx, err := media.Discover([]string{dir}, true)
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

	paths, idx, err := media.Discover([]string{b}, true)
	if err != nil {
		t.Fatalf("discover with siblings: %v", err)
	}

	if len(paths) != 3 || idx != 1 || paths[idx] != b {
		t.Fatalf("got paths=%v idx=%d, want 3 paths with idx=1 (%s)", paths, idx, b)
	}

	solo, idx, err := media.Discover([]string{b}, false)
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

	paths, idx, err := media.Discover([]string{after, before, after}, true)
	if err != nil {
		t.Fatalf("discover explicit: %v", err)
	}

	if idx != 0 || !slices.Equal(paths, []string{after, before}) {
		t.Fatalf("got paths=%v idx=%d, want [%s %s] idx=0", paths, idx, after, before)
	}
}

func TestDiscoverErrorsOnEmptyDirOrMissingPath(t *testing.T) {
	emptyDir := t.TempDir()
	if _, _, err := media.Discover([]string{emptyDir}, true); err == nil {
		t.Fatal("expected error for empty directory")
	}

	if _, _, err := media.Discover([]string{filepath.Join(emptyDir, "missing.png")}, true); err == nil {
		t.Fatal("expected error for missing file")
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
