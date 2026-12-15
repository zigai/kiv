package cli

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

func waitInput(fd int, cancelFD int, timeout time.Duration) (inputWait, error) {
	// macOS poll does not support terminal devices, but select does.
	deadline := time.Now().Add(timeout)

	for {
		var ready unix.FdSet

		ready.Set(fd)
		ready.Set(cancelFD)

		var limit *unix.Timeval

		if timeout >= 0 {
			tv := unix.NsecToTimeval(max(time.Until(deadline), 0).Nanoseconds())
			limit = &tv
		}

		n, err := unix.Select(max(fd, cancelFD)+1, &ready, nil, nil, limit)

		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return inputWaitUnspecified, fmt.Errorf("wait for terminal input: %w", err)
		case ready.IsSet(cancelFD):
			return inputWaitCanceled, nil
		case ready.IsSet(fd):
			return inputWaitReady, nil
		case n == 0:
			return inputWaitTimeout, nil
		}
	}
}
