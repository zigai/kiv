//go:build linux

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/tui"
)

type ptyOutput struct {
	mu   sync.Mutex
	data strings.Builder
	done chan struct{}
}

type viewerRun struct {
	master *os.File
	slave  *os.File
	output *ptyOutput
	model  tui.Model
	cancel context.CancelFunc
	result chan error
}

func openPTY(t *testing.T, cols int, rows int) (*os.File, *os.File) {
	t.Helper()

	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("no pseudo terminals: %v", err)
	}

	// A nonblocking file can be closed while a read waits on it.
	master := os.NewFile(uintptr(fd), "/dev/ptmx")

	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}

	number, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}

	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(number)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
	})

	resizePTY(t, slave, cols, rows)

	return master, slave
}

func resizePTY(t *testing.T, slave *os.File, cols int, rows int) {
	t.Helper()

	size := &unix.Winsize{
		Row:    uint16(rows),
		Col:    uint16(cols),
		Xpixel: uint16(cols * 10),
		Ypixel: uint16(rows * 20),
	}
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, size); err != nil {
		t.Fatal(err)
	}
}

func startPTYRecorder(master *os.File) *ptyOutput {
	out := &ptyOutput{done: make(chan struct{})}

	go func() {
		defer close(out.done)

		buf := make([]byte, 64*1024)

		for {
			n, err := master.Read(buf)

			out.mu.Lock()
			out.data.Write(buf[:n])
			out.mu.Unlock()

			if err != nil {
				return
			}
		}
	}()

	return out
}

func (o *ptyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.data.String()
}

// waitFor returns the output once it holds text after offset.
func (o *ptyOutput) waitFor(t *testing.T, offset int, text string) string {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		out := o.String()
		if strings.Contains(out[offset:], text) {
			return out
		}

		if time.Now().After(deadline) {
			t.Fatalf(
				"output never showed %q; after offset %d it was %q",
				text,
				offset,
				out[offset:],
			)
		}

		time.Sleep(time.Millisecond)
	}
}

func startViewer(t *testing.T, paths []string) *viewerRun {
	t.Helper()

	master, slave := openPTY(t, 80, 24)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	writer := newTermWriter(slave)
	programCtx, cancelProgram := context.WithCancel(ctx)
	model := tui.NewModel(ctx, tui.Options{
		Paths:    paths,
		Protocol: kitty.ProtocolKitty,
		Width:    80,
		Height:   24,
		CellW:    10,
		CellH:    20,
		WriteRaw: writer.writeRaw,
		QuitFast: cancelProgram,
	})
	t.Cleanup(model.Close)

	run := &viewerRun{
		master: master,
		slave:  slave,
		output: startPTYRecorder(master),
		model:  model,
		cancel: cancel,
		result: make(chan error, 1),
	}

	go func() { run.result <- runModel(programCtx, model, slave, writer, int(slave.Fd())) }()

	return run
}

func (v *viewerRun) press(t *testing.T, keys string) int {
	t.Helper()

	offset := len(v.output.String())

	if _, err := v.master.WriteString(keys); err != nil {
		t.Fatal(err)
	}

	return offset
}

func (v *viewerRun) wait(t *testing.T) error {
	t.Helper()

	select {
	case err := <-v.result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer did not exit")

		return nil
	}
}

func writeImages(t *testing.T, names ...string) []string {
	t.Helper()

	dir := t.TempDir()
	paths := make([]string, len(names))

	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
		if err := os.WriteFile(paths[i], pngBytes(t, 40, 30), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return paths
}

func requireOrder(t *testing.T, out string, parts ...string) {
	t.Helper()

	at := 0

	for _, part := range parts {
		i := strings.Index(out[at:], part)
		if i < 0 {
			t.Fatalf("%q does not follow %q in %q", part, parts, out)
		}

		at += i + len(part)
	}
}

func TestRunnerDrivesTheViewer(t *testing.T) {
	paths := writeImages(t, "a.png", "b.png")
	run := startViewer(t, paths)

	before, err := unix.IoctlGetTermios(int(run.slave.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}

	out := run.output.waitFor(t, 0, "a=p,i=1")

	// The first frame goes up with the switch, and the image right after it.
	if !strings.HasPrefix(out, enterSequence+frameStart+"\x1b[1;1H") {
		t.Fatalf("output starts with %q", out[:min(len(out), 120)])
	}

	requireOrder(t, out, frameEnd, "a=t,f=100,i=1", "a=p,i=1")

	raw, err := unix.IoctlGetTermios(int(run.slave.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}

	if raw.Lflag&(unix.ICANON|unix.ECHO|unix.ISIG) != 0 || raw.Iflag&unix.ICRNL != 0 {
		t.Fatalf("the terminal is not in raw mode: %+v", raw)
	}

	offset := run.press(t, "l")
	run.output.waitFor(t, offset, "2/2")
	run.output.waitFor(t, offset, "a=p,i=2")

	offset = run.press(t, "?")
	out = run.output.waitFor(t, offset, "HELP")
	requireOrder(t, out[offset:], "a=d,d=i,i=2", "HELP")

	// Closing the overlay places the image as soon as the frame is drawn.
	offset = run.press(t, "\x1b[27u")
	out = run.output.waitFor(t, offset, "a=p,i=2")
	requireOrder(t, out[offset:], "2/2", frameEnd, "a=p,i=2")

	resizePTY(t, run.slave, 100, 30)

	offset = len(run.output.String())

	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}

	run.output.waitFor(t, offset, "┌"+strings.Repeat("─", 98)+"┐")
	out = run.output.waitFor(t, offset, "a=p,i=2")
	requireOrder(t, out[offset:], "\x1b[30;1H")

	offset = run.press(t, "h")
	run.output.waitFor(t, offset, "1/2")

	run.press(t, "lsq")

	if err := run.wait(t); err != nil {
		t.Fatal(err)
	}

	out = run.output.waitFor(t, 0, exitSequence)
	if !strings.HasSuffix(out, kitty.DeleteAll(kitty.FramingDirect)+exitSequence) {
		t.Fatalf("output ends with %q", out[max(len(out)-120, 0):])
	}

	if marked := run.model.MarkedPaths(); !run.model.Quitting() ||
		!slices.Equal(marked, paths[1:]) {
		t.Fatalf("quitting = %t, marked = %q", run.model.Quitting(), marked)
	}

	after, err := unix.IoctlGetTermios(int(run.slave.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}

	if *after != *before {
		t.Fatalf("termios after the viewer = %+v, want %+v", after, before)
	}
}

func TestRunnerEndsWithoutQuitting(t *testing.T) {
	for _, test := range []struct {
		name string
		end  func(*testing.T, *viewerRun)
	}{
		{"canceled", func(_ *testing.T, run *viewerRun) { run.cancel() }},
		{"terminal closed", func(t *testing.T, run *viewerRun) {
			t.Helper()

			if err := run.master.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := startViewer(t, writeImages(t, "a.png"))
			run.output.waitFor(t, 0, "a=p,i=1")

			test.end(t, run)

			if err := run.wait(t); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}

			if run.model.Quitting() {
				t.Fatal("the viewer reports that the user quit")
			}

			if test.name == "canceled" {
				out := run.output.waitFor(t, 0, exitSequence)
				if !strings.HasSuffix(out, exitSequence) {
					t.Fatalf("output ends with %q", out[max(len(out)-120, 0):])
				}
			}
		})
	}
}
