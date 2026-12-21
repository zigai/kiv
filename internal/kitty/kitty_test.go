package kitty_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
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

		header, encoded, ok := strings.Cut(chunk[3:], ";")
		if !ok {
			t.Fatalf("chunk %d missing payload separator", i)
		}

		if len(encoded) > 4096 {
			t.Fatalf("chunk %d base64 len %d exceeds 4096", i, len(encoded))
		}

		wantHeader := "m=1"

		switch {
		case i == 0:
			wantHeader = "a=t,f=100,i=7,q=2,m=1"
		case i == len(chunks)-1:
			wantHeader = "m=0"
		}

		if header != wantHeader {
			t.Fatalf("chunk %d header = %q, want %q", i, header, wantHeader)
		}

		raw, err := base64.StdEncoding.DecodeString(encoded)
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

func requireSHM(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("shared memory uploads are Linux-only")
	}
}

func publishSHM(t *testing.T, img image.Image) (string, string) {
	t.Helper()

	prepared, err := kitty.PrepareSHMRGBA(img)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = prepared.Close() }()

	published, err := prepared.Publish(5)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Remove(published.Path) })

	return published.Sequence, published.Path
}

func TestPrepareSHMRGBAWritesStraightPixels(t *testing.T) {
	requireSHM(t)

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
			seq, path := publishSHM(t, tt.img)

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

			if named := "/dev/shm" + string(name); named != path {
				t.Fatalf("sequence names %q, want the published %q", named, path)
			}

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

func TestProbeTerminalNonTTY(t *testing.T) {
	clearRemoteEnv(t)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	fd := int(r.Fd())
	halfblock := kitty.TerminalCapabilities{
		Protocol:               kitty.ProtocolHalfblock,
		SupportsLocalTransport: false,
		SupportsSHMTransport:   false,
	}

	for _, tt := range []struct {
		name      string
		requested kitty.Protocol
		framing   kitty.Framing
		want      kitty.TerminalCapabilities
	}{
		{"auto", kitty.ProtocolAuto, kitty.FramingDirect, halfblock},
		{"auto through passthrough", kitty.ProtocolAuto, kitty.FramingTmuxPassthrough, halfblock},
		{
			"kitty", kitty.ProtocolKitty, kitty.FramingDirect,
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolKitty,
				SupportsLocalTransport: true,
				SupportsSHMTransport:   false,
			},
		},
		{
			"kitty through passthrough", kitty.ProtocolKitty, kitty.FramingTmuxPassthrough,
			kitty.TerminalCapabilities{
				Protocol:               kitty.ProtocolKitty,
				SupportsLocalTransport: false,
				SupportsSHMTransport:   false,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			done := make(chan kitty.TerminalCapabilities, 1)

			go func() { done <- kitty.ProbeTerminal(fd, tt.requested, tt.framing) }()

			select {
			case got := <-done:
				if got != tt.want {
					t.Errorf("got %+v, want %+v", got, tt.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("ProbeTerminal hung on a pipe")
			}

			requireNoProbeFiles(t)
		})
	}
}

func TestProbeTerminalKeepsFileTransportWithoutSharedMemory(t *testing.T) {
	clearRemoteEnv(t)

	caps := kitty.ProbeTerminal(-1, kitty.ProtocolKitty, kitty.FramingDirect)
	if !caps.SupportsLocalTransport || caps.SupportsSHMTransport {
		t.Fatalf(
			"got %+v, want SupportsLocalTransport=true and SupportsSHMTransport=false",
			caps,
		)
	}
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

	wantVirtual := "\x1bPtmux;\x1b\x1b_Ga=d,d=i,i=3,q=2\x1b\x1b\\" +
		"\x1b\x1b_Ga=p,U=1,i=3,x=100,y=50,w=800,h=400,c=40,r=20,q=2\x1b\x1b\\\x1b\\"
	if wrapped != wantVirtual {
		t.Fatalf("passthrough placement = %q, want %q", wrapped, wantVirtual)
	}
}

func TestPlaceholdersPositionsAndEncodesID(t *testing.T) {
	p := viewport.Placement{
		DstCol:  3,
		DstRow:  1,
		DstCols: 2,
		DstRows: 2,
		SrcW:    100,
		SrcH:    100,
	}
	bg := color.RGBA{R: 0, G: 0, B: 0, A: 255}

	lines := kitty.Placeholders(16, p, 10, 4, bg)
	if len(lines) != 4 {
		t.Fatalf("len(lines) = %d, want 4", len(lines))
	}

	if lines[0] != "" || lines[3] != "" {
		t.Fatalf("expected empty margin rows, got row0=%q row3=%q", lines[0], lines[3])
	}

	wantRow1 := "   \x1b[48;2;0;0;0m\x1b[38;5;16m\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030D\x1b[0m"
	wantRow2 := "   \x1b[48;2;0;0;0m\x1b[38;5;16m\U0010EEEE\u030D\u0305\U0010EEEE\u030D\u030D\x1b[0m"

	if lines[1] != wantRow1 {
		t.Fatalf("row 1 = %q, want %q", lines[1], wantRow1)
	}

	if lines[2] != wantRow2 {
		t.Fatalf("row 2 = %q, want %q", lines[2], wantRow2)
	}

	rgbLines := kitty.Placeholders(0x010203, p, 10, 4, bg)
	if !strings.Contains(rgbLines[1], "\x1b[38;2;1;2;3m") {
		t.Fatalf("expected 24-bit foreground for id > 255, got %q", rgbLines[1])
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

func TestDetectTmux(t *testing.T) {
	tests := []struct {
		name   string
		tmux   string
		pane   string
		script string
		want   kitty.TmuxCapabilities
	}{
		{"outside tmux", "", "", "exit 1", kitty.TmuxCapabilities{Framing: kitty.FramingDirect}},
		{
			"native image support",
			"set",
			"",
			"echo 1",
			kitty.TmuxCapabilities{Framing: kitty.FramingDirect},
		},
		{
			"native image support with limit",
			"set",
			"%5",
			"echo '1 67108864 0'",
			kitty.TmuxCapabilities{Framing: kitty.FramingDirect, MaxImageBytes: 67108864},
		},
		{
			"modal popup pane",
			"set",
			"%7",
			"echo '1 67108864 1'",
			kitty.TmuxCapabilities{
				Framing:       kitty.FramingDirect,
				MaxImageBytes: 67108864,
				PopupPane:     "%7",
			},
		},
		{
			"modal flag without TMUX_PANE",
			"set",
			"",
			"echo '1 67108864 1'",
			kitty.TmuxCapabilities{Framing: kitty.FramingDirect, MaxImageBytes: 67108864},
		},
		{
			"image support off",
			"set",
			"%5",
			"echo 0",
			kitty.TmuxCapabilities{Framing: kitty.FramingTmuxPassthrough},
		},
		{
			"unknown format",
			"set",
			"",
			"echo",
			kitty.TmuxCapabilities{Framing: kitty.FramingTmuxPassthrough},
		},
		{
			"query fails",
			"set",
			"",
			"echo 1; exit 1",
			kitty.TmuxCapabilities{Framing: kitty.FramingTmuxPassthrough},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubTmux(t, tt.script)
			t.Setenv("TMUX", tt.tmux)
			t.Setenv("TMUX_PANE", tt.pane)

			if got := kitty.DetectTmux(t.Context()); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDetectTmuxRejectsMalformedPaneID(t *testing.T) {
	for _, bad := range []string{"-x", "%1;id", "%1 -F", "foo", "%"} {
		t.Run(bad, func(t *testing.T) {
			stubTmux(
				t,
				`for a in "$@"; do if [ "$a" = "-t" ]; then exit 2; fi; done; echo "1 67108864 1"`,
			)
			t.Setenv("TMUX", "set")
			t.Setenv("TMUX_PANE", bad)

			got := kitty.DetectTmux(t.Context())

			want := kitty.TmuxCapabilities{Framing: kitty.FramingDirect, MaxImageBytes: 67108864}
			if got != want {
				t.Errorf("TMUX_PANE=%q: got %+v, want %+v", bad, got, want)
			}
		})
	}
}

func TestDetectTmuxHonorsCancellation(t *testing.T) {
	stubTmux(t, "echo 1")
	t.Setenv("TMUX", "set")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if got := kitty.DetectTmux(ctx); got.Framing != kitty.FramingTmuxPassthrough {
		t.Errorf("got %+v, want tmux passthrough", got)
	}
}

func stubTmux(t *testing.T, script string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "tmux"), []byte("#!/bin/sh\n"+script+"\n"), 0o700,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)
}
