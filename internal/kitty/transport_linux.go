package kitty

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

var shmSequence atomic.Uint64

func writeUnnamedShm(data []byte) (*os.File, error) {
	file, err := openUnnamedShm()
	if err != nil {
		return nil, err
	}

	if _, err := file.Write(data); err != nil {
		_ = file.Close()

		return nil, fmt.Errorf("write shared memory: %w", err)
	}

	return file, nil
}

// The object gets its name only once it is complete, so an interrupted or
// abandoned conversion leaves nothing behind in /dev/shm.
func createUnnamedShm(size int, fill func(dst []byte)) (*os.File, error) {
	file, err := openUnnamedShm()
	if err != nil {
		return nil, err
	}

	err = fillShm(file, size, fill)
	if err != nil {
		_ = file.Close()

		return nil, fmt.Errorf("write shared memory: %w", err)
	}

	return file, nil
}

func createShmProbe() (string, error) {
	file, err := openUnnamedShm()
	if err != nil {
		return "", err
	}

	defer func() { _ = file.Close() }()

	_, err = file.Write(make([]byte, rgbaBytes))
	if err != nil {
		return "", fmt.Errorf("write shared memory: %w", err)
	}

	return linkShm(file, shmProbePrefix)
}

func openUnnamedShm() (*os.File, error) {
	file, err := os.OpenFile(shmDir, os.O_RDWR|unix.O_TMPFILE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create shared memory: %w", err)
	}

	return file, nil
}

func fillShm(file *os.File, size int, fill func(dst []byte)) error {
	err := file.Truncate(int64(size))
	if err != nil {
		return fmt.Errorf("resize: %w", err)
	}

	err = reserveShm(file, size)
	if err != nil {
		return err
	}

	dst, err := unix.Mmap(
		int(file.Fd()), 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED,
	)
	if err != nil {
		return fmt.Errorf("map: %w", err)
	}

	fill(dst)

	err = unix.Munmap(dst)
	if err != nil {
		return fmt.Errorf("unmap: %w", err)
	}

	return nil
}

// Writing to a mapped page that a full /dev/shm cannot back kills the process
// with SIGBUS, so the pages are reserved while a shortage is still an error.
func reserveShm(file *os.File, size int) error {
	for {
		err := unix.Fallocate(int(file.Fd()), 0, 0, int64(size))
		if errors.Is(err, unix.EINTR) {
			continue
		}

		if err != nil {
			return fmt.Errorf("reserve: %w", err)
		}

		return nil
	}
}

func linkShm(file *os.File, prefix string) (string, error) {
	source := fmt.Sprintf("/proc/self/fd/%d", file.Fd())

	for {
		name := fmt.Sprintf("/%s-%d-%d", prefix, os.Getpid(), shmSequence.Add(1))

		err := unix.Linkat(
			unix.AT_FDCWD, source, unix.AT_FDCWD, shmPath(name), unix.AT_SYMLINK_FOLLOW,
		)
		// PIDs repeat over time and across containers that share /dev/shm.
		if errors.Is(err, unix.EEXIST) {
			continue
		}

		if err != nil {
			return "", fmt.Errorf("name shared memory: %w", err)
		}

		return name, nil
	}
}
