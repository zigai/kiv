package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

const (
	stdinArg      = "-"
	maxStdinMiB   = 256
	maxStdinBytes = maxStdinMiB << 20
)

var (
	errStdinEmpty    = errors.New("no image data on standard input")
	errStdinTooLarge = errors.New("standard input is too large")
	errStdinMixed    = errors.New("cannot combine - with other arguments")
)

// readStdinImage returns the image data on standard input, or nil when the
// arguments and the kind of input do not call for reading it.
func readStdinImage(in io.Reader, args []string) ([]byte, error) {
	explicit := slices.Contains(args, stdinArg)

	switch {
	case explicit && len(args) > 1:
		return nil, errStdinMixed
	case !explicit && (len(args) > 0 || isCharDevice(in)):
		return nil, nil
	}

	data, err := io.ReadAll(io.LimitReader(in, maxStdinBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read standard input: %w", err)
	}

	switch {
	case len(data) > maxStdinBytes:
		return nil, fmt.Errorf("%w: the limit is %d MiB", errStdinTooLarge, maxStdinMiB)
	case len(data) > 0:
		return data, nil
	case explicit:
		return nil, errStdinEmpty
	default:
		return nil, nil
	}
}

func isCharDevice(in io.Reader) bool {
	file, ok := in.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()

	// A closed standard input has nothing to read either.
	return err != nil || info.Mode()&os.ModeCharDevice != 0
}
