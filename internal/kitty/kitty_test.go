package kitty_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/viewport"
)

func TestUploadPNGChunkingAndRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4}, 1000) // 8000 bytes -> 3 chunks
	seq := kitty.UploadPNG(7, payload, kitty.FramingDirect)

	chunks := strings.Split(seq, "\x1b\\")
	// Final split element after trailing ST is empty.
	if chunks[len(chunks)-1] != "" {
		t.Fatalf("expected trailing ST, got tail %q", chunks[len(chunks)-1])
	}
	chunks = chunks[:len(chunks)-1]

	if len(chunks) != 3 {
		t.Fatalf("chunk count = %d, want 3", len(chunks))
	}

	var decoded bytes.Buffer
	for i, chunk := range chunks {
		if !strings.HasPrefix(chunk, "\x1b_G") {
			t.Fatalf("chunk %d missing APC prefix: %q", i, chunk[:min(16, len(chunk))])
		}

		header, b64, ok := strings.Cut(chunk[3:], ";")
		if !ok {
			t.Fatalf("chunk %d missing payload separator", i)
		}

		if len(b64) > 4096 {
			t.Fatalf("chunk %d base64 len %d exceeds 4096", i, len(b64))
		}

		if i == 0 {
			if header != "a=t,f=100,i=7,q=2,m=1" {
				t.Fatalf("first chunk header = %q", header)
			}
		} else if i == len(chunks)-1 {
			if header != "m=0" {
				t.Fatalf("last chunk header = %q, want m=0", header)
			}
		} else if header != "m=1" {
			t.Fatalf("middle chunk header = %q, want m=1", header)
		}

		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatalf("decode chunk %d: %v", i, err)
		}

		decoded.Write(raw)
	}

	if !bytes.Equal(decoded.Bytes(), payload) {
		t.Fatal("reconstructed payload does not match original PNG bytes")
	}
}

func referenceUpload(id uint32, payload []byte, framing kitty.Framing) string {
	var out strings.Builder

	for first := true; len(payload) > 0; first = false {
		chunk := payload[:min(3072, len(payload))]
		payload = payload[len(chunk):]

		control := fmt.Sprintf("m=%d", min(1, len(payload)))
		if first {
			control = fmt.Sprintf("a=t,f=100,i=%d,q=2,%s", id, control)
		}

		seq := "\x1b_G" + control + ";" + base64.StdEncoding.EncodeToString(chunk) + "\x1b\\"
		if framing == kitty.FramingTmuxPassthrough {
			seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
		}

		out.WriteString(seq)
	}

	return out.String()
}

func TestUploadPNGMatchesReferenceAtChunkBoundaries(t *testing.T) {
	for _, size := range []int{1, 3071, 3072, 3073, 6144, 8000} {
		payload := make([]byte, size)
		for i := range payload {
			payload[i] = byte(i * 31)
		}

		for _, id := range []uint32{7, math.MaxUint32} {
			for _, framing := range []kitty.Framing{
				kitty.FramingDirect, kitty.FramingTmuxPassthrough,
			} {
				got := kitty.UploadPNG(id, payload, framing)
				if got != referenceUpload(id, payload, framing) {
					t.Errorf(
						"size %d, id %d, framing %d: output differs",
						size,
						id,
						framing,
					)
				}
			}
		}
	}
}

func TestUploadFile(t *testing.T) {
	// "L3Bob3Rvcy9hIGIucG5n" is the base64 form of "/photos/a b.png".
	want := "\x1b_Ga=t,f=100,t=f,i=9,q=2;L3Bob3Rvcy9hIGIucG5n\x1b\\"
	if got := kitty.UploadFile(9, "/photos/a b.png"); got != want {
		t.Errorf("UploadFile = %q, want %q", got, want)
	}

	if got := kitty.UploadFile(0, "/photos/a b.png"); got != "" {
		t.Errorf("zero id: got %q, want empty", got)
	}

	if got := kitty.UploadFile(9, ""); got != "" {
		t.Errorf("empty path: got %q, want empty", got)
	}
}

func requireShm(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("shared memory uploads are Linux-only")
	}
}

func TestUploadShmRGBAWritesStraightPixels(t *testing.T) {
	requireShm(t)

	nrgba := &image.NRGBA{
		Pix: []byte{
			1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12,
			13, 14, 15, 1, 17, 18, 19, 0, 21, 22, 23, 24,
			25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36,
		},
		Stride: 12,
		Rect:   image.Rect(0, 0, 3, 3),
	}
	opaque := &image.RGBA{
		Pix: []byte{
			1, 2, 3, 255, 4, 5, 6, 255, 7, 8, 9, 255,
			10, 11, 12, 255, 13, 14, 15, 255, 16, 17, 18, 255,
		},
		Stride: 12,
		Rect:   image.Rect(0, 0, 3, 2),
	}
	ycbcr := &image.YCbCr{
		Y:              []byte{100, 76},
		Cb:             []byte{128, 85},
		Cr:             []byte{128, 255},
		YStride:        2,
		CStride:        2,
		SubsampleRatio: image.YCbCrSubsampleRatio444,
		Rect:           image.Rect(0, 0, 2, 1),
	}

	tests := []struct {
		name string
		img  image.Image
		w, h int
		want []byte
	}{
		{"NRGBA", nrgba, 3, 3, nrgba.Pix},
		{"NRGBA full-width crop", nrgba.SubImage(image.Rect(0, 1, 3, 2)), 3, 1, nrgba.Pix[12:24]},
		{
			"NRGBA crop keeps low-alpha colors", nrgba.SubImage(image.Rect(1, 0, 3, 2)), 2, 2,
			[]byte{5, 6, 7, 8, 9, 10, 11, 12, 17, 18, 19, 0, 21, 22, 23, 24},
		},
		{"opaque RGBA", opaque, 3, 2, opaque.Pix},
		{
			"opaque RGBA crop", opaque.SubImage(image.Rect(1, 0, 3, 2)), 2, 2,
			[]byte{4, 5, 6, 255, 7, 8, 9, 255, 13, 14, 15, 255, 16, 17, 18, 255},
		},
		{
			"translucent RGBA is unpremultiplied",
			&image.RGBA{Pix: []byte{51, 0, 102, 102}, Stride: 4, Rect: image.Rect(0, 0, 1, 1)},
			1, 1,
			[]byte{127, 0, 255, 102},
		},
		{"YCbCr", ycbcr, 2, 1, []byte{100, 100, 100, 255, 254, 0, 0, 255}},
		{"YCbCr crop", ycbcr.SubImage(image.Rect(1, 0, 2, 1)), 1, 1, []byte{254, 0, 0, 255}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seq, err := kitty.UploadShmRGBA(5, tt.img)
			if err != nil {
				t.Fatal(err)
			}

			header, rest, _ := strings.Cut(seq, ";")

			encoded, terminated := strings.CutSuffix(rest, "\x1b\\")
			if !terminated {
				t.Fatalf("sequence is not terminated: %q", seq)
			}

			name, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}

			if !strings.HasPrefix(string(name), "/kiv-") {
				t.Fatalf("shared memory name = %q", name)
			}

			path := filepath.Join("/dev/shm", string(name))
			t.Cleanup(func() { _ = os.Remove(path) })

			wantHeader := fmt.Sprintf("\x1b_Ga=t,f=32,s=%d,v=%d,t=s,i=5,q=2", tt.w, tt.h)
			if header != wantHeader {
				t.Errorf("header = %q, want %q", header, wantHeader)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(got, tt.want) {
				t.Errorf("pixels = %v, want %v", got, tt.want)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}

			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, want 0600", info.Mode().Perm())
			}
		})
	}
}

func TestUploadShmRGBARejectsInvalidUploads(t *testing.T) {
	valid := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	if seq, err := kitty.UploadShmRGBA(
		0,
		valid,
	); seq != "" ||
		!errors.Is(err, kitty.ErrInvalidUpload) {
		t.Errorf("zero id: got %q, %v", seq, err)
	}

	empty := image.NewNRGBA(image.Rect(0, 0, 0, 4))
	if seq, err := kitty.UploadShmRGBA(
		1,
		empty,
	); seq != "" ||
		!errors.Is(err, kitty.ErrInvalidUpload) {
		t.Errorf("empty image: got %q, %v", seq, err)
	}

	if seq, err := kitty.UploadShmRGBA(1, nil); seq != "" ||
		!errors.Is(err, kitty.ErrInvalidUpload) {
		t.Errorf("nil image: got %q, %v", seq, err)
	}
}

func clearRemoteEnv(t *testing.T) {
	t.Helper()

	for _, name := range []string{"TMUX", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		t.Setenv(name, "")
	}
}

func TestSupportsLocalTransport(t *testing.T) {
	clearRemoteEnv(t)

	if !kitty.SupportsLocalTransport(kitty.FramingDirect) {
		t.Error("local terminal: got false, want true")
	}

	if kitty.SupportsLocalTransport(kitty.FramingTmuxPassthrough) {
		t.Error("passthrough: got true, want false")
	}

	for _, name := range []string{"TMUX", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "set")

			if kitty.SupportsLocalTransport(kitty.FramingDirect) {
				t.Error("got true, want false")
			}
		})
	}
}

func requireNoProbeFiles(t *testing.T) {
	t.Helper()

	left, err := filepath.Glob(fmt.Sprintf("/dev/shm/kiv-probe-%d-*", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}

	if len(left) != 0 {
		t.Errorf("probe left files behind: %v", left)
	}
}

func TestProbeLocalTransportNonTTY(t *testing.T) {
	clearRemoteEnv(t)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	if kitty.ProbeLocalTransport(int(r.Fd())) {
		t.Error("got true for a pipe, want false")
	}

	requireNoProbeFiles(t)
}

func TestPlaceFormatsCropAndPassthrough(t *testing.T) {
	p := viewport.Placement{
		DstCol:  4,
		DstRow:  2,
		DstCols: 40,
		DstRows: 20,
		SrcX:    100,
		SrcY:    50,
		SrcW:    800,
		SrcH:    400,
	}

	direct := kitty.Place(3, 1, p, kitty.FramingDirect)
	wantAPC := "\x1b_Ga=p,i=3,p=1,x=100,y=50,w=800,h=400,c=40,r=20,C=1,q=2\x1b\\"
	if !strings.Contains(direct, "\x1b[3;5H") || !strings.Contains(direct, wantAPC) {
		t.Fatalf("unexpected direct placement: %q", direct)
	}

	wrapped := kitty.Place(3, 1, p, kitty.FramingTmuxPassthrough)
	if !strings.Contains(wrapped, "\x1bPtmux;\x1b\x1b_Ga=p,i=3,p=1") ||
		!strings.Contains(wrapped, "\x1b\x1b\\\x1b\\") {
		t.Fatalf("expected doubled ESC inside DCS tmux passthrough: %q", wrapped)
	}
}

func TestDegenerateCommandsReturnEmpty(t *testing.T) {
	if got := kitty.UploadPNG(1, nil, kitty.FramingDirect); got != "" {
		t.Fatalf("expected empty upload for nil payload, got %q", got)
	}

	if got := kitty.Place(1, 1, viewport.Placement{}, kitty.FramingDirect); got != "" {
		t.Fatalf("expected empty place for zero placement, got %q", got)
	}
}

func TestParseProtocol(t *testing.T) {
	valid := map[string]kitty.Protocol{
		"auto":      kitty.ProtocolAuto,
		"kitty":     kitty.ProtocolKitty,
		"halfblock": kitty.ProtocolHalfblock,
	}
	for name, want := range valid {
		got, err := kitty.ParseProtocol(name)
		if err != nil || got != want {
			t.Errorf("ParseProtocol(%q) = %v, %v; want %v", name, got, err, want)
		}

		if got.String() != name {
			t.Errorf("String() = %q, want %q", got.String(), name)
		}
	}

	for _, name := range []string{"", "sixel", "kitty "} {
		if _, err := kitty.ParseProtocol(name); !errors.Is(err, kitty.ErrUnknownProtocol) {
			t.Errorf("ParseProtocol(%q) error = %v, want ErrUnknownProtocol", name, err)
		}
	}
}

func TestParseProtocolResponse(t *testing.T) {
	tests := []struct {
		name string
		resp string
		want kitty.Protocol
	}{
		{"ok then DA1", "\x1b_Gi=31;OK\x1b\\\x1b[?62;c", kitty.ProtocolKitty},
		{"DA1 then ok", "\x1b[?1;2;4c\x1b_Gi=31;OK\x1b\\", kitty.ProtocolKitty},
		{"ok alone", "\x1b_Gi=31;OK\x1b\\", kitty.ProtocolKitty},
		{"DA1 only", "\x1b[?62;4c", kitty.ProtocolHalfblock},
		{"ENOENT", "\x1b_Gi=31;ENOENT:missing\x1b\\\x1b[?62c", kitty.ProtocolHalfblock},
		{"EINVAL", "\x1b_Gi=31;EINVAL:bad\x1b\\\x1b[?62c", kitty.ProtocolHalfblock},
		{"other image id", "\x1b_Gi=7;OK\x1b\\\x1b[?62c", kitty.ProtocolHalfblock},
		{"empty", "", kitty.ProtocolHalfblock},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kitty.ParseProtocolResponse([]byte(tt.resp)); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDetectFraming(t *testing.T) {
	tests := []struct {
		name   string
		tmux   string
		script string
		want   kitty.Framing
	}{
		{"outside tmux", "", "exit 1", kitty.FramingDirect},
		{"native image support", "set", "echo 1", kitty.FramingDirect},
		{"image support off", "set", "echo 0", kitty.FramingTmuxPassthrough},
		{"unknown format", "set", "echo", kitty.FramingTmuxPassthrough},
		{"query fails", "set", "echo 1; exit 1", kitty.FramingTmuxPassthrough},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeTmux(t, tt.script)
			t.Setenv("TMUX", tt.tmux)

			if got := kitty.DetectFraming(t.Context()); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDetectFramingHonorsCancellation(t *testing.T) {
	fakeTmux(t, "echo 1")
	t.Setenv("TMUX", "set")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if got := kitty.DetectFraming(ctx); got != kitty.FramingTmuxPassthrough {
		t.Errorf("got %d, want tmux passthrough", got)
	}
}

func fakeTmux(t *testing.T, script string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "tmux"), []byte("#!/bin/sh\n"+script+"\n"), 0o700,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)
}

func TestDetectProtocolNonTTY(t *testing.T) {
	t.Setenv("TMUX", "")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	done := make(chan kitty.Protocol, 1)
	fd := int(r.Fd())

	go func() { done <- kitty.DetectProtocol(fd, kitty.FramingDirect) }()

	select {
	case got := <-done:
		if got != kitty.ProtocolHalfblock {
			t.Fatalf("got %v, want halfblock", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DetectProtocol hung on a pipe")
	}
}

func TestDetectProtocolNativeTmuxSkipsProbe(t *testing.T) {
	t.Setenv("TMUX", "/run/example,1,0")

	if got := kitty.DetectProtocol(-1, kitty.FramingDirect); got != kitty.ProtocolKitty {
		t.Fatalf("got %v, want kitty", got)
	}
}
