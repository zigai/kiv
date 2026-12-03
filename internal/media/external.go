package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	defaultConverterTimeout = 30 * time.Second
	converterWaitDelay      = time.Second
)

// ErrNoConverter reports that a format needs an external program and none of
// the supported ones are installed.
var ErrNoConverter = errors.New("no converter installed")

var errNoOutput = errors.New("produced no output")

type converter struct {
	name string
	args []string
}

// runConverter feeds the source on stdin instead of naming the file, because
// magick gives special meaning to characters in file names. A source without
// loaded data is streamed from its file.
func runConverter(
	ctx context.Context,
	s source,
	out *bytes.Buffer,
	converters ...converter,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("convert %s image: %w", s.format, err)
	}

	var errs []error

	names := make([]string, 0, len(converters))

	for _, conv := range converters {
		names = append(names, conv.name)

		bin, err := exec.LookPath(conv.name)
		if err != nil {
			continue
		}

		out.Reset()

		if err := conv.run(ctx, bin, s, out); err != nil {
			if ctx.Err() != nil {
				return err
			}

			errs = append(errs, err)

			continue
		}

		return nil
	}

	if len(errs) == 0 {
		return fmt.Errorf(
			"%w: %s images need %s",
			ErrNoConverter,
			s.format,
			strings.Join(names, " or "),
		)
	}

	return errors.Join(errs...)
}

func (c converter) run(ctx context.Context, bin string, s source, out *bytes.Buffer) error {
	cmdCtx := ctx

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc

		cmdCtx, cancel = context.WithTimeout(ctx, defaultConverterTimeout)
		defer cancel()
	}

	var stderr bytes.Buffer

	cmd := exec.CommandContext(cmdCtx, bin, c.args...)
	// A killed converter's own children can keep its output pipes open.
	cmd.WaitDelay = converterWaitDelay
	cmd.Stdin = bytes.NewReader(s.data)
	cmd.Stdout = out
	cmd.Stderr = &stderr

	if s.data == nil && s.file != "" {
		f, err := os.Open(s.file)
		if err != nil {
			return fmt.Errorf("open %q: %w", s.file, err)
		}
		defer func() { _ = f.Close() }()

		cmd.Stdin = f
	}

	err := cmd.Run()

	switch {
	case err != nil && cmdCtx.Err() != nil:
		// Run reports a killed process as "signal: killed".
		err = cmdCtx.Err()
	case err == nil && out.Len() == 0:
		err = errNoOutput
	}

	if err != nil {
		return fmt.Errorf("%s: %w: %s", c.name, err, strings.TrimSpace(stderr.String()))
	}

	return nil
}

func magickInput(format string, frames string) string {
	return strings.ToLower(format) + ":-" + frames
}
