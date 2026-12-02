package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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
func runConverter(s source, out *bytes.Buffer, converters ...converter) error {
	var errs []error

	names := make([]string, 0, len(converters))

	for _, conv := range converters {
		names = append(names, conv.name)

		bin, err := exec.LookPath(conv.name)
		if err != nil {
			continue
		}

		out.Reset()

		if err := conv.run(bin, s, out); err != nil {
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

func (c converter) run(bin string, s source, out *bytes.Buffer) error {
	var stderr bytes.Buffer

	cmd := exec.CommandContext(context.Background(), bin, c.args...)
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
	if err == nil && out.Len() == 0 {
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
