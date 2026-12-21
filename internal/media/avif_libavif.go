//go:build (darwin || linux) && (amd64 || arm64)

package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	avifResultOK = int32(0)

	avifDecoderSourceAuto   = int32(0)
	avifDecoderSourceTracks = int32(2)

	avifRGBFormatRGBA = int32(1)

	avifPixelFormatYUV400 = int32(4)

	avifMatrixIdentity = uint16(0)

	avifTransformClap = uint32(1 << 1)
	avifTransformIrot = uint32(1 << 2)
	avifTransformImir = uint32(1 << 3)

	avifRepetitionInfinite = int32(-1)
	avifRepetitionUnknown  = int32(-2)

	avifDiagnosticsSize = 256
	avifMaxThreads      = 8

	avifBitDepth8       = 8
	avifCodecFlagDecode = uint32(1 << 0)
	avifCodecChoiceAuto = int32(0)

	maxStreamFrames     = 100_000
	maxStreamCacheBytes = 32 << 20
	minStreamCacheCount = 2
)

var (
	errLibAVIF      = errors.New("libavif")
	errStreamClosed = errors.New("animation decoder closed")

	libavif = sync.OnceValue(loadLibAVIF)
)

// C ABI structs matching libavif 1.x (SONAME 16) on LP64 platforms.
// Unread C fields are kept as blank placeholders to preserve ABI layout.
type (
	//exhaustruct:optional
	cAVIFRWData struct {
		data *byte
		size uintptr
	}

	cAVIFImageTiming struct {
		timescale            uint64
		_                    float64 // pts
		_                    uint64  // ptsInTimescales
		duration             float64
		durationInTimescales uint64
	}

	//exhaustruct:optional
	cAVIFRGBImage struct {
		_          [2]uint32 // width, height
		depth      uint32
		format     int32
		_          [6]int32 // chroma*, avoidLibYUV, ignoreAlpha, alphaPremultiplied, isFloat
		maxThreads int32
		_          uint32
		pixels     *byte
		rowBytes   uint32
		_          uint32
	}

	cAVIFCropRect struct {
		x      uint32
		y      uint32
		width  uint32
		height uint32
	}

	cAVIFCleanApertureBox struct {
		_ [8]uint32 // width/height/horizOff/vertOff numerators and denominators
	}

	cAVIFDiagnostics struct {
		err [avifDiagnosticsSize]byte
	}

	cAVIFImage struct {
		width              uint32
		height             uint32
		depth              uint32
		yuvFormat          int32
		_                  [2]int32  // yuvRange, yuvChromaSamplePosition
		_                  [3]*byte  // yuvPlanes
		_                  [3]uint32 // yuvRowBytes
		_                  int32     // imageOwnsYUVPlanes
		_                  *byte     // alphaPlane
		_                  uint32    // alphaRowBytes
		_                  [2]int32  // imageOwnsAlphaPlane, alphaPremultiplied
		_                  uint32
		_                  cAVIFRWData // icc
		_                  [2]uint16   // colorPrimaries, transferCharacteristics
		matrixCoefficients uint16
		_                  [3]uint16 // clli (maxCLL, maxPALL), pad
		transformFlags     uint32
		_                  [2]uint32 // pasp
		clap               cAVIFCleanApertureBox
		irotAngle          uint8
		imirAxis           uint8
		_                  [6]byte
		exif               cAVIFRWData
	}

	cAVIFDecoder struct {
		_               int32 // codecChoice
		maxThreads      int32
		_               [3]int32 // requestedSource, allowProgressive, allowIncremental
		ignoreExif      int32
		ignoreXMP       int32
		_               [3]uint32 // imageSizeLimit, imageDimensionLimit, imageCountLimit
		strictFlags     uint32
		_               uint32
		image           *cAVIFImage
		imageIndex      int32
		imageCount      int32
		_               [2]int32         // progressiveState, pad
		imageTiming     cAVIFImageTiming // current frame timing
		_               uint64           // timescale
		_               float64          // duration
		_               uint64           // durationInTimescales
		repetitionCount int32
		alphaPresent    int32
		_               [2]uintptr // ioStats (colorOBUSize, alphaOBUSize)
		diag            cAVIFDiagnostics
	}
)

type libavifAPI struct {
	version                   func() string
	codecName                 func(choice int32, flags uint32) *byte
	resultToString            func(res int32) string
	rwDataSet                 func(raw *cAVIFRWData, data *byte, size uintptr) int32
	rwDataFree                func(raw *cAVIFRWData)
	decoderCreate             func() *cAVIFDecoder
	decoderDestroy            func(dec *cAVIFDecoder)
	decoderSetSource          func(dec *cAVIFDecoder, source int32) int32
	decoderSetIOMemory        func(dec *cAVIFDecoder, data *byte, size uintptr) int32
	decoderSetIOFile          func(dec *cAVIFDecoder, filename string) int32
	decoderParse              func(dec *cAVIFDecoder) int32
	decoderNthImage           func(dec *cAVIFDecoder, frameIndex uint32) int32
	decoderNthImageTiming     func(dec *cAVIFDecoder, frameIndex uint32, timing *cAVIFImageTiming) int32
	rgbImageSetDefaults       func(rgb *cAVIFRGBImage, img *cAVIFImage)
	imageYUVToRGB             func(img *cAVIFImage, rgb *cAVIFRGBImage) int32
	cropRectFromCleanAperture func(
		crop *cAVIFCropRect,
		clap *cAVIFCleanApertureBox,
		imageW uint32,
		imageH uint32,
		diag *cAVIFDiagnostics,
	) int32
	getExifTiffHeaderOffset func(exif *byte, exifSize uintptr, offset *uintptr) int32
}

type avifCachedFrame struct {
	img     image.Image
	lastUse uint64
}

type avifDecoderState struct {
	mu      sync.Mutex
	api     *libavifAPI
	dec     *cAVIFDecoder
	raw     cAVIFRWData
	threads int32
	cache   map[int]*avifCachedFrame
	cap     int
	clock   uint64
}

type avifStream struct {
	state   *avifDecoderState
	cleanup runtime.Cleanup
}

func (s *avifDecoderState) close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.dec != nil {
		s.api.decoderDestroy(s.dec)
		s.dec = nil
	}

	if s.raw.data != nil {
		s.api.rwDataFree(&s.raw)
		s.raw = cAVIFRWData{}
	}

	s.cache = nil
}

func (s *avifDecoderState) frame(index int) (image.Image, error) {
	if index < 0 || index > math.MaxUint32 {
		return nil, errAnimation
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if entry, ok := s.cache[index]; ok {
		s.clock++
		entry.lastUse = s.clock

		return entry.img, nil
	}

	if s.dec == nil {
		return nil, errStreamClosed
	}

	if res := s.api.decoderNthImage(s.dec, uint32(index)); res != avifResultOK {
		return nil, s.api.formatError("decode frame", res, s.dec)
	}

	img, err := s.api.convertImage(s.dec.image, s.threads)
	if err != nil {
		return nil, err
	}

	s.putCache(index, img)

	return img, nil
}

func (s *avifDecoderState) putCache(index int, img image.Image) {
	if s.cap <= 0 {
		return
	}

	if len(s.cache) >= s.cap {
		var (
			oldestKey int
			oldest    uint64
			hasOldest bool
		)

		for k, v := range s.cache {
			if !hasOldest || v.lastUse < oldest {
				oldestKey, oldest, hasOldest = k, v.lastUse, true
			}
		}

		if hasOldest {
			delete(s.cache, oldestKey)
		}
	}

	s.clock++
	s.cache[index] = &avifCachedFrame{img: img, lastUse: s.clock}
}

func (s *avifStream) close() {
	s.cleanup.Stop()
	s.state.close()
}

func avifDimensionsNative(s source) (int, int, bool, error) {
	api := libavif()
	if api == nil {
		return 0, 0, false, nil
	}

	dec := api.decoderCreate()
	if dec == nil {
		return 0, 0, true, fmt.Errorf("create decoder: %w", errLibAVIF)
	}
	defer api.decoderDestroy(dec)

	dec.strictFlags = 0
	dec.ignoreExif = 1
	dec.ignoreXMP = 1

	raw, err := api.setDecoderSource(dec, s)
	if err != nil {
		return 0, 0, true, err
	}

	if raw.data != nil {
		defer api.rwDataFree(&raw)
	}

	if res := api.decoderParse(dec); res != avifResultOK {
		return 0, 0, true, api.formatError("parse avif", res, dec)
	}

	w, h := api.transformedDimensions(dec.image)
	if err := checkDimensions(w, h); err != nil {
		return 0, 0, true, err
	}

	return w, h, true, nil
}

func decodeLibAVIF(data []byte, maxFrames int) (picture, bool, error) {
	api := libavif()
	if api == nil {
		return picture{}, false, nil
	}

	if len(data) == 0 {
		return picture{}, true, fmt.Errorf("decode pixels: %w", ErrUnsupported)
	}

	threads := avifThreadCount()

	dec, raw, err := api.openMemoryDecoder(data, threads, maxFrames)
	if err != nil {
		return picture{}, true, err
	}

	cleanup := func() {
		api.decoderDestroy(dec)
		api.rwDataFree(&raw)
	}

	if _, err := frameLimit(int(dec.image.width), int(dec.image.height), 1); err != nil {
		cleanup()

		return picture{}, true, err
	}

	if res := api.decoderNthImage(dec, 0); res != avifResultOK {
		cleanup()

		return picture{}, true, api.formatError("decode avif", res, dec)
	}

	first, err := api.convertImage(dec.image, threads)
	if err != nil {
		cleanup()

		return picture{}, true, err
	}

	alphaPresent := dec.alphaPresent != 0
	pic := picture{
		still:      first,
		colorModel: avifColorModel(dec.image, alphaPresent),
		exif:       api.parseEXIF(dec.image),
		opaque:     !alphaPresent,
	}

	if maxFrames <= 1 || dec.imageCount <= 1 {
		cleanup()

		return pic, true, nil
	}

	return api.buildStreamPicture(pic, dec, raw, threads, first, alphaPresent), true, nil
}

func (a *libavifAPI) setDecoderSource(dec *cAVIFDecoder, s source) (cAVIFRWData, error) {
	if s.data == nil && s.file != "" {
		if res := a.decoderSetIOFile(dec, s.file); res != avifResultOK {
			return cAVIFRWData{}, a.formatError("open avif", res, dec)
		}

		return cAVIFRWData{}, nil
	}

	if len(s.data) == 0 {
		return cAVIFRWData{}, fmt.Errorf("decode header: %w", ErrUnsupported)
	}

	var raw cAVIFRWData
	if res := a.rwDataSet(&raw, &s.data[0], uintptr(len(s.data))); res != avifResultOK {
		return cAVIFRWData{}, a.formatError("buffer avif", res, dec)
	}

	if res := a.decoderSetIOMemory(dec, raw.data, raw.size); res != avifResultOK {
		a.rwDataFree(&raw)

		return cAVIFRWData{}, a.formatError("set avif input", res, dec)
	}

	return raw, nil
}

func (a *libavifAPI) openMemoryDecoder(
	data []byte,
	threads int32,
	maxFrames int,
) (*cAVIFDecoder, cAVIFRWData, error) {
	dec := a.decoderCreate()
	if dec == nil {
		return nil, cAVIFRWData{}, fmt.Errorf("create decoder: %w", errLibAVIF)
	}

	dec.maxThreads = threads
	dec.strictFlags = 0
	dec.ignoreXMP = 1

	raw, err := a.setDecoderSource(dec, source{file: "", data: data, format: formatAVIF})
	if err != nil {
		a.decoderDestroy(dec)

		return nil, cAVIFRWData{}, err
	}

	if res := a.decoderParse(dec); res != avifResultOK {
		a.decoderDestroy(dec)
		a.rwDataFree(&raw)

		return nil, cAVIFRWData{}, a.formatError("parse avif", res, dec)
	}

	if err := a.preferSequenceTrack(dec, data, maxFrames); err != nil {
		a.decoderDestroy(dec)
		a.rwDataFree(&raw)

		return nil, cAVIFRWData{}, err
	}

	return dec, raw, nil
}

// preferSequenceTrack switches to the track source for animated AVIFs whose
// major brand is "avif" instead of "avis".
func (a *libavifAPI) preferSequenceTrack(dec *cAVIFDecoder, data []byte, maxFrames int) error {
	if maxFrames <= 1 || dec.imageCount > 1 || !bytes.Contains(data, []byte("moov")) {
		return nil
	}

	if a.decoderSetSource(dec, avifDecoderSourceTracks) != avifResultOK {
		return nil
	}

	if a.decoderParse(dec) == avifResultOK && dec.imageCount > 1 {
		return nil
	}

	_ = a.decoderSetSource(dec, avifDecoderSourceAuto)
	if res := a.decoderParse(dec); res != avifResultOK {
		return a.formatError("parse avif", res, dec)
	}

	return nil
}

func (a *libavifAPI) buildStreamPicture(
	pic picture,
	dec *cAVIFDecoder,
	raw cAVIFRWData,
	threads int32,
	first *image.NRGBA,
	alphaPresent bool,
) picture {
	count := min(int(dec.imageCount), maxStreamFrames)
	frames := make([]Frame, count)
	frames[0].Image = first

	for i := range count {
		var timing cAVIFImageTiming
		if a.decoderNthImageTiming(dec, uint32(i), &timing) == avifResultOK {
			frames[i].Delay = avifTimingDelay(timing)
		} else {
			frames[i].Delay = defaultFrameDelay
		}
	}

	bounds := first.Bounds()
	frameBytes := max(bounds.Dx()*bounds.Dy()*rgbaPixelSize, 1)
	cacheCap := max(maxStreamCacheBytes/frameBytes, minStreamCacheCount)

	state := &avifDecoderState{
		mu:      sync.Mutex{},
		api:     a,
		dec:     dec,
		raw:     raw,
		threads: threads,
		cache:   make(map[int]*avifCachedFrame, min(cacheCap, count)),
		cap:     cacheCap,
		clock:   0,
	}
	stream := &avifStream{state: state, cleanup: runtime.Cleanup{}}
	stream.cleanup = runtime.AddCleanup(stream, (*avifDecoderState).close, state)

	pic.hasAlpha = alphaPresent
	pic.frames = frames
	pic.loopCount = avifLoopCount(dec.repetitionCount)
	pic.decodeAnimFrame = func(index int) (image.Image, error) {
		// Retain stream so the GC cleanup cannot run while frames are decoded.
		defer runtime.KeepAlive(stream)

		return stream.state.frame(index)
	}
	pic.closeFn = stream.close

	return pic
}

func (a *libavifAPI) convertImage(img *cAVIFImage, threads int32) (*image.NRGBA, error) {
	w, h := int(img.width), int(img.height)
	if _, err := frameLimit(w, h, 1); err != nil {
		return nil, err
	}

	if w > math.MaxInt/rgbaPixelSize/h || w > math.MaxInt32/rgbaPixelSize {
		return nil, fmt.Errorf("%w: %dx%d is too large", ErrUnsupported, w, h)
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))

	var rgb cAVIFRGBImage
	a.rgbImageSetDefaults(&rgb, img)
	rgb.depth = avifBitDepth8
	rgb.format = avifRGBFormatRGBA
	rgb.maxThreads = threads
	rgb.pixels = &out.Pix[0]
	rgb.rowBytes = img.width * rgbaPixelSize

	res := a.imageYUVToRGB(img, &rgb)

	runtime.KeepAlive(out)

	if res != avifResultOK {
		return nil, a.formatError("convert yuv", res, nil)
	}

	if img.transformFlags&avifTransformClap != 0 {
		var crop cAVIFCropRect
		if a.cropRectFromCleanAperture(&crop, &img.clap, img.width, img.height, nil) != 0 {
			out = cropNRGBA(out, crop)
		}
	}

	if tr := avifImageTransform(img); !tr.IsIdentity() {
		if transformed, ok := ApplyTransform(out, tr).(*image.NRGBA); ok {
			out = transformed
		}
	}

	return out, nil
}

func (a *libavifAPI) transformedDimensions(img *cAVIFImage) (int, int) {
	w, h := int(img.width), int(img.height)
	if img.transformFlags&avifTransformClap != 0 {
		var crop cAVIFCropRect
		if a.cropRectFromCleanAperture(&crop, &img.clap, img.width, img.height, nil) != 0 &&
			crop.width > 0 && crop.height > 0 {
			w, h = int(crop.width), int(crop.height)
		}
	}

	return avifImageTransform(img).Dimensions(w, h)
}

func (a *libavifAPI) parseEXIF(img *cAVIFImage) EXIF {
	if img.exif.data == nil || img.exif.size == 0 {
		return EXIF{}
	}

	var offset uintptr
	if a.getExifTiffHeaderOffset(img.exif.data, img.exif.size, &offset) != avifResultOK ||
		offset >= img.exif.size {
		return EXIF{}
	}

	//nolint:gosec // C-owned EXIF payload inside libavif's avifImage, copied immediately.
	raw := unsafe.Slice(img.exif.data, int(img.exif.size))

	return parseEXIFBlock(raw[int(offset):])
}

func (a *libavifAPI) formatError(op string, res int32, dec *cAVIFDecoder) error {
	if dec != nil {
		if msg := cStringBytes(dec.diag.err[:]); msg != "" {
			return fmt.Errorf("%s: %w: %s (%s)", op, errLibAVIF, a.resultToString(res), msg)
		}
	}

	return fmt.Errorf("%s: %w: %s", op, errLibAVIF, a.resultToString(res))
}

func cropNRGBA(src *image.NRGBA, crop cAVIFCropRect) *image.NRGBA {
	rect := image.Rect(
		int(crop.x),
		int(crop.y),
		int(crop.x+crop.width),
		int(crop.y+crop.height),
	).Intersect(src.Rect)
	if rect.Empty() || rect == src.Rect {
		return src
	}

	dst := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	rowBytes := rect.Dx() * rgbaPixelSize

	for y := range rect.Dy() {
		srcOff := src.PixOffset(rect.Min.X, rect.Min.Y+y)
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+rowBytes], src.Pix[srcOff:srcOff+rowBytes])
	}

	return dst
}

func avifImageTransform(img *cAVIFImage) Transform {
	var tr Transform

	if img.transformFlags&avifTransformIrot != 0 {
		// irot angle is counter-clockwise in 90-degree steps; Transform.Rotate is clockwise.
		ccw := int(img.irotAngle) % 4
		tr.Rotate = ((4 - ccw) % 4) * quarterTurn
	}

	if img.transformFlags&avifTransformImir != 0 {
		switch img.imirAxis {
		case 0:
			tr.FlipV = true
		case 1:
			tr.FlipH = true
		}
	}

	return tr
}

func avifLoopCount(repetitionCount int32) int {
	switch {
	case repetitionCount == avifRepetitionInfinite, repetitionCount == avifRepetitionUnknown:
		return 0
	case repetitionCount < 0:
		return 0
	default:
		return int(repetitionCount) + 1
	}
}

func avifTimingDelay(timing cAVIFImageTiming) time.Duration {
	if timing.timescale > 0 && timing.durationInTimescales > 0 {
		if timing.durationInTimescales <= math.MaxUint64/uint64(time.Second) {
			ns := timing.durationInTimescales * uint64(time.Second) / timing.timescale

			return frameDelay(clampedDuration(ns))
		}
	}

	if timing.duration > 0 {
		return frameDelay(time.Duration(timing.duration * float64(time.Second)))
	}

	return defaultFrameDelay
}

func avifColorModel(img *cAVIFImage, hasAlpha bool) string {
	switch {
	case img.yuvFormat == avifPixelFormatYUV400 && !hasAlpha:
		if img.depth > avifBitDepth8 {
			return fmt.Sprintf("Gray (%d-bit)", img.depth)
		}

		return "Gray"
	case img.matrixCoefficients == avifMatrixIdentity:
		if hasAlpha {
			return fmt.Sprintf("NRGBA (%d-bit)", img.depth)
		}

		return fmt.Sprintf("RGBA (%d-bit)", img.depth)
	case hasAlpha:
		if img.depth > avifBitDepth8 {
			return fmt.Sprintf("NYCbCrA (%d-bit)", img.depth)
		}

		return "NYCbCrA"
	default:
		if img.depth > avifBitDepth8 {
			return fmt.Sprintf("YCbCr (%d-bit)", img.depth)
		}

		return "YCbCr"
	}
}

func avifThreadCount() int32 {
	return int32(min(max(runtime.GOMAXPROCS(0), 1), avifMaxThreads))
}

func cStringBytes(buf []byte) string {
	if before, _, ok := bytes.Cut(buf, []byte{0}); ok {
		return string(before)
	}

	return string(buf)
}

func loadLibAVIF() *libavifAPI {
	for _, name := range libavifLibraries() {
		lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			continue
		}

		api, ok := bindLibAVIF(lib)
		if ok && strings.HasPrefix(api.version(), "1.") &&
			api.codecName(avifCodecChoiceAuto, avifCodecFlagDecode) != nil {
			return api
		}

		_ = purego.Dlclose(lib)
	}

	return nil
}

func libavifLibraries() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"libavif.16.dylib",
			"libavif.dylib",
			"/opt/homebrew/opt/libavif/lib/libavif.16.dylib",
			"/usr/local/opt/libavif/lib/libavif.16.dylib",
		}
	}

	return []string{
		"libavif.so.16",
		"libavif.so",
	}
}

func bindLibAVIF(lib uintptr) (*libavifAPI, bool) {
	var api libavifAPI

	bindings := []struct {
		name string
		fn   any
	}{
		{name: "avifVersion", fn: &api.version},
		{name: "avifCodecName", fn: &api.codecName},
		{name: "avifResultToString", fn: &api.resultToString},
		{name: "avifRWDataSet", fn: &api.rwDataSet},
		{name: "avifRWDataFree", fn: &api.rwDataFree},
		{name: "avifDecoderCreate", fn: &api.decoderCreate},
		{name: "avifDecoderDestroy", fn: &api.decoderDestroy},
		{name: "avifDecoderSetSource", fn: &api.decoderSetSource},
		{name: "avifDecoderSetIOMemory", fn: &api.decoderSetIOMemory},
		{name: "avifDecoderSetIOFile", fn: &api.decoderSetIOFile},
		{name: "avifDecoderParse", fn: &api.decoderParse},
		{name: "avifDecoderNthImage", fn: &api.decoderNthImage},
		{name: "avifDecoderNthImageTiming", fn: &api.decoderNthImageTiming},
		{name: "avifRGBImageSetDefaults", fn: &api.rgbImageSetDefaults},
		{name: "avifImageYUVToRGB", fn: &api.imageYUVToRGB},
		{name: "avifCropRectFromCleanApertureBox", fn: &api.cropRectFromCleanAperture},
		{name: "avifGetExifTiffHeaderOffset", fn: &api.getExifTiffHeaderOffset},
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
