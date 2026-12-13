//go:build (darwin || linux) && (amd64 || arm64)

package media

import (
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	tjcsRGB   int32 = 0
	tjcsYCbCr int32 = 1
	tjcsGray  int32 = 2

	tjpfRGBA int32 = 7

	tjerrWarning int32 = 0

	tjflagFastUpsample  int32 = 256
	tjflagStopOnWarning int32 = 8192
)

var (
	errTurboJPEG = errors.New("turbojpeg")
	turboJPEG    = sync.OnceValue(loadTurboJPEG)
)

type turboJPEGAPI struct {
	initDecompress    func() uintptr
	destroy           func(handle uintptr) int32
	decompressHeader3 func(
		handle uintptr,
		jpegBuf *byte,
		jpegSize uint,
		width *int32,
		height *int32,
		subsamp *int32,
		colorspace *int32,
	) int32
	decompress2 func(
		handle uintptr,
		jpegBuf *byte,
		jpegSize uint,
		dstBuf *byte,
		width int32,
		pitch int32,
		height int32,
		pixelFormat int32,
		flags int32,
	) int32
	getErrorCode func(handle uintptr) int32
	getErrorStr2 func(handle uintptr) string
}

func (tj *turboJPEGAPI) decode(data []byte) (picture, error) {
	// Use the TurboJPEG 2.0+ API so runtime loading works across both
	// libjpeg-turbo 2.x (Ubuntu/Debian LTS) and 3.x.
	handle := tj.initDecompress()
	if handle == 0 {
		return picture{}, tj.formatError(0, "initialize")
	}
	defer tj.destroy(handle)

	var (
		width      int32
		height     int32
		subsamp    int32
		colorspace int32
	)

	src := &data[0]
	size := uint(len(data))

	if tj.decompressHeader3(handle, src, size, &width, &height, &subsamp, &colorspace) != 0 {
		return tj.failure(handle, data, "decode header")
	}

	colorModel, ok := turboColorModel(colorspace)
	// TurboJPEG decodes CMYK only to CMYK pixels, so defer to the standard decoder.
	if !ok {
		return decodeStdJPEG(data)
	}

	w, h := int(width), int(height)
	if err := checkDimensions(w, h); err != nil {
		return picture{}, err
	}

	if w > math.MaxInt/nrgbaPixelSize/h || w > math.MaxInt32/nrgbaPixelSize {
		return picture{}, fmt.Errorf("%w: %dx%d is too large", ErrUnsupported, w, h)
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Warnings, such as a truncated scan, abort the decode so that the standard
	// decoder decides whether a damaged file is accepted. Fast upsampling
	// replicates chroma like image/jpeg, so pixels match the fallback decoder.
	flags := tjflagStopOnWarning | tjflagFastUpsample
	if tj.decompress2(
		handle,
		src,
		size,
		&out.Pix[0],
		width,
		width*nrgbaPixelSize,
		height,
		tjpfRGBA,
		flags,
	) != 0 {
		return tj.failure(handle, data, "decode pixels")
	}

	return picture{still: out, colorModel: colorModel, opaque: true}, nil
}

func (tj *turboJPEGAPI) failure(handle uintptr, data []byte, op string) (picture, error) {
	if tj.getErrorCode(handle) == tjerrWarning {
		return decodeStdJPEG(data)
	}

	return picture{}, tj.formatError(handle, op)
}

func (tj *turboJPEGAPI) formatError(handle uintptr, op string) error {
	return fmt.Errorf("%s: %w: %s", op, errTurboJPEG, tj.getErrorStr2(handle))
}

func decodeJPEG(data []byte) (picture, error) {
	if len(data) == 0 {
		return picture{}, fmt.Errorf("decode pixels: %w", ErrUnsupported)
	}

	tj := turboJPEG()
	if tj == nil {
		return decodeStdJPEG(data)
	}

	return tj.decode(data)
}

func loadTurboJPEG() *turboJPEGAPI {
	for _, name := range turboJPEGLibraries() {
		lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			continue
		}

		api, ok := bindTurboJPEG(lib)
		if ok {
			return api
		}

		_ = purego.Dlclose(lib)
	}

	return nil
}

func turboJPEGLibraries() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"libturbojpeg.0.dylib",
			"libturbojpeg.dylib",
			"/opt/homebrew/opt/jpeg-turbo/lib/libturbojpeg.0.dylib",
			"/usr/local/opt/jpeg-turbo/lib/libturbojpeg.0.dylib",
		}
	}

	return []string{
		"libturbojpeg.so.0",
		"libturbojpeg.so",
	}
}

func bindTurboJPEG(lib uintptr) (*turboJPEGAPI, bool) {
	var api turboJPEGAPI

	bindings := []struct {
		name string
		fn   any
	}{
		{name: "tjInitDecompress", fn: &api.initDecompress},
		{name: "tjDestroy", fn: &api.destroy},
		{name: "tjDecompressHeader3", fn: &api.decompressHeader3},
		{name: "tjDecompress2", fn: &api.decompress2},
		{name: "tjGetErrorCode", fn: &api.getErrorCode},
		{name: "tjGetErrorStr2", fn: &api.getErrorStr2},
	}

	for _, b := range bindings {
		sym, err := purego.Dlsym(lib, b.name)
		if err != nil {
			return nil, false
		}

		purego.RegisterFunc(b.fn, sym)
	}

	return &api, true
}

func turboColorModel(colorspace int32) (string, bool) {
	switch colorspace {
	case tjcsYCbCr:
		return "YCbCr", true
	case tjcsGray:
		return "Gray", true
	case tjcsRGB:
		return "RGBA (8-bit)", true
	default:
		return "", false
	}
}
