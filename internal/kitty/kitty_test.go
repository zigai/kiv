package kitty_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/viewport"
)

func TestUploadPNGChunkingAndRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4}, 1000) // 8000 bytes -> 3 chunks
	seq := kitty.UploadPNG(7, payload, false)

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

	direct := kitty.Place(3, 1, p, false)
	wantAPC := "\x1b_Ga=p,i=3,p=1,x=100,y=50,w=800,h=400,c=40,r=20,C=1,q=2\x1b\\"
	if !strings.Contains(direct, "\x1b[3;5H") || !strings.Contains(direct, wantAPC) {
		t.Fatalf("unexpected direct placement: %q", direct)
	}

	wrapped := kitty.Place(3, 1, p, true)
	if !strings.Contains(wrapped, "\x1bPtmux;\x1b\x1b_Ga=p,i=3,p=1") ||
		!strings.Contains(wrapped, "\x1b\x1b\\\x1b\\") {
		t.Fatalf("expected doubled ESC inside DCS tmux passthrough: %q", wrapped)
	}
}

func TestDegenerateCommandsReturnEmpty(t *testing.T) {
	if got := kitty.UploadPNG(1, nil, false); got != "" {
		t.Fatalf("expected empty upload for nil payload, got %q", got)
	}

	if got := kitty.Place(1, 1, viewport.Placement{}, false); got != "" {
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

	go func() { done <- kitty.DetectProtocol(fd, false) }()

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

	if got := kitty.DetectProtocol(-1, false); got != kitty.ProtocolKitty {
		t.Fatalf("got %v, want kitty", got)
	}
}
