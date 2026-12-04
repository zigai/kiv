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

	handle := C.tj3InitVersion(C.TJINIT_DECOMPRESS, C.TURBOJPEG_VERSION_NUMBER)
	if handle == nil {
		return picture{}, turboJPEGError(nil, "initialize")
	}
	defer C.tj3Destroy(handle)

	// Warnings, such as a truncated scan, abort the decode so that the standard
	// decoder decides whether a damaged file is accepted. Fast upsampling
	// replicates chroma like image/jpeg, so pixels match builds without cgo.
	if C.tj3Set(handle, C.TJPARAM_STOPONWARNING, 1) != 0 ||
		C.tj3Set(handle, C.TJPARAM_FASTUPSAMPLE, 1) != 0 {
		return picture{}, turboJPEGError(handle, "configure")
	}

	src := (*C.uchar)(unsafe.Pointer(&data[0]))
	if C.tj3DecompressHeader(handle, src, C.size_t(len(data))) != 0 {
		return turboJPEGFailure(handle, data, "decode header")
	}

	colorModel, ok := turboColorModel(C.tj3Get(handle, C.TJPARAM_COLORSPACE))
	// TurboJPEG decodes CMYK only to CMYK pixels and has no 8-bit path for
	// higher precisions, which the standard decoder also rejects.
	if !ok || C.tj3Get(handle, C.TJPARAM_PRECISION) != 8 {
		return decodeStdJPEG(data)
	}

	w := int(C.tj3Get(handle, C.TJPARAM_JPEGWIDTH))
	h := int(C.tj3Get(handle, C.TJPARAM_JPEGHEIGHT))
	if err := checkDimensions(w, h); err != nil {
		return picture{}, err
	}

	if w > math.MaxInt/nrgbaPixelSize/h {
		return picture{}, fmt.Errorf("%w: %dx%d is too large", ErrUnsupported, w, h)
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if C.tj3Decompress8(
		handle,
		src,
		C.size_t(len(data)),
		(*C.uchar)(unsafe.Pointer(&out.Pix[0])),
		C.int(out.Stride),
		C.TJPF_RGBA,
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
	if C.tj3GetErrorCode(handle) == C.TJERR_WARNING {
		return decodeStdJPEG(data)
	}

	return picture{}, turboJPEGError(handle, op)
}

func turboJPEGError(handle C.tjhandle, op string) error {
	return fmt.Errorf("%s: %w: %s", op, errTurboJPEG, C.GoString(C.tj3GetErrorStr(handle)))
}
