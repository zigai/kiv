package kitty_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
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
