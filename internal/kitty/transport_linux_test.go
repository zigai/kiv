package kitty_test

import (
	"bytes"
	"encoding/base64"
	"errors"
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

const (
	graphicsProbe = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	localProbe    = "\x1b_Gi=32,f=32,s=1,v=1,t=s,a=q;"
	deviceAttrs   = "\x1b[c"

	// shmMount is the Linux tmpfs the transport publishes its objects into.
	shmMount = "/dev/shm"
)

var (
	errUnexpectedQuery = errors.New("unexpected query")
	errProbeObject     = errors.New("probe object mismatch")
)

func readQuery(master *os.File) ([]byte, error) {
	var query []byte

	buf := make([]byte, 256)
	for !bytes.HasSuffix(query, []byte(deviceAttrs)) {
		n, err := master.Read(buf)
		if err != nil {
			return nil, fmt.Errorf("read probe query: %w", err)
		}

		query = append(query, buf[:n]...)
	}

	return query, nil
}

func readProbeObject(master *os.File, prefix string) ([]byte, error) {
	query, err := readQuery(master)
	if err != nil {
		return nil, err
	}

	encoded, found := bytes.CutPrefix(query, []byte(prefix+localProbe))
	if !found {
		return nil, fmt.Errorf("%w: %q", errUnexpectedQuery, query)
	}

	encoded, found = bytes.CutSuffix(encoded, []byte("\x1b\\"+deviceAttrs))
	if !found || bytes.ContainsRune(encoded, 0x1b) {
		return nil, fmt.Errorf("%w: %q", errUnexpectedQuery, query)
	}

	name, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode probe name: %w", err)
	}

	pixel, err := os.ReadFile(filepath.Join(shmMount, string(name)))
	if err != nil {
		return nil, fmt.Errorf("read probe object: %w", err)
	}

	return pixel, nil
}

func serveProbe(master *os.File, prefix string, reply string) <-chan error {
	served := make(chan error, 1)

	go func() {
		pixel, err := readProbeObject(master, prefix)
		if err == nil && !bytes.Equal(pixel, make([]byte, 4)) {
			err = fmt.Errorf("%w: holds %v, want 4 zero bytes", errProbeObject, pixel)
		}

		_, _ = master.WriteString(reply)

		served <- err
	}()

	return served
}

func requireNoQuery(t *testing.T, master *os.File) {
	t.Helper()

	fds := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}

	n, err := unix.Poll(fds, 50)
	if err != nil {
		t.Fatal(err)
	}

	if n != 0 {
		query, _ := readQuery(master)
		t.Errorf("terminal received %q, want nothing", query)
	}
}

func uploadedPixels(t *testing.T, img image.Image) []byte {
	t.Helper()

	_, path := publishSHM(t, img)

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

func TestPrepareSHMRGBAMatchesStdlibYCbCr(t *testing.T) {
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

func TestPrepareSHMRGBAConvertsEveryYCbCrColor(t *testing.T) {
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

func TestPrepareSHMRGBAMatchesStdlibDraw(t *testing.T) {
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

func TestProbeTerminalAutoAsksOnce(t *testing.T) {
	tests := []struct {
		name  string
		reply string
		want  kitty.TerminalCapabilities
	}{
		{
			"kitty with shared memory",
			"\x1b_Gi=31;OK\x1b\\\x1b_Gi=32;OK\x1b\\\x1b[?62;c",
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolKitty,
				SupportsLocalTransport: true,
				SupportsSHMTransport:   true,
			},
		},
		{
			"kitty without shared memory",
			"\x1b_Gi=31;OK\x1b\\\x1b_Gi=32;EBADF:missing\x1b\\\x1b[?62;c",
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolKitty,
				SupportsLocalTransport: true,
				SupportsSHMTransport:   false,
			},
		},
		{
			"terminal ignores graphics",
			"\x1b[?62;c",
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolHalfblock,
				SupportsLocalTransport: false,
				SupportsSHMTransport:   false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearRemoteEnv(t)

			master, terminal := openPTY(t)
			served := serveProbe(master, graphicsProbe, tt.reply)

			got := kitty.ProbeTerminal(int(terminal.Fd()), kitty.ProtocolAuto, kitty.FramingDirect)
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}

			if err := <-served; err != nil {
				t.Error(err)
			}

			requireNoQuery(t, master)
			requireNoProbeFiles(t)
		})
	}
}

func TestProbeTerminalKittyProbesOnlyLocalTransport(t *testing.T) {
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
			served := serveProbe(master, "", tt.reply)

			got := kitty.ProbeTerminal(int(terminal.Fd()), kitty.ProtocolKitty, kitty.FramingDirect)
			want := kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolKitty,
				SupportsLocalTransport: true,
				SupportsSHMTransport:   tt.want,
			}

			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}

			if err := <-served; err != nil {
				t.Error(err)
			}

			requireNoProbeFiles(t)
		})
	}
}

func TestProbeTerminalSkipsQuery(t *testing.T) {
	kittyCaps := kitty.TerminalCapabilities{
		Protocol:               kitty.ProtocolKitty,
		SupportsLocalTransport: false,
		SupportsSHMTransport:   false,
	}

	tests := []struct {
		name      string
		tmux      string
		requested kitty.Protocol
		framing   kitty.Framing
		want      kitty.TerminalCapabilities
	}{
		{
			"halfblock",
			"",
			kitty.ProtocolHalfblock,
			kitty.FramingDirect,
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolHalfblock,
				SupportsLocalTransport: false,
				SupportsSHMTransport:   false,
			},
		},
		{
			"kitty through passthrough",
			"",
			kitty.ProtocolKitty,
			kitty.FramingTmuxPassthrough,
			kittyCaps,
		},
		{
			"kitty in native tmux",
			"/run/example,1,0",
			kitty.ProtocolKitty,
			kitty.FramingDirect,
			kittyCaps,
		},
		{
			"auto in native tmux",
			"/run/example,1,0",
			kitty.ProtocolAuto,
			kitty.FramingDirect,
			kittyCaps,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearRemoteEnv(t)
			t.Setenv("TMUX", tt.tmux)

			master, terminal := openPTY(t)

			if got := kitty.ProbeTerminal(
				int(terminal.Fd()),
				tt.requested,
				tt.framing,
			); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}

			requireNoQuery(t, master)
		})
	}
}

func imageObjects(t *testing.T) []string {
	t.Helper()

	names, err := filepath.Glob(fmt.Sprintf("/dev/shm/kiv-%d-*", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}

	return names
}

func TestPreparedSHMStaysUnnamedUntilPublished(t *testing.T) {
	before := imageObjects(t)

	prepared, err := kitty.PrepareSHMRGBA(image.NewNRGBA(image.Rect(0, 0, 64, 64)))
	if err != nil {
		t.Fatal(err)
	}

	if after := imageObjects(t); len(after) != len(before) {
		t.Errorf("prepared object is visible: %v", after)
	}

	for range 2 {
		if err := prepared.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if after := imageObjects(t); len(after) != len(before) {
		t.Errorf("closed object is visible: %v", after)
	}

	if _, err := prepared.Publish(1); !errors.Is(err, kitty.ErrInvalidUpload) {
		t.Errorf("publish after close: got %v, want ErrInvalidUpload", err)
	}
}

func TestPreparedSHMPublishNamesPixels(t *testing.T) {
	img := &image.NRGBA{
		Pix:    []byte{1, 2, 3, 4, 5, 6, 7, 0, 9, 10, 11, 255},
		Stride: 12,
		Rect:   image.Rect(0, 0, 3, 1),
	}

	prepared, err := kitty.PrepareSHMRGBA(img)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = prepared.Close() })

	published, err := prepared.Publish(7)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Remove(published.Path) })

	name, found := strings.CutPrefix(published.Path, "/dev/shm")
	if !found {
		t.Fatalf("path %q is outside /dev/shm", published.Path)
	}

	want := fmt.Sprintf(
		"\x1b_Ga=t,f=32,s=3,v=1,t=s,i=7,q=2;%s\x1b\\",
		base64.StdEncoding.EncodeToString([]byte(name)),
	)
	if published.Sequence != want {
		t.Errorf("seq = %q, want %q", published.Sequence, want)
	}

	got, err := os.ReadFile(published.Path)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, img.Pix) {
		t.Errorf("pixels = %v, want %v", got, img.Pix)
	}

	if _, err := prepared.Publish(7); !errors.Is(err, kitty.ErrInvalidUpload) {
		t.Errorf("second publish: got %v, want ErrInvalidUpload", err)
	}

	if err := prepared.Close(); err != nil {
		t.Errorf("close after publish: %v", err)
	}
}

func TestPreparedSHMRejectsInvalidUploads(t *testing.T) {
	for name, img := range map[string]image.Image{
		"nil image":   nil,
		"zero width":  image.NewNRGBA(image.Rect(0, 0, 0, 4)),
		"zero height": image.NewNRGBA(image.Rect(0, 0, 4, 0)),
	} {
		t.Run(name, func(t *testing.T) {
			prepared, err := kitty.PrepareSHMRGBA(img)
			if prepared != nil || !errors.Is(err, kitty.ErrInvalidUpload) {
				t.Errorf("got %v, %v", prepared, err)
			}
		})
	}

	t.Run("zero id", func(t *testing.T) {
		before := imageObjects(t)

		prepared, err := kitty.PrepareSHMRGBA(image.NewNRGBA(image.Rect(0, 0, 1, 1)))
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = prepared.Close() })

		if _, err := prepared.Publish(0); !errors.Is(err, kitty.ErrInvalidUpload) {
			t.Errorf("got %v, want ErrInvalidUpload", err)
		}

		if after := imageObjects(t); len(after) != len(before) {
			t.Errorf("rejected publish named the object: %v", after)
		}

		if published, err := prepared.Publish(1); err != nil {
			t.Errorf("publish after rejected id: %v", err)
		} else {
			_ = os.Remove(published.Path)
		}
	})
}
