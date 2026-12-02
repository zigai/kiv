package kitty

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/viewport"
)

const (
	chunkBytes     = 3072 // encodes to exactly 4096 base64 chars
	defaultCellW   = 10
	defaultCellH   = 20
	tmuxQueryLimit = 500 * time.Millisecond
)

// DetectCellPixels queries the terminal pixel dimensions via TIOCGWINSZ and
// returns the pixel width and height of a single character cell.
func DetectCellPixels(fd int) (int, int) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 || ws.Xpixel == 0 || ws.Ypixel == 0 {
		return defaultCellW, defaultCellH
	}

	cw := int(ws.Xpixel) / int(ws.Col)
	ch := int(ws.Ypixel) / int(ws.Row)
	if cw <= 0 || ch <= 0 {
		return defaultCellW, defaultCellH
	}

	return cw, ch
}

// ShouldPassthrough reports whether Kitty escape sequences need DCS tmux
// passthrough wrapping. Inside a tmux server compiled with native image support
// (#{image_support} == 1), direct APC sequences are preferred so tmux handles
// clipping, popups, and GPU-crop reuse.
func ShouldPassthrough() bool {
	if os.Getenv("TMUX") == "" {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), tmuxQueryLimit)
	defer cancel()

	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "#{image_support}").Output()
	if err != nil {
		return true
	}

	return strings.TrimSpace(string(out)) != "1"
}

// UploadPNG encodes a PNG payload into chunked Kitty graphics transmit
// sequences (a=t, f=100) without displaying it yet.
func UploadPNG(id uint32, pngData []byte, passthrough bool) string {
	if id == 0 || len(pngData) == 0 {
		return ""
	}

	var b strings.Builder
	b.Grow(len(pngData)*4/3 + 256)

	for offset := 0; offset < len(pngData); offset += chunkBytes {
		end := min(offset+chunkBytes, len(pngData))
		more := 0
		if end < len(pngData) {
			more = 1
		}

		encoded := base64.StdEncoding.EncodeToString(pngData[offset:end])

		var apc string
		if offset == 0 {
			apc = fmt.Sprintf("\x1b_Ga=t,f=100,i=%d,q=2,m=%d;%s\x1b\\", id, more, encoded)
		} else {
			apc = fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", more, encoded)
		}

		b.WriteString(wrap(apc, passthrough))
	}

	return b.String()
}

// Place displays a previously uploaded image ID using a source pixel crop
// stretched to the given cell box, wrapped in synchronized output and cursor
// save/restore so Bubble Tea's cursor position is untouched.
func Place(id, placementID uint32, p viewport.Placement, passthrough bool) string {
	if id == 0 || placementID == 0 || p.DstCols <= 0 || p.DstRows <= 0 || p.SrcW <= 0 || p.SrcH <= 0 {
		return ""
	}

	apc := fmt.Sprintf(
		"\x1b_Ga=p,i=%d,p=%d,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,C=1,q=2\x1b\\",
		id, placementID, p.SrcX, p.SrcY, p.SrcW, p.SrcH, p.DstCols, p.DstRows,
	)

	return fmt.Sprintf(
		"\x1b[?2026h\x1b7\x1b[%d;%dH%s\x1b8\x1b[?2026l",
		p.DstRow+1,
		p.DstCol+1,
		wrap(apc, passthrough),
	)
}

func DeletePlacement(id, placementID uint32, passthrough bool) string {
	if id == 0 || placementID == 0 {
		return ""
	}

	apc := fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", id, placementID)

	return wrap(apc, passthrough)
}

func DeleteImage(id uint32, passthrough bool) string {
	if id == 0 {
		return ""
	}

	apc := fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)

	return wrap(apc, passthrough)
}

func DeleteAll(passthrough bool) string {
	return wrap("\x1b_Ga=d,d=A,q=2\x1b\\", passthrough)
}

func CopyTextOSC52(text string, passthrough bool) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	osc := fmt.Sprintf("\x1b]52;c;%s\x1b\\", encoded)

	return wrap(osc, passthrough)
}

func wrap(seq string, passthrough bool) string {
	if !passthrough {
		return seq
	}

	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}
