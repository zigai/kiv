//go:build cgo && linux

package media

/*
#cgo pkg-config: libturbojpeg
#include <turbojpeg.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"image"
	"math"
	"unsafe"
)

var errTurboJPEG = errors.New("turbojpeg")

func decodeJPEG(data []byte) (picture, error) {
	if len(data) == 0 {
		return picture{}, fmt.Errorf("decode pixels: %w", ErrUnsupported)
	}

	// Use the TurboJPEG 2.0+ API so cgo builds work across both libjpeg-turbo
	// 2.x (Ubuntu/Debian LTS) and 3.x.
	handle := C.tjInitDecompress()
	if handle == nil {
		return picture{}, turboJPEGError(nil, "initialize")
	}
	defer C.tjDestroy(handle)

	var (
		width      C.int
		height     C.int
		subsamp    C.int
		colorspace C.int
	)

	src := (*C.uchar)(unsafe.Pointer(&data[0]))
	size := C.ulong(len(data))

	if C.tjDecompressHeader3(handle, src, size, &width, &height, &subsamp, &colorspace) != 0 {
		return turboJPEGFailure(handle, data, "decode header")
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

	if w > math.MaxInt/nrgbaPixelSize/h {
		return picture{}, fmt.Errorf("%w: %dx%d is too large", ErrUnsupported, w, h)
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Warnings, such as a truncated scan, abort the decode so that the standard
	// decoder decides whether a damaged file is accepted. Fast upsampling
	// replicates chroma like image/jpeg, so pixels match builds without cgo.
	flags := C.int(C.TJFLAG_STOPONWARNING | C.TJFLAG_FASTUPSAMPLE)
	if C.tjDecompress2(
		handle,
		src,
		size,
		(*C.uchar)(unsafe.Pointer(&out.Pix[0])),
		width,
		C.int(out.Stride),
		height,
		C.TJPF_RGBA,
		flags,
	) != 0 {
		return turboJPEGFailure(handle, data, "decode pixels")
	}

	return picture{still: out, colorModel: colorModel, opaque: true}, nil
}

func turboColorModel(colorspace C.int) (string, bool) {
	switch colorspace {
	case C.TJCS_YCbCr:
		return "YCbCr", true
	case C.TJCS_GRAY:
		return "Gray", true
	case C.TJCS_RGB:
		return "RGBA (8-bit)", true
	default:
		return "", false
	}
}

func turboJPEGFailure(handle C.tjhandle, data []byte, op string) (picture, error) {
	if C.tjGetErrorCode(handle) == C.TJERR_WARNING {
		return decodeStdJPEG(data)
	}

	return picture{}, turboJPEGError(handle, op)
}

func turboJPEGError(handle C.tjhandle, op string) error {
	return fmt.Errorf("%s: %w: %s", op, errTurboJPEG, C.GoString(C.tjGetErrorStr2(handle)))
}
