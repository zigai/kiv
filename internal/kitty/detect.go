package kitty

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"golang.org/x/sys/unix"
)

const (
	ProtocolAuto Protocol = iota // default zero value: detect the protocol
	ProtocolKitty
	ProtocolHalfblock
)

const (
	graphicsQuery   = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	graphicsOK      = "\x1b_Gi=31;OK"
	deviceAttrQuery = "\x1b[c"
	probeTimeout    = 150 * time.Millisecond
	probeReadBytes  = 256
)

var (
	ErrUnknownProtocol = errors.New("unknown protocol")

	graphicsReply   = regexp.MustCompile(`\x1b_Gi=31;[^\x1b]*\x1b\\`)
	deviceAttrReply = regexp.MustCompile(`\x1b\[\?[0-9;]*c`)
)

type Protocol int

// TerminalCapabilities describes how kiv can draw on a terminal. Protocol is never
// [ProtocolAuto].
type TerminalCapabilities struct {
	Protocol               Protocol
	SupportsLocalTransport bool
	SupportsSHMTransport   bool
}

func (p Protocol) String() string {
	switch p {
	case ProtocolAuto:
		return "auto"
	case ProtocolKitty:
		return "kitty"
	case ProtocolHalfblock:
		return "halfblock"
	default:
		return fmt.Sprintf("Protocol(%d)", int(p))
	}
}

func ParseProtocol(s string) (Protocol, error) {
	for _, p := range []Protocol{ProtocolAuto, ProtocolKitty, ProtocolHalfblock} {
		if s == p.String() {
			return p, nil
		}
	}

	return ProtocolAuto, fmt.Errorf("%w %q (want auto, kitty, or halfblock)", ErrUnknownProtocol, s)
}

// ProbeTerminal resolves requested into the protocol to use on the terminal on
// fd and reports whether the terminal can read local files and shared memory
// uploads, asking the terminal at most once. It consumes pending input on fd, so
// call it before anything else reads the terminal.
func ProbeTerminal(fd int, requested Protocol, framing Framing) TerminalCapabilities {
	local := SupportsLocalTransport(framing)

	switch requested {
	case ProtocolHalfblock:
		return TerminalCapabilities{
			Protocol:               ProtocolHalfblock,
			SupportsLocalTransport: false,
			SupportsSHMTransport:   false,
		}
	case ProtocolKitty:
		return TerminalCapabilities{
			Protocol:               ProtocolKitty,
			SupportsLocalTransport: local,
			SupportsSHMTransport:   local && shmDirWritable() && probeSHMTransport(fd),
		}
	case ProtocolAuto:
	}

	// Inside tmux, DetectTmux picks direct framing only when tmux itself
	// handles Kitty images.
	if os.Getenv("TMUX") != "" && framing == FramingDirect {
		return TerminalCapabilities{
			Protocol:               ProtocolKitty,
			SupportsLocalTransport: false,
			SupportsSHMTransport:   false,
		}
	}

	if !local {
		return TerminalCapabilities{
			Protocol:               probeProtocol(fd, framing),
			SupportsLocalTransport: false,
			SupportsSHMTransport:   false,
		}
	}

	name, err := createSHMProbe()
	if err != nil {
		proto := probeProtocol(fd, framing)

		return TerminalCapabilities{
			Protocol:               proto,
			SupportsLocalTransport: proto == ProtocolKitty,
			SupportsSHMTransport:   false,
		}
	}

	// Terminals without shared memory support leave the object behind.
	defer func() { _ = os.Remove(shmPath(name)) }()

	resp := queryTerminal(fd, graphicsQuery+localProbeQuery(name), FramingDirect)
	shmOK := bytes.Contains(resp, []byte(localProbeOK))

	if shmOK || bytes.Contains(resp, []byte(graphicsOK)) {
		return TerminalCapabilities{
			Protocol:               ProtocolKitty,
			SupportsLocalTransport: true,
			SupportsSHMTransport:   shmOK,
		}
	}

	return TerminalCapabilities{
		Protocol:               ProtocolHalfblock,
		SupportsLocalTransport: false,
		SupportsSHMTransport:   false,
	}
}

func ParseProtocolResponse(resp []byte) Protocol {
	if bytes.Contains(resp, []byte(graphicsOK)) {
		return ProtocolKitty
	}

	return ProtocolHalfblock
}

func probeProtocol(fd int, framing Framing) Protocol {
	return ParseProtocolResponse(queryTerminal(fd, wrap(graphicsQuery, framing), framing))
}

func queryTerminal(fd int, query string, framing Framing) []byte {
	original, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil
	}

	// Flushing on restore drops replies that arrive after the probe stops reading.
	defer func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermiosFlush, original) }()

	raw := *original
	raw.Lflag &^= unix.ICANON | unix.ECHO
	raw.Cc[unix.VMIN] = 0
	raw.Cc[unix.VTIME] = 0

	err = unix.IoctlSetTermios(fd, ioctlSetTermios, &raw)
	if err != nil {
		return nil
	}

	err = writeAll(fd, []byte(query+deviceAttrQuery))
	if err != nil {
		return nil
	}

	return readProbeResponse(fd, framing)
}

func readProbeResponse(fd int, framing Framing) []byte {
	var resp []byte

	buf := make([]byte, probeReadBytes)
	deadline := time.Now().Add(probeTimeout)

	for !probeComplete(resp, framing) && waitReadable(fd, deadline) {
		n, err := unix.Read(fd, buf)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}

		if err != nil || n <= 0 {
			break
		}

		resp = append(resp, buf[:n]...)
	}

	return resp
}

func probeComplete(resp []byte, framing Framing) bool {
	if !deviceAttrReply.Match(resp) {
		return false
	}

	// tmux answers DA1 itself, ahead of the outer terminal's graphics reply.
	return framing != FramingTmuxPassthrough || graphicsReply.Match(resp)
}

func waitReadable(fd int, deadline time.Time) bool {
	for {
		remaining := time.Until(deadline).Milliseconds()
		if remaining <= 0 {
			return false
		}

		//nolint:gosec // File descriptors fit in int32.
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN, Revents: 0}}

		n, err := unix.Poll(fds, int(remaining))
		if errors.Is(err, unix.EINTR) {
			continue
		}

		return err == nil && n > 0 && fds[0].Revents&unix.POLLIN != 0
	}
}

func writeAll(fd int, data []byte) error {
	for written := 0; written < len(data); {
		n, err := unix.Write(fd, data[written:])
		if errors.Is(err, unix.EINTR) {
			continue
		}

		if err != nil {
			return fmt.Errorf("write terminal query: %w", err)
		}

		written += n
	}

	return nil
}
