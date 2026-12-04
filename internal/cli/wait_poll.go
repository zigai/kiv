//go:build !darwin

package cli

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

func waitInput(fd int, cancelFD int, timeout time.Duration) (inputWait, error) {
	deadline := time.Now().Add(timeout)

	for {
		ms := -1
		if timeout >= 0 {
			ms = int(max(time.Until(deadline)+time.Millisecond-1, 0) / time.Millisecond)
		}

		//nolint:gosec // File descriptors fit in int32.
		fds := []unix.PollFd{
			{Fd: int32(fd), Events: unix.POLLIN, Revents: 0},
			{Fd: int32(cancelFD), Events: unix.POLLIN, Revents: 0},
		}

		n, err := unix.Poll(fds, ms)

		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return inputReady, fmt.Errorf("wait for terminal input: %w", err)
		case fds[1].Revents != 0:
			return inputCanceled, nil
		case fds[0].Revents != 0:
			return inputReady, nil
		case n == 0:
			return inputTimeout, nil
		}
	}
}
