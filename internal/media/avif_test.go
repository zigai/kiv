//go:build (darwin || linux) && (amd64 || arm64)

package media

import (
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestLibAVIFStructLayout(t *testing.T) {
	check := func(name string, got uintptr, want uintptr) {
		t.Helper()

		if got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}

	var (
		rw   cAVIFRWData
		tm   cAVIFImageTiming
		rgb  cAVIFRGBImage
		crop cAVIFCropRect
		clap cAVIFCleanApertureBox
		diag cAVIFDiagnostics
		img  cAVIFImage
		dec  cAVIFDecoder
	)

	check("sizeof(cAVIFRWData)", unsafe.Sizeof(rw), 16)
	check("sizeof(cAVIFImageTiming)", unsafe.Sizeof(tm), 40)
	check("sizeof(cAVIFRGBImage)", unsafe.Sizeof(rgb), 64)
	check("sizeof(cAVIFCropRect)", unsafe.Sizeof(crop), 16)
	check("sizeof(cAVIFCleanApertureBox)", unsafe.Sizeof(clap), 32)
	check("sizeof(cAVIFDiagnostics)", unsafe.Sizeof(diag), 256)

	check("rgb.maxThreads", unsafe.Offsetof(rgb.maxThreads), 40)
	check("rgb.pixels", unsafe.Offsetof(rgb.pixels), 48)
	check("rgb.rowBytes", unsafe.Offsetof(rgb.rowBytes), 56)

	check("img.matrixCoefficients", unsafe.Offsetof(img.matrixCoefficients), 108)
	check("img.transformFlags", unsafe.Offsetof(img.transformFlags), 116)
	check("img.clap", unsafe.Offsetof(img.clap), 128)
	check("img.irotAngle", unsafe.Offsetof(img.irotAngle), 160)
	check("img.imirAxis", unsafe.Offsetof(img.imirAxis), 161)
	check("img.exif", unsafe.Offsetof(img.exif), 168)

	check("dec.strictFlags", unsafe.Offsetof(dec.strictFlags), 40)
	check("dec.image", unsafe.Offsetof(dec.image), 48)
	check("dec.imageIndex", unsafe.Offsetof(dec.imageIndex), 56)
	check("dec.imageCount", unsafe.Offsetof(dec.imageCount), 60)
	check("dec.imageTiming", unsafe.Offsetof(dec.imageTiming), 72)
	check("dec.repetitionCount", unsafe.Offsetof(dec.repetitionCount), 136)
	check("dec.alphaPresent", unsafe.Offsetof(dec.alphaPresent), 140)
	check("dec.diag", unsafe.Offsetof(dec.diag), 160)
}

func TestAVIFFFmpegFallbackWithAlpha(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}

	// Isolate PATH to ffmpeg only so magick cannot mask an ffmpeg failure.
	binDir := t.TempDir()
	if err := os.Symlink(ffmpegPath, filepath.Join(binDir, "ffmpeg")); err != nil {
		t.Fatalf("symlink ffmpeg: %v", err)
	}

	t.Setenv("PATH", binDir)

	data, err := os.ReadFile(filepath.Join("testdata", "anim-alpha.avif"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	seq, ok := parseAVIFSequence(data)
	if !ok {
		t.Fatal("parseAVIFSequence did not find animation track")
	}

	if seq.alphaStream < 0 {
		t.Fatalf("alphaStream = %d, want >= 0", seq.alphaStream)
	}

	pic, err := decodeAnimatedAVIF(
		t.Context(),
		source{file: "", data: data, format: formatAVIF},
		seq,
		MaxAnimationFrames,
	)
	if err != nil {
		t.Fatalf("decodeAnimatedAVIF with ffmpeg: %v", err)
	}

	if len(pic.frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(pic.frames))
	}

	want := []color.NRGBA{
		{R: 255, A: 255},
		{G: 255, A: 255},
	}
	clearPx := color.NRGBA{}

	for i, solid := range want {
		f := pic.frames[i].Image
		if got := color.NRGBAModel.Convert(f.At(0, 0)); got != solid {
			t.Fatalf("frame %d left pixel = %v, want %v", i, got, solid)
		}

		if got := color.NRGBAModel.Convert(f.At(3, 0)); got != clearPx {
			t.Fatalf("frame %d right pixel = %v, want transparent", i, got)
		}
	}
}
