//go:build !linux

package kitty

import "os"

func writeUnnamedShm([]byte) (*os.File, error) {
	return nil, ErrShmUnsupported
}

func createUnnamedShm(int, func(dst []byte)) (*os.File, error) {
	return nil, ErrShmUnsupported
}

func createShmProbe() (string, error) {
	return "", ErrShmUnsupported
}

func linkShm(*os.File, string) (string, error) {
	return "", ErrShmUnsupported
}
