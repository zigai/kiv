package kitty

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/viewport"
)

const (
	// MaxImageDimension is the largest width or height that Kitty and Ghostty
	// accept in a single graphics upload.
	MaxImageDimension = 10000

	chunkBytes        = 3072 // encodes to exactly 4096 base64 chars
	encodedChunkBytes = 4096
	headerBytes       = 64
	defaultCellW      = 10
	defaultCellH      = 20
	tmuxQueryLimit    = 500 * time.Millisecond
)

const (
	apcStart     = "\x1b_G"
	apcEnd       = "\x1b\\"
	tmuxAPCStart = "\x1bPtmux;\x1b\x1b_G"
	tmuxAPCEnd   = "\x1b\x1b\\\x1b\\"
	moreChunks   = "m=1;"
	lastChunk    = "m=0;"
)

const (
	FramingDirect          Framing = iota // default: emit APC/OSC directly
	FramingTmuxPassthrough                // wrap inside DCS tmux passthrough
)

// Framing selects how Kitty escape sequences are framed on the wire.
// FramingDirect is the default zero value.
type Framing int

// TmuxCaps describes how Kitty graphics behave inside the current tmux server.
type TmuxCaps struct {
	Framing       Framing
	MaxImageBytes int64 // 0 when unknown or unbounded
}

// WindowSize is the size of a terminal in cells and of one cell in pixels.
type WindowSize struct {
	Cols, Rows   int // 0 when the terminal does not report its size
	CellW, CellH int
}

// DetectWindowSize queries the terminal on fd with a single TIOCGWINSZ ioctl.
// The cell size falls back to a common default when the terminal does not
// report its pixel size.
func DetectWindowSize(fd int) WindowSize {
	size := WindowSize{Cols: 0, Rows: 0, CellW: defaultCellW, CellH: defaultCellH}

	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return size
	}

	size.Cols, size.Rows = int(ws.Col), int(ws.Row)

	if cw, ch := int(ws.Xpixel)/size.Cols, int(ws.Ypixel)/size.Rows; cw > 0 && ch > 0 {
		size.CellW, size.CellH = cw, ch
	}

	return size
}

// DetectCellPixels returns the pixel width and height of a single character
// cell of the terminal on fd, as reported by [DetectWindowSize].
func DetectCellPixels(fd int) (int, int) {
	size := DetectWindowSize(fd)

	return size.CellW, size.CellH
}

// DetectTmux reports how Kitty escape sequences must be framed and any image
// size limit enforced by tmux. Inside a tmux server compiled with native image
// support (#{image_support} == 1), direct APC sequences are preferred so tmux
// handles clipping, popups, and GPU-crop reuse.
func DetectTmux(ctx context.Context) TmuxCaps {
	if os.Getenv("TMUX") == "" {
		return TmuxCaps{Framing: FramingDirect, MaxImageBytes: 0}
	}

	queryCtx, cancel := context.WithTimeout(ctx, tmuxQueryLimit)
	defer cancel()

	out, err := exec.CommandContext(
		queryCtx, "tmux", "display-message", "-p", "#{image_support} #{image-size-limit}",
	).Output()
	if err != nil {
		return TmuxCaps{Framing: FramingTmuxPassthrough, MaxImageBytes: 0}
	}

	fields := strings.Fields(string(out))
	if len(fields) == 0 || fields[0] != "1" {
		return TmuxCaps{Framing: FramingTmuxPassthrough, MaxImageBytes: 0}
	}

	var maxBytes int64
	if len(fields) >= 2 {
		if n, err := strconv.ParseInt(fields[1], 10, 64); err == nil && n > 0 {
			maxBytes = n
		}
	}

	return TmuxCaps{Framing: FramingDirect, MaxImageBytes: maxBytes}
}

// UploadPNG encodes a PNG payload into chunked Kitty graphics transmit
// sequences (a=t, f=100) without displaying it yet.
func UploadPNG(id uint32, pngData []byte, framing Framing) string {
	if id == 0 || len(pngData) == 0 {
		return ""
	}

	// Base64 never contains ESC, so only the fixed framing needs tmux escaping.
	start, end := apcStart, apcEnd
	if framing == FramingTmuxPassthrough {
		start, end = tmuxAPCStart, tmuxAPCEnd
	}

	var (
		hdrBuf [headerBytes]byte
		b64Buf [encodedChunkBytes]byte
		b      strings.Builder
	)

	header := append(hdrBuf[:0], "a=t,f=100,i="...)
	header = strconv.AppendUint(header, uint64(id), 10)
	header = append(header, ",q=2,"...)

	chunks := (len(pngData) + chunkBytes - 1) / chunkBytes
	chunkOverhead := len(start) + len(moreChunks) + len(end)
	b.Grow(len(header) + base64.StdEncoding.EncodedLen(len(pngData)) + chunks*chunkOverhead)

	for offset := 0; offset < len(pngData); offset += chunkBytes {
		chunk := pngData[offset:min(offset+chunkBytes, len(pngData))]

		b.WriteString(start)

		if offset == 0 {
			b.Write(header)
		}

		if offset+len(chunk) < len(pngData) {
			b.WriteString(moreChunks)
		} else {
			b.WriteString(lastChunk)
		}

		base64.StdEncoding.Encode(b64Buf[:], chunk)
		b.Write(b64Buf[:base64.StdEncoding.EncodedLen(len(chunk))])
		b.WriteString(end)
	}

	return b.String()
}

// Place displays a previously uploaded image ID using a source pixel crop
// stretched to the given cell box. Direct framing positions the cursor around a
// standard placement; tmux passthrough creates a virtual placement (U=1) whose
// position comes from [Placeholders] rendered in the pane's text grid.
func Place(id uint32, placementID uint32, p viewport.Placement, framing Framing) string {
	if id == 0 || placementID == 0 || p.DstCols <= 0 || p.DstRows <= 0 || p.SrcW <= 0 ||
		p.SrcH <= 0 {
		return ""
	}

	if framing == FramingTmuxPassthrough {
		// Replace any earlier virtual placement of id so updated crops and
		// dimensions take effect immediately on placeholder cells without a
		// placement-ID diacritic.
		clearOld := fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", id)
		apc := fmt.Sprintf(
			"\x1b_Ga=p,U=1,i=%d,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,q=2\x1b\\",
			id, p.SrcX, p.SrcY, p.SrcW, p.SrcH, p.DstCols, p.DstRows,
		)

		return wrap(clearOld+apc, framing)
	}

	apc := fmt.Sprintf(
		"\x1b_Ga=p,i=%d,p=%d,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,C=1,q=2\x1b\\",
		id, placementID, p.SrcX, p.SrcY, p.SrcW, p.SrcH, p.DstCols, p.DstRows,
	)

	return fmt.Sprintf(
		"\x1b[?2026h\x1b7\x1b[%d;%dH%s\x1b8\x1b[?2026l",
		p.DstRow+1,
		p.DstCol+1,
		apc,
	)
}

func DeletePlacement(id uint32, placementID uint32, framing Framing) string {
	if id == 0 || placementID == 0 {
		return ""
	}

	if framing == FramingTmuxPassthrough {
		apc := fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", id)

		return wrap(apc, framing)
	}

	apc := fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", id, placementID)

	return apc
}

func DeleteImage(id uint32, framing Framing) string {
	if id == 0 {
		return ""
	}

	apc := fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)

	return wrap(apc, framing)
}

func DeleteAll(framing Framing) string {
	return wrap("\x1b_Ga=d,d=A,q=2\x1b\\", framing)
}

func CopyTextOSC52(text string, framing Framing) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	osc := fmt.Sprintf("\x1b]52;c;%s\x1b\\", encoded)

	return wrap(osc, framing)
}

func wrap(seq string, framing Framing) string {
	if framing != FramingTmuxPassthrough {
		return seq
	}

	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}
