package kitty

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

const (
	shmDir           = "/dev/shm"
	shmImagePrefix   = "kiv"
	shmProbePrefix   = "kiv-probe"
	localProbeFormat = "\x1b_Gi=32,f=32,s=1,v=1,t=s,a=q;%s\x1b\\"
	localProbeOK     = "\x1b_Gi=32;OK"
)

var (
	ErrShmUnsupported = errors.New("shared memory uploads are not supported")
	ErrInvalidUpload  = errors.New("invalid image upload")
)

// SupportsLocalTransport reports whether the environment allows the terminal to
// share files and memory with this process. It does not query the terminal; use
// [ProbeLocalTransport] to confirm before relying on [UploadFile] or
// [UploadShmRGBA].
func SupportsLocalTransport(framing Framing) bool {
	if framing == FramingTmuxPassthrough {
		return false
	}

	for _, name := range []string{"TMUX", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		if os.Getenv(name) != "" {
			return false
		}
	}

	return runtime.GOOS != "linux" || shmDirWritable()
}

// ProbeLocalTransport asks the terminal on fd to read a shared memory object and
// reports whether it could. Like [DetectProtocol], it consumes pending input on
// fd, so call it before anything else reads the terminal.
func ProbeLocalTransport(fd int) bool {
	if !SupportsLocalTransport(FramingDirect) {
		return false
	}

	name, err := createShm(shmProbePrefix, rgbaBytes, func([]byte) {})
	if err != nil {
		return false
	}

	// Terminals without shared memory support leave the object behind.
	defer func() { _ = os.Remove(shmPath(name)) }()

	query := fmt.Sprintf(localProbeFormat, base64.StdEncoding.EncodeToString([]byte(name)))

	return bytes.Contains(queryTerminal(fd, query, FramingDirect), []byte(localProbeOK))
}

// UploadFile returns a sequence that makes the terminal read the PNG at absPath
// itself (a=t, t=f) without displaying it yet.
func UploadFile(id uint32, absPath string) string {
	if id == 0 || absPath == "" {
		return ""
	}

	return fmt.Sprintf(
		"\x1b_Ga=t,f=100,t=f,i=%d,q=2;%s\x1b\\",
		id, base64.StdEncoding.EncodeToString([]byte(absPath)),
	)
}

// UploadShmRGBA copies the pixels of img into a new shared memory object and
// returns a sequence that makes the terminal load it (a=t, t=s) without
// displaying it yet. The terminal unlinks the object after reading it, so every
// returned sequence must be written to the terminal exactly once. It returns
// [ErrShmUnsupported] on systems other than Linux.
func UploadShmRGBA(id uint32, img image.Image) (string, error) {
	if img == nil {
		return "", fmt.Errorf("%w: no image", ErrInvalidUpload)
	}

	size := img.Bounds().Size()
	if id == 0 || size.X <= 0 || size.Y <= 0 {
		return "", fmt.Errorf("%w: id %d, size %dx%d", ErrInvalidUpload, id, size.X, size.Y)
	}

	name, err := createShm(shmImagePrefix, size.X*size.Y*rgbaBytes, func(dst []byte) {
		writeStraightRGBA(dst, img)
	})
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(
		"\x1b_Ga=t,f=32,s=%d,v=%d,t=s,i=%d,q=2;%s\x1b\\",
		size.X, size.Y, id, base64.StdEncoding.EncodeToString([]byte(name)),
	), nil
}

func shmPath(name string) string {
	return filepath.Join(shmDir, name)
}

func shmDirWritable() bool {
	info, err := os.Stat(shmDir)

	return err == nil && info.IsDir() && unix.Access(shmDir, unix.W_OK) == nil
}
