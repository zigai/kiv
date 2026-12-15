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
	ErrSHMUnsupported = errors.New("shared memory uploads are not supported")
	ErrInvalidUpload  = errors.New("invalid image upload")
)

// PreparedSHM holds the pixels of an image in an unnamed shared memory object
// that nothing outside this process can see until [PreparedSHM.Publish] names
// it. Close it when it is not published.
type PreparedSHM struct {
	file          *os.File
	width, height int
}

// PublishedSHM holds the Kitty upload escape sequence and backing `/dev/shm`
// path produced by [PreparedSHM.Publish].
type PublishedSHM struct {
	Sequence string
	Path     string
}

// SupportsLocalTransport reports whether the environment allows the terminal to
// share files and memory with this process. It does not query the terminal; use
// [ProbeTerminal] to confirm before relying on [UploadFile] or
// [PrepareSHMRGBA].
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

// PrepareSHMRGBA copies the pixels of img into a new unnamed shared memory
// object. It returns [ErrSHMUnsupported] on systems other than Linux.
func PrepareSHMRGBA(img image.Image) (*PreparedSHM, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: no image", ErrInvalidUpload)
	}

	size := img.Bounds().Size()
	if size.X <= 0 || size.Y <= 0 {
		return nil, fmt.Errorf("%w: size %dx%d", ErrInvalidUpload, size.X, size.Y)
	}

	var (
		file *os.File
		err  error
	)

	if pix := contiguousStraightRGBA(img); pix != nil {
		file, err = createUnnamedSHM(pix)
	} else {
		file, err = createUnnamedSHMFunc(size.X*size.Y*rgbaBytes, func(dst []byte) {
			writeStraightRGBA(dst, img)
		})
	}

	if err != nil {
		return nil, err
	}

	return &PreparedSHM{file: file, width: size.X, height: size.Y}, nil
}

// Publish names the object in /dev/shm and returns a sequence that makes the
// terminal load it as image id (a=t, t=s) without displaying it yet, along with
// the object's path. The terminal unlinks the object after reading it, so the
// sequence must be written to the terminal exactly once. A PreparedSHM can be
// published only once.
func (p *PreparedSHM) Publish(id uint32) (PublishedSHM, error) {
	if p == nil || p.file == nil {
		return PublishedSHM{}, fmt.Errorf("%w: shared memory is closed", ErrInvalidUpload)
	}

	if id == 0 {
		return PublishedSHM{}, fmt.Errorf("%w: id %d", ErrInvalidUpload, id)
	}

	name, err := linkSHM(p.file, shmImagePrefix)
	if err != nil {
		return PublishedSHM{}, err
	}

	// The pixels were written through a mapping that is already gone, so a
	// close error cannot lose them.
	_ = p.Close()

	seq := fmt.Sprintf(
		"\x1b_Ga=t,f=32,s=%d,v=%d,t=s,i=%d,q=2;%s\x1b\\",
		p.width, p.height, id, base64.StdEncoding.EncodeToString([]byte(name)),
	)

	return PublishedSHM{Sequence: seq, Path: shmPath(name)}, nil
}

// Close releases an unpublished object. It is safe to call more than once and
// after [PreparedSHM.Publish].
func (p *PreparedSHM) Close() error {
	if p == nil || p.file == nil {
		return nil
	}

	err := p.file.Close()
	p.file = nil

	if err != nil {
		return fmt.Errorf("close shared memory: %w", err)
	}

	return nil
}

func probeLocalTransport(fd int) bool {
	name, err := createSHMProbe()
	if err != nil {
		return false
	}

	// Terminals without shared memory support leave the object behind.
	defer func() { _ = os.Remove(shmPath(name)) }()

	resp := queryTerminal(fd, localProbeQuery(name), FramingDirect)

	return bytes.Contains(resp, []byte(localProbeOK))
}

func localProbeQuery(name string) string {
	return fmt.Sprintf(localProbeFormat, base64.StdEncoding.EncodeToString([]byte(name)))
}

func shmPath(name string) string {
	return filepath.Join(shmDir, name)
}

func shmDirWritable() bool {
	info, err := os.Stat(shmDir)

	return err == nil && info.IsDir() && unix.Access(shmDir, unix.W_OK) == nil
}
