//go:build !linux

package kitty

func createShm(string, int, func(dst []byte)) (string, error) {
	return "", ErrShmUnsupported
}
