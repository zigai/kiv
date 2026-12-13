//go:build !((darwin || linux) && (amd64 || arm64))

package media

func decodeJPEG(data []byte) (picture, error) {
	return decodeStdJPEG(data)
}
