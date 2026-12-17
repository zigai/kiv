//go:build !((darwin || linux) && (amd64 || arm64))

package media

func avifDimensionsNative(s source) (int, int, bool, error) {
	return 0, 0, false, nil
}

func decodeLibAVIF(data []byte, maxFrames int) (picture, bool, error) {
	return picture{}, false, nil
}
