//go:build !linux

package kitty

import "os"

func createUnnamedSHM([]byte) (*os.File, error) {
	return nil, ErrSHMUnsupported
}

func createUnnamedSHMFunc(int, func(dst []byte)) (*os.File, error) {
	return nil, ErrSHMUnsupported
}

func createSHMProbe() (string, error) {
	return "", ErrSHMUnsupported
}

func linkSHM(*os.File, string) (string, error) {
	return "", ErrSHMUnsupported
}
