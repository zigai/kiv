package cli

import (
	"context"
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
func readStdinImage(ctx context.Context, in io.Reader, args []string) ([]byte, error) {
	explicit := slices.Contains(args, stdinArg)

	if !explicit && (len(args) > 0 || isCharDevice(in)) {
		return nil, nil
	}

	data, err := readAll(ctx, io.LimitReader(in, maxStdinBytes+1))
	if err != nil {
		return nil, err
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

func readAll(ctx context.Context, in io.Reader) ([]byte, error) {
	var (
		data []byte
		err  error
	)

	done := make(chan struct{})

	// A blocked read cannot be interrupted, so after a signal it is left behind for
	// the exiting process to end.
	go func() {
		defer close(done)

		data, err = io.ReadAll(in)
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("read standard input: %w", ctx.Err())
	case <-done:
	}

	if err != nil {
		return nil, fmt.Errorf("read standard input: %w", err)
	}

	return data, nil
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
