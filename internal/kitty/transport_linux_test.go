package kitty_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/kitty"
)

func openPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = master.Close() })

	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}

	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}

	terminal, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = terminal.Close() })

	return master, terminal
}

func readProbeObject(master *os.File) ([]byte, error) {
	var query []byte

	buf := make([]byte, 256)
	for !bytes.HasSuffix(query, []byte("\x1b[c")) {
		n, err := master.Read(buf)
		if err != nil {
			return nil, err
		}

		query = append(query, buf[:n]...)
	}

	encoded, found := bytes.CutPrefix(query, []byte("\x1b_Gi=32,f=32,s=1,v=1,t=s,a=q;"))
	if !found {
		return nil, fmt.Errorf("unexpected query %q", query)
	}

	encoded = bytes.TrimSuffix(encoded, []byte("\x1b\\\x1b[c"))

	name, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil {
		return nil, err
	}

	return os.ReadFile(filepath.Join("/dev/shm", string(name)))
}

func uploadedPixels(t *testing.T, img image.Image) []byte {
	t.Helper()

	seq, err := kitty.UploadShmRGBA(5, img)
	if err != nil {
		t.Fatal(err)
	}

	_, payload, _ := strings.Cut(seq, ";")

	name, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(payload, "\x1b\\"))
	if err != nil {
		t.Fatal(err)
	}

	path := "/dev/shm" + string(name)

	t.Cleanup(func() { _ = os.Remove(path) })

	pixels, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return pixels
}

func requireSamePixels(t *testing.T, got []byte, want []byte, width int) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("object holds %d bytes, want %d", len(got), len(want))
	}

	for i := 0; i < len(want); i += 4 {
		if !bytes.Equal(got[i:i+4], want[i:i+4]) {
			x, y := i/4%width, i/4/width
			t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got[i:i+4], want[i:i+4])
		}
	}
}

func fillRandom(buffers ...[]byte) {
	random := rand.New(rand.NewPCG(1, 2))

	for _, buffer := range buffers {
		for i := range buffer {
			buffer[i] = byte(random.Uint32())
		}
	}
}

func TestUploadShmRGBAMatchesStdlibYCbCr(t *testing.T) {
	ratios := []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440,
		image.YCbCrSubsampleRatio411,
		image.YCbCrSubsampleRatio410,
	}
	tests := []struct {
		name         string
		bounds, crop image.Rectangle
	}{
		{"single pixel", image.Rect(0, 0, 1, 1), image.Rect(0, 0, 1, 1)},
		{"odd size", image.Rect(0, 0, 17, 13), image.Rect(0, 0, 17, 13)},
		{"odd origin", image.Rect(3, 5, 20, 18), image.Rect(3, 5, 20, 18)},
		{"negative origin", image.Rect(-7, -5, 10, 8), image.Rect(-7, -5, 10, 8)},
		{"crop at odd offset", image.Rect(0, 0, 40, 30), image.Rect(7, 3, 24, 16)},
		{"crop at even offset", image.Rect(0, 0, 40, 30), image.Rect(6, 2, 23, 15)},
		{"one column crop", image.Rect(0, 0, 40, 30), image.Rect(7, 3, 8, 16)},
		{"parallel", image.Rect(0, 0, 1025, 513), image.Rect(0, 0, 1025, 513)},
		{"parallel crop", image.Rect(0, 0, 1040, 530), image.Rect(5, 7, 1030, 520)},
		{"fewer rows than bands", image.Rect(0, 0, 262145, 2), image.Rect(0, 0, 262145, 2)},
	}

	for _, ratio := range ratios {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%v/%s", ratio, tt.name), func(t *testing.T) {
				whole := image.NewYCbCr(tt.bounds, ratio)
				fillRandom(whole.Y, whole.Cb, whole.Cr)

				src, ok := whole.SubImage(tt.crop).(*image.YCbCr)
				if !ok {
					t.Fatal("crop is not a YCbCr image")
				}

				want := make([]byte, 0, tt.crop.Dx()*tt.crop.Dy()*4)

				for y := tt.crop.Min.Y; y < tt.crop.Max.Y; y++ {
					for x := tt.crop.Min.X; x < tt.crop.Max.X; x++ {
						c := src.YCbCrAt(x, y)
						r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
						want = append(want, r, g, b, 255)
					}
				}

				requireSamePixels(t, uploadedPixels(t, src), want, tt.crop.Dx())
			})
		}
	}
}

func TestUploadShmRGBAConvertsEveryYCbCrColor(t *testing.T) {
	const side = 256

	src := image.NewYCbCr(image.Rect(0, 0, side, side), image.YCbCrSubsampleRatio444)
	want := make([]byte, side*side*4)

	for i := range side * side {
		src.Cb[i], src.Cr[i] = byte(i), byte(i/side)
	}

	// Steps of 15 include both ends of the luma range.
	for luma := 0; luma < side; luma += 15 {
		for i := range src.Y {
			src.Y[i] = byte(luma)
			r, g, b := color.YCbCrToRGB(src.Y[i], src.Cb[i], src.Cr[i])
			copy(want[i*4:], []byte{r, g, b, 255})
		}

		requireSamePixels(t, uploadedPixels(t, src), want, side)
	}
}

func TestUploadShmRGBAMatchesStdlibDraw(t *testing.T) {
	bounds := image.Rect(-2, 3, 31, 26)
	crop := image.Rect(1, 5, 18, 18)

	nrgba := image.NewNRGBA(bounds)
	fillRandom(nrgba.Pix)

	opaque := image.NewRGBA(bounds)
	fillRandom(opaque.Pix)

	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 255
	}

	translucent := image.NewRGBA(bounds)
	draw.Draw(translucent, bounds, nrgba, bounds.Min, draw.Src)

	gray := image.NewGray(bounds)
	fillRandom(gray.Pix)

	opaquePaletted := image.NewPaletted(bounds, palette.Plan9)
	fillRandom(opaquePaletted.Pix)

	translucentPaletted := image.NewPaletted(bounds, color.Palette{
		color.NRGBA{R: 200, G: 100, B: 50, A: 128},
		color.NRGBA{R: 0, G: 0, B: 0, A: 0},
		color.NRGBA{R: 10, G: 20, B: 30, A: 255},
	})
	for i := range translucentPaletted.Pix {
		translucentPaletted.Pix[i] = byte(i % 3)
	}

	tests := []struct {
		name string
		img  interface {
			image.Image
			SubImage(r image.Rectangle) image.Image
		}
	}{
		{"NRGBA", nrgba},
		{"opaque RGBA", opaque},
		{"translucent RGBA", translucent},
		{"opaque Paletted", opaquePaletted},
		{"translucent Paletted", translucentPaletted},
		{"Gray", gray},
	}
	for _, tt := range tests {
		for name, src := range map[string]image.Image{
			"whole": tt.img,
			"crop":  tt.img.SubImage(crop),
		} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				size := src.Bounds().Size()
				want := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
				draw.Draw(want, want.Rect, src, src.Bounds().Min, draw.Src)

				requireSamePixels(t, uploadedPixels(t, src), want.Pix, size.X)
			})
		}
	}
}

func TestProbeLocalTransportFollowsTerminalReply(t *testing.T) {
	tests := []struct {
		name  string
		reply string
		want  bool
	}{
		{"terminal read the object", "\x1b_Gi=32;OK\x1b\\\x1b[?62;c", true},
		{"terminal cannot open the object", "\x1b_Gi=32;EBADF:missing\x1b\\\x1b[?62;c", false},
		{"terminal ignores graphics", "\x1b[?62;c", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearRemoteEnv(t)

			master, terminal := openPTY(t)
			served := make(chan error, 1)

			go func() {
				pixel, err := readProbeObject(master)
				if err == nil && len(pixel) != 4 {
					err = fmt.Errorf("probe object holds %d bytes, want 4", len(pixel))
				}

				_, _ = master.WriteString(tt.reply)
				served <- err
			}()

			if got := kitty.ProbeLocalTransport(int(terminal.Fd())); got != tt.want {
				t.Errorf("got %t, want %t", got, tt.want)
			}

			if err := <-served; err != nil {
				t.Error(err)
			}

			requireNoProbeFiles(t)
		})
	}
}
