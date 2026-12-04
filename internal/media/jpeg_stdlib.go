//go:build !cgo || !linux

package media

func decodeJPEG(data []byte) (picture, error) {
	return decodeStdJPEG(data)
}
