package media

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
)

const (
	BackgroundDark Background = iota // default: black backdrop
	BackgroundLight
	BackgroundChecker
)

const (
	quarterTurn      = 90
	halfTurn         = 180
	threeQuarterTurn = 270
	fullTurn         = 360

	checkerSize   = 8
	rgbaPixelSize = 4

	darkLevel         = 0x00
	lightLevel        = 0xf2
	checkerLightLevel = 0xcc
	checkerDarkLevel  = 0x99

	// pngShrinkMargin leaves headroom when scaling down an image whose encoded
	// PNG still exceeded MaxBytes.
	pngShrinkMargin = 0.85
)

// ErrInvalidBackground reports an unknown background name.
var ErrInvalidBackground = errors.New("invalid background")

// Background is the backdrop shown behind transparent pixels.
type Background int

// Transform describes a view of an image: the rotation is applied first, then
// the flips, so FlipH and FlipV always mirror what is on screen.
type Transform struct {
	Rotate int // clockwise degrees: 0, 90, 180, or 270
	FlipH  bool
	FlipV  bool
}

func ParseBackground(s string) (Background, error) {
	switch strings.ToLower(s) {
	case "dark":
		return BackgroundDark, nil
	case "light":
		return BackgroundLight, nil
	case "checker":
		return BackgroundChecker, nil
	default:
		return BackgroundDark, fmt.Errorf(
			"%w %q: want dark, light, or checker",
			ErrInvalidBackground,
			s,
		)
	}
}

func (b Background) String() string {
	switch b {
	case BackgroundDark:
		return "dark"
	case BackgroundLight:
		return "light"
	case BackgroundChecker:
		return "checker"
	default:
		return fmt.Sprintf("Background(%d)", int(b))
	}
}

func (t Transform) IsIdentity() bool {
	return t.quarters() == 0 && !t.FlipH && !t.FlipV
}

// RotateCW turns the view as displayed. Rotating a mirrored view exchanges the
// horizontal and vertical flips.
func (t Transform) RotateCW() Transform {
	return t.turn(quarterTurn)
}

// RotateCCW is the inverse of [Transform.RotateCW].
func (t Transform) RotateCCW() Transform {
	return t.turn(threeQuarterTurn)
}

func (t Transform) ToggleFlipH() Transform {
	t.FlipH = !t.FlipH

	return t
}

func (t Transform) ToggleFlipV() Transform {
	t.FlipV = !t.FlipV

	return t
}

// Dimensions returns the size of a w by h image after the transform.
func (t Transform) Dimensions(w int, h int) (int, int) {
	if t.quarters()%2 == 1 {
		return h, w
	}

	return w, h
}

// Label returns a short description such as "90° H", or "" for no transform.
func (t Transform) Label() string {
	var parts []string
	if q := t.quarters(); q != 0 {
		parts = append(parts, fmt.Sprintf("%d°", q*quarterTurn))
	}

	if t.FlipH {
		parts = append(parts, "H")
	}

	if t.FlipV {
		parts = append(parts, "V")
	}

	return strings.Join(parts, " ")
}

func (t Transform) turn(degrees int) Transform {
	return Transform{
		Rotate: (t.quarters()*quarterTurn + degrees) % fullTurn,
		FlipH:  t.FlipV,
		FlipV:  t.FlipH,
	}
}

func (t Transform) quarters() int {
	return (t.Rotate%fullTurn + fullTurn) % fullTurn / quarterTurn
}

// ApplyTransform returns the transformed pixels as *[image.NRGBA], or src itself
// when tr changes nothing.
func ApplyTransform(src image.Image, tr Transform) image.Image {
	if tr.IsIdentity() {
		return src
	}

	in := toNRGBA(src)
	srcW, srcH := in.Rect.Dx(), in.Rect.Dy()
	dstW, dstH := tr.Dimensions(srcW, srcH)
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	sourceOffset := func(x, y int) int {
		if tr.FlipH {
			x = dstW - 1 - x
		}

		if tr.FlipV {
			y = dstH - 1 - y
		}

		switch tr.quarters() * quarterTurn {
		case quarterTurn:
			x, y = y, srcH-1-x
		case halfTurn:
			x, y = srcW-1-x, srcH-1-y
		case threeQuarterTurn:
			x, y = srcW-1-y, x
		}

		return y*in.Stride + x*nrgbaPixelSize
	}

	// The mapping is linear, so two steps describe it for every pixel.
	origin := sourceOffset(0, 0)
	stepX := sourceOffset(1, 0) - origin
	stepY := sourceOffset(0, 1) - origin

	for y := range dstH {
		from := origin + y*stepY
		row := out.Pix[y*out.Stride:][:dstW*nrgbaPixelSize]

		for to := 0; to < len(row); to += nrgbaPixelSize {
			*(*[nrgbaPixelSize]byte)(row[to:]) = [nrgbaPixelSize]byte(in.Pix[from:])
			from += stepX
		}
	}

	return out
}

// CompositeBackground flattens src onto bg, or returns src itself when it has
// no transparency.
func CompositeBackground(src image.Image, bg Background) image.Image {
	if isOpaque(src) {
		return src
	}

	bounds := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))

	switch bg {
	case BackgroundLight:
		draw.Draw(
			out,
			out.Rect,
			image.NewUniform(color.Gray{Y: lightLevel}),
			image.Pt(0, 0),
			draw.Src,
		)
	case BackgroundChecker:
		fillChecker(out)
	case BackgroundDark:
		draw.Draw(
			out,
			out.Rect,
			image.NewUniform(color.Gray{Y: darkLevel}),
			image.Pt(0, 0),
			draw.Src,
		)
	}

	draw.Draw(out, out.Rect, src, bounds.Min, draw.Over)

	return out
}

// Render returns the pixels and PNG encoding of a frame. An untransformed
// static image on the dark background keeps its original PNG bytes, or encodes
// them on first use, including any transparency, and returns SourceImage, which
// is nil for pixels decoded on demand.
func (img *Image) Render(frameIdx int, tr Transform, bg Background) (image.Image, []byte, error) {
	rendered, pngBytes, err := img.render(frameIdx, tr, bg)
	if err != nil {
		return nil, nil, fmt.Errorf("render %q: %w", img.Path, err)
	}

	return rendered, pngBytes, nil
}

// RenderLimits bounds the dimensions and byte size of a rendered image. Zero
// values leave the corresponding limit unbounded.
//
//exhaustruct:optional
type RenderLimits struct {
	MaxDim   int   // maximum width or height in pixels
	MaxBytes int64 // maximum decoded RGBA bytes and encoded PNG bytes
}

// RenderCapped behaves like [Image.Render] while downscaling the output so its
// dimensions, decoded RGBA pixels, and PNG payload fit within limits. It
// returns the pixel dimensions of the encoded PNG.
func (img *Image) RenderCapped(
	frameIdx int,
	tr Transform,
	bg Background,
	limits RenderLimits,
) (int, int, []byte, error) {
	w, h := tr.Dimensions(img.Width, img.Height)
	dstW, dstH := fitLimits(w, h, limits)

	if dstW == w && dstH == h {
		_, pngBytes, err := img.Render(frameIdx, tr, bg)
		if err != nil {
			return 0, 0, nil, err
		}

		if limits.MaxBytes <= 0 || int64(len(pngBytes)) <= limits.MaxBytes {
			return w, h, pngBytes, nil
		}
	}

	rendered := img.RenderImage(frameIdx, tr, bg)

	return img.encodeCapped(rendered, dstW, dstH, limits.MaxBytes)
}

// RenderImageCapped behaves like [Image.RenderImage] while downscaling the
// result to fit within limits.
func (img *Image) RenderImageCapped(
	frameIdx int,
	tr Transform,
	bg Background,
	limits RenderLimits,
) image.Image {
	rendered := img.RenderImage(frameIdx, tr, bg)
	bounds := rendered.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()

	dstW, dstH := fitLimits(srcW, srcH, limits)
	if dstW == srcW && dstH == srcH {
		return rendered
	}

	return downscaleThumbnail(rendered, !img.HasAlpha, dstW, dstH)
}

func (img *Image) encodeCapped(
	rendered image.Image,
	dstW int,
	dstH int,
	maxBytes int64,
) (int, int, []byte, error) {
	bounds := rendered.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	curW, curH := dstW, dstH

	for {
		out := rendered
		if curW != srcW || curH != srcH {
			out = downscaleThumbnail(rendered, !img.HasAlpha, curW, curH)
		}

		level := png.BestSpeed
		if maxBytes > 0 && curW == srcW && curH == srcH {
			level = png.DefaultCompression
		}

		pngBytes, err := encodePNG(out, level)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("render %q: %w", img.Path, err)
		}

		if maxBytes <= 0 || int64(len(pngBytes)) <= maxBytes || (curW <= 1 && curH <= 1) {
			return curW, curH, pngBytes, nil
		}

		curPixels := int64(curW) * int64(curH)
		ratio := float64(maxBytes) / float64(len(pngBytes)) * pngShrinkMargin
		scaled := int64(float64(curPixels) * ratio)
		nextPixels := max(min(scaled, curPixels-1), 1)
		curW, curH = fitPixelBudget(curW, curH, nextPixels)
	}
}

func fitLimits(w int, h int, limits RenderLimits) (int, int) {
	if w <= 0 || h <= 0 {
		return w, h
	}

	dstW, dstH := w, h

	if limits.MaxDim > 0 && max(dstW, dstH) > limits.MaxDim {
		if dstW >= dstH {
			dstH = min(
				limits.MaxDim,
				max(1, int(math.Round(float64(dstH)*float64(limits.MaxDim)/float64(dstW)))),
			)
			dstW = limits.MaxDim
		} else {
			dstW = min(
				limits.MaxDim,
				max(1, int(math.Round(float64(dstW)*float64(limits.MaxDim)/float64(dstH)))),
			)
			dstH = limits.MaxDim
		}
	}

	if limits.MaxBytes > 0 {
		maxPixels := max(limits.MaxBytes/rgbaPixelSize, 1)
		dstW, dstH = fitPixelBudget(dstW, dstH, maxPixels)
	}

	return dstW, dstH
}

func fitPixelBudget(w int, h int, maxPixels int64) (int, int) {
	if w <= 0 || h <= 0 || int64(w)*int64(h) <= maxPixels {
		return w, h
	}

	scale := math.Sqrt(float64(maxPixels) / (float64(w) * float64(h)))
	dstW := max(1, int(math.Floor(float64(w)*scale)))
	dstH := max(1, int(math.Floor(float64(h)*scale)))

	if int64(dstW)*int64(dstH) > maxPixels {
		if dstW >= dstH {
			dstW = max(1, int(maxPixels/int64(dstH)))
		} else {
			dstH = max(1, int(maxPixels/int64(dstW)))
		}
	}

	return dstW, dstH
}

// RenderImage is [Image.Render] without the PNG encoding.
func (img *Image) RenderImage(frameIdx int, tr Transform, bg Background) image.Image {
	return img.renderFrame(img.FrameImage(frameIdx), tr, bg)
}

func (img *Image) render(frameIdx int, tr Transform, bg Background) (image.Image, []byte, error) {
	untouched := tr.IsIdentity() && (bg == BackgroundDark || !img.HasAlpha)

	if untouched && !img.IsAnimated() {
		pngBytes, err := img.stillPNG()

		return img.SourceImage, pngBytes, err
	}

	frame, err := img.decodeFrame(frameIdx)
	if err != nil {
		return nil, nil, err
	}

	rendered := img.renderFrame(frame, tr, bg)

	if !img.IsAnimated() && rendered == frame {
		// An alpha channel can turn out to be fully opaque.
		pngBytes, err := img.stillPNG()

		return rendered, pngBytes, err
	}

	pngBytes, err := img.encodeFrame(frameIdx, rendered, untouched)

	return rendered, pngBytes, err
}

func (img *Image) stillPNG() ([]byte, error) {
	// Holding the lock while encoding keeps concurrent callers from repeating it.
	img.framePNGMu.Lock()
	defer img.framePNGMu.Unlock()

	if len(img.PNGBytes) > 0 {
		return img.PNGBytes, nil
	}

	// The loader never decodes, so decodeStill may call stillPNG for its bytes.
	if img.loadPNG != nil {
		data, err := img.loadPNG()
		if err != nil {
			return nil, err
		}

		img.PNGBytes = data

		return data, nil
	}

	still, err := img.decodeFrame(0)
	if err != nil {
		return nil, err
	}

	pngBytes, err := encodePNG(still, png.BestSpeed)
	if err != nil {
		return nil, err
	}

	img.PNGBytes = pngBytes

	return pngBytes, nil
}

func (img *Image) renderFrame(frame image.Image, tr Transform, bg Background) image.Image {
	out := ApplyTransform(frame, tr)
	if !img.HasAlpha {
		return out
	}

	return CompositeBackground(out, bg)
}

func (img *Image) encodeFrame(idx int, rendered image.Image, cacheable bool) ([]byte, error) {
	if !cacheable {
		return encodePNG(rendered, png.BestSpeed)
	}

	if cached := img.cachedFramePNG(idx); cached != nil {
		return cached, nil
	}

	pngBytes, err := encodePNG(rendered, png.BestSpeed)
	if err != nil {
		return nil, err
	}

	img.cacheFramePNG(idx, pngBytes)

	return pngBytes, nil
}

func (img *Image) cachedFramePNG(idx int) []byte {
	img.framePNGMu.Lock()
	defer img.framePNGMu.Unlock()

	return img.Frames[img.wrapFrame(idx)].PNGBytes
}

func (img *Image) cacheFramePNG(idx int, pngBytes []byte) {
	img.framePNGMu.Lock()
	defer img.framePNGMu.Unlock()

	img.Frames[img.wrapFrame(idx)].PNGBytes = pngBytes
}

func orientationTransform(orientation int) Transform {
	switch orientation {
	case 2: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: 0, FlipH: true, FlipV: false}
	case 3: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: halfTurn, FlipH: false, FlipV: false}
	case 4: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: 0, FlipH: false, FlipV: true}
	case 5: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: quarterTurn, FlipH: true, FlipV: false}
	case 6: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: quarterTurn, FlipH: false, FlipV: false}
	case 7: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: threeQuarterTurn, FlipH: true, FlipV: false}
	case 8: //nolint:mnd // EXIF orientation values
		return Transform{Rotate: threeQuarterTurn, FlipH: false, FlipV: false}
	default:
		return Transform{}
	}
}

func fillChecker(dst *image.RGBA) {
	width := dst.Rect.Dx()
	evenRow := checkerRow(width, checkerLightLevel, checkerDarkLevel)
	oddRow := checkerRow(width, checkerDarkLevel, checkerLightLevel)

	for y := range dst.Rect.Dy() {
		row := evenRow
		if y/checkerSize%2 == 1 {
			row = oddRow
		}

		copy(dst.Pix[y*dst.Stride:], row)
	}
}

func checkerRow(width int, first uint8, second uint8) []byte {
	row := make([]byte, 0, width*rgbaPixelSize)

	for x := range width {
		level := first
		if x/checkerSize%2 == 1 {
			level = second
		}

		row = append(row, level, level, level, opaque)
	}

	return row
}

func toNRGBA(src image.Image) *image.NRGBA {
	if img, ok := src.(*image.NRGBA); ok && img.Rect.Min == image.Pt(0, 0) {
		return img
	}

	bounds := src.Bounds()
	rect := image.Rect(0, 0, bounds.Dx(), bounds.Dy())

	// Premultiplied and straight alpha agree for opaque pixels, and image/draw
	// has fast paths only for RGBA destinations.
	if isOpaque(src) {
		out := image.NewRGBA(rect)
		drawOpaque(out, src)

		return &image.NRGBA{Pix: out.Pix, Stride: out.Stride, Rect: rect}
	}

	out := image.NewNRGBA(rect)
	draw.Draw(out, rect, src, bounds.Min, draw.Src)

	return out
}

func drawOpaque(dst *image.RGBA, src image.Image) {
	origin := src.Bounds().Min

	if _, ok := src.(*image.YCbCr); !ok {
		draw.Draw(dst, dst.Rect, src, origin, draw.Src)

		return
	}

	width, height := dst.Rect.Dx(), dst.Rect.Dy()

	eachBand(height, width*height, func(from int, to int) {
		band := image.Rect(0, from, width, to)
		draw.Draw(dst, band, src, origin.Add(band.Min), draw.Src)
	})
}

func isOpaque(img image.Image) bool {
	o, ok := img.(interface{ Opaque() bool })

	return ok && o.Opaque()
}
