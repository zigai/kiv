package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/tui"
)

const (
	// Alternate screen, hidden cursor, SGR mouse reports with any-event motion,
	// bracketed paste, grapheme cluster widths, modifyOtherKeys, and Kitty key
	// disambiguation. Keyboard modes belong to the screen they were set on, so
	// they follow the switch.
	enterSequence = "\x1b[?1049h\x1b[?25l\x1b[?1003h\x1b[?1006h\x1b[?2004h\x1b[?2027h" +
		"\x1b[>4;2m\x1b[>1u"
	exitSequence = "\x1b[>4m\x1b[<1u\x1b[?2027l\x1b[?2004l\x1b[?1006l\x1b[?1003l\x1b[?25h" +
		"\x1b[?1049l"

	// Autowrap stays off while a frame is drawn, so that the bottom right cell
	// cannot scroll the screen.
	frameStart  = "\x1b[?2026h\x1b[?7l"
	frameEnd    = "\x1b[0m\x1b[?7h\x1b[?2026l"
	clearScreen = "\x1b[H\x1b[2J"

	// A lone escape is the Esc key unless the rest of a sequence follows this
	// soon. Terminals send whole sequences in one write.
	escTimeout = 15 * time.Millisecond

	inputBufferSize = 4096
	messageBacklog  = 256
)

const (
	inputWaitUnspecified inputWait = iota
	inputWaitReady
	inputWaitTimeout
	inputWaitCanceled
)

var errCommandPanic = errors.New("command panicked")

type inputWait int

type inputErrMsg struct{ err error }

type commandPanicMsg struct {
	value any
	stack []byte
}

//exhaustruct:optional
type runner struct {
	model tui.Model
	out   *termWriter
	msgs  chan tea.Msg
	done  chan struct{}

	width   int
	height  int
	content string
	lines   []string
}

func newRunner(model tui.Model, out *termWriter, width int, height int) *runner {
	return &runner{
		model:  model,
		out:    out,
		msgs:   make(chan tea.Msg, messageBacklog),
		done:   make(chan struct{}),
		width:  width,
		height: height,
	}
}

func runModel(
	ctx context.Context,
	model tui.Model,
	in *os.File,
	out *termWriter,
	sizeFD int,
) error {
	inFD := int(in.Fd())

	restore, err := makeRaw(inFD)
	if err != nil {
		return err
	}
	defer restore()

	cancelRead, cancelWrite, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create input cancel pipe: %w", err)
	}

	size := kitty.DetectWindowSize(sizeFD)
	r := newRunner(model, out, size.Cols, size.Rows)

	defer out.finish(exitSequence)

	var workers sync.WaitGroup

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, unix.SIGWINCH)

	defer func() {
		close(r.done)
		signal.Stop(winch)

		// Closing the pipe wakes the input reader at once.
		_ = cancelWrite.Close()

		workers.Wait()

		_ = cancelRead.Close()
	}()

	workers.Go(func() { r.readInput(inFD, int(cancelRead.Fd())) })
	workers.Go(func() { r.watchSize(winch, sizeFD) })

	return r.run(ctx)
}

func makeRaw(fd int) (func(), error) {
	original, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil, fmt.Errorf("read terminal mode: %w", err)
	}

	raw := *original
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP |
		unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0

	err = unix.IoctlSetTermios(fd, ioctlSetTermios, &raw)
	if err != nil {
		return nil, fmt.Errorf("set raw terminal mode: %w", err)
	}

	// Nothing could report a failure to restore the mode.
	return func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, original) }, nil
}

func (r *runner) run(ctx context.Context) error {
	r.dispatch(r.model.Init()) //nolint:contextcheck // The model holds its session context.

	r.content = r.model.View().Content
	r.out.writeRaw(enterSequence + r.frame(r.content))

	// Images can go up right away, as the first frame is already on the screen.
	r.update(ctx, tui.AltScreenEnteredMsg{})

	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case msg := <-r.msgs:
			stop, err := r.handle(ctx, msg)
			if stop || err != nil {
				return err
			}
		}
	}

	return nil
}

func (r *runner) handle(ctx context.Context, msg tea.Msg) (bool, error) {
	switch msg := msg.(type) {
	case nil:
	case tea.QuitMsg:
		return true, nil
	case tea.BatchMsg:
		for _, cmd := range msg {
			r.dispatch(cmd)
		}
	case tea.RawMsg:
		r.out.writeRaw(fmt.Sprint(msg.Msg))
	case inputErrMsg:
		return true, msg.err
	case commandPanicMsg:
		return true, fmt.Errorf("%w: %v\n\n%s", errCommandPanic, msg.value, msg.stack)
	case tea.WindowSizeMsg:
		if msg.Width != r.width || msg.Height != r.height {
			r.width, r.height = msg.Width, msg.Height
			r.lines = nil
		}

		r.update(ctx, msg)
	default:
		r.update(ctx, msg)
	}

	return false, nil
}

func (r *runner) update(ctx context.Context, msg tea.Msg) {
	// Copies of the model share its state, so the returned one is not needed.
	_, cmd := r.model.Update(msg) //nolint:contextcheck // The model holds its session context.
	r.dispatch(cmd)

	// A quit wrote its cleanup already, and nothing may follow it.
	if ctx.Err() != nil {
		return
	}

	r.render()

	if r.model.NeedsPaint() {
		//nolint:contextcheck // The model holds its session context.
		_, cmd = r.model.Update(tui.FrameFlushedMsg{})
		r.dispatch(cmd)
		r.render()
	}
}

func (r *runner) render() {
	content := r.model.View().Content
	if content == r.content && r.lines != nil {
		return
	}

	r.content = content
	r.out.writeRaw(r.frame(content))
}

func (r *runner) frame(content string) string {
	if content == "" {
		r.lines = []string{}

		return clearScreen
	}

	lines := strings.Split(content, "\n")

	var out strings.Builder

	out.WriteString(frameStart)

	for i, line := range lines {
		if i < len(r.lines) && r.lines[i] == line {
			continue
		}

		out.WriteString("\x1b[")
		out.WriteString(strconv.Itoa(i + 1))
		out.WriteString(";1H")
		out.WriteString(line)
	}

	out.WriteString(frameEnd)

	r.lines = lines

	return out.String()
}

func (r *runner) dispatch(cmd tea.Cmd) {
	if cmd == nil {
		return
	}

	go func() {
		defer func() {
			if value := recover(); value != nil {
				r.send(commandPanicMsg{value: value, stack: debug.Stack()})
			}
		}()

		r.send(cmd())
	}()
}

func (r *runner) send(msg tea.Msg) {
	select {
	case r.msgs <- msg:
	case <-r.done:
	}
}

func (r *runner) readInput(fd int, cancelFD int) {
	var (
		parser  inputParser
		pending []byte
	)

	buf := make([]byte, inputBufferSize)

	for {
		timeout := time.Duration(-1)
		if len(pending) > 0 && !parser.pasting {
			timeout = escTimeout
		}

		wait, err := waitInput(fd, cancelFD, timeout)
		if err != nil {
			r.send(inputErrMsg{err: err})

			return
		}

		switch wait {
		case inputWaitCanceled:
			return
		case inputWaitTimeout:
			parser.flush(pending, r.send)
			pending = pending[:0]

			continue
		case inputWaitReady:
		case inputWaitUnspecified:
			continue
		}

		n, err := unix.Read(fd, buf)

		switch {
		case errors.Is(err, unix.EINTR), errors.Is(err, unix.EAGAIN):
			continue
		case n == 0, errors.Is(err, unix.EIO):
			// The terminal is gone, as when its window closes.
			r.send(inputErrMsg{err: nil})

			return
		case err != nil:
			r.send(inputErrMsg{err: fmt.Errorf("read terminal: %w", err)})

			return
		}

		pending = append(pending, buf[:n]...)
		used := parser.parse(pending, r.send)
		pending = pending[:copy(pending, pending[used:])]
	}
}

func (r *runner) watchSize(winch <-chan os.Signal, fd int) {
	// The first report catches a resize that came before the signal handler.
	for {
		if size := kitty.DetectWindowSize(fd); size.Cols > 0 && size.Rows > 0 {
			r.send(tea.WindowSizeMsg{Width: size.Cols, Height: size.Rows})
		}

		select {
		case <-winch:
		case <-r.done:
			return
		}
	}
}
