package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// runConverter feeds the source data on stdin instead of naming the file,
// because magick gives special meaning to characters in file names.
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

		var stderr bytes.Buffer

		cmd := exec.CommandContext(context.Background(), bin, conv.args...)
		cmd.Stdin = bytes.NewReader(s.data)
		cmd.Stdout = out
		cmd.Stderr = &stderr

		err = cmd.Run()
		if err == nil && out.Len() > 0 {
			return nil
		}

		if err == nil {
			err = errNoOutput
		}

		errs = append(
			errs,
			fmt.Errorf("%s: %w: %s", conv.name, err, strings.TrimSpace(stderr.String())),
		)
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

func magickInput(format string, frames string) string {
	return strings.ToLower(format) + ":-" + frames
}
