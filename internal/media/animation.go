package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"slices"
	"strconv"
	"time"

	"golang.org/x/image/webp"
)

// MaxAnimationFrames caps how many frames of an animation are kept. Large
// canvases keep fewer frames so decoded pixels stay within a memory budget.
const MaxAnimationFrames = 300

const (
	maxAnimationBytes = 512 << 20
	defaultFrameDelay = 100 * time.Millisecond
	gifDelayUnit      = 10 * time.Millisecond
	nrgbaPixelSize    = 4

	anmfDurationOffset = 12
	anmfHeaderSize     = 16
	animLoopOffset     = 4
	animChunkSize      = 6
)

var errAnimation = errors.New("invalid animation")

// Frame is one full-canvas animation frame.
type Frame struct {
	Image image.Image
	// PNGBytes caches the default dark-background encoding. [Image.Render]
	// fills it on first use, so read it through Render.
	PNGBytes []byte
	Delay    time.Duration
}

type webpAnimation struct {
	loopCount int
	delays    []time.Duration
}

func (img *Image) IsAnimated() bool {
	return len(img.Frames) > 1
}

// FrameImage returns the pixels of frame idx, wrapping around the frame count.
// Static images return the same pixels for every index, decoding them on first
// use. Pixels that turn out to be corrupt yield a transparent image.
func (img *Image) FrameImage(idx int) image.Image {
	frame, err := img.decodeFrame(idx)
	if err != nil {
		return image.NewNRGBA(image.Rect(0, 0, img.Width, img.Height))
	}

	return frame
}

func (img *Image) decodeFrame(idx int) (image.Image, error) {
	switch {
	case img.IsAnimated():
		return img.Frames[img.wrapFrame(idx)].Image, nil
	case img.decodeStill != nil:
		return img.decodeStill()
	default:
		return img.SourceImage, nil
	}
}

func (img *Image) wrapFrame(idx int) int {
	n := len(img.Frames)

	return (idx%n + n) % n
}

func frameLimit(w int, h int, maxFrames int) (int, error) {
	if err := checkDimensions(w, h); err != nil {
		return 0, err
	}

	limit := maxAnimationBytes / (w * h * nrgbaPixelSize)
	if limit == 0 {
		return 0, fmt.Errorf("%w: canvas %dx%d is too large", ErrUnsupported, w, h)
	}

	return min(limit, maxFrames), nil
}

func frameDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultFrameDelay
	}

	return d
}

func decodeGIF(data []byte, maxFrames int) (picture, error) {
	if maxFrames > 1 {
		// A GIF damaged after its first frame still displays as a still image.
		if g, err := gif.DecodeAll(bytes.NewReader(data)); err == nil && len(g.Image) > 1 {
			return compositeGIF(g, maxFrames)
		}
	}

	cfg, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode gif header: %w", err)
	}

	first, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode gif: %w", err)
	}

	pic := picture{still: first}

	canvasRect := image.Rect(0, 0, cfg.Width, cfg.Height)
	if first.Bounds() != canvasRect {
		if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
			return picture{}, err
		}

		canvas := image.NewNRGBA(canvasRect)
		draw.Draw(canvas, first.Bounds(), first, first.Bounds().Min, draw.Src)
		pic.still = canvas
		pic.colorModel = colorModelName(first)
	}

	return pic, nil
}

func compositeGIF(g *gif.GIF, maxFrames int) (picture, error) {
	limit, err := frameLimit(g.Config.Width, g.Config.Height, maxFrames)
	if err != nil {
		return picture{}, err
	}

	canvas := image.NewRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
	count := min(limit, len(g.Image))
	frames := make([]Frame, 0, count)

	for i, src := range g.Image[:count] {
		rect := src.Bounds()

		var previous []byte
		if g.Disposal[i] == gif.DisposalPrevious {
			previous = slices.Clone(canvas.Pix)
		}

		draw.Draw(canvas, rect, src, rect.Min, draw.Over)

		frames = append(frames, Frame{
			// GIF pixels are fully opaque or fully transparent, so the
			// premultiplied canvas is also valid straight-alpha data.
			Image: &image.NRGBA{
				Pix:    slices.Clone(canvas.Pix),
				Stride: canvas.Stride,
				Rect:   canvas.Rect,
			},
			PNGBytes: nil,
			Delay:    frameDelay(time.Duration(g.Delay[i]) * gifDelayUnit),
		})

		switch g.Disposal[i] {
		case gif.DisposalBackground:
			draw.Draw(canvas, rect, image.Transparent, image.Pt(0, 0), draw.Src)
		case gif.DisposalPrevious:
			canvas.Pix = previous
		}
	}

	pic := picture{
		still:      frames[0].Image,
		colorModel: colorModelName(g.Image[0]),
	}
	if len(frames) > 1 {
		pic.frames = frames
		// image/gif stores -1 for one play and n for n repeats after the first.
		pic.loopCount = g.LoopCount
		if g.LoopCount != 0 {
			pic.loopCount = max(g.LoopCount, 0) + 1
		}
	}

	return pic, nil
}

func parseWebPAnimation(data []byte) (webpAnimation, bool) {
	var (
		anim     webpAnimation
		animated bool
	)

	for id, chunk := range webpChunks(data) {
		switch {
		case id == "ANIM" && len(chunk) >= animChunkSize:
			animated = true
			anim.loopCount = int(binary.LittleEndian.Uint16(chunk[animLoopOffset:]))
		case id == "ANMF" && len(chunk) >= anmfHeaderSize:
			animated = true
			// A 24-bit duration followed by the frame flags byte.
			durationMillis := binary.LittleEndian.Uint32(
				chunk[anmfDurationOffset:],
			) & 0xffffff //nolint:mnd // 24-bit mask
			anim.delays = append(
				anim.delays,
				frameDelay(time.Duration(durationMillis)*time.Millisecond),
			)
		}
	}

	return anim, animated
}

func decodeAnimatedWebP(
	ctx context.Context,
	data []byte,
	anim webpAnimation,
	maxFrames int,
) (picture, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode webp header: %w", err)
	}

	limit, err := frameLimit(cfg.Width, cfg.Height, maxFrames)
	if err != nil {
		return picture{}, err
	}

	limit = min(limit, len(anim.delays))
	if limit == 0 {
		return picture{}, fmt.Errorf("%w: webp has no frames", errAnimation)
	}

	frameSize := cfg.Width * cfg.Height * nrgbaPixelSize

	var out bytes.Buffer

	// bytes.Buffer.ReadFrom needs spare room to see EOF without reallocating.
	out.Grow(limit*frameSize + bytes.MinRead)

	err = runConverter(
		ctx,
		source{file: "", data: data, format: formatWebP},
		&out,
		converter{name: "magick", args: []string{
			magickInput(formatWebP, fmt.Sprintf("[0-%d]", limit-1)),
			"-coalesce", "-depth", "8", "rgba:-",
		}},
		converter{name: "ffmpeg", args: []string{
			"-v", "error", "-i", "-", "-fps_mode", "passthrough",
			"-frames:v", strconv.Itoa(limit), "-f", "rawvideo", "-pix_fmt", "rgba", "-",
		}},
	)
	if err != nil {
		return picture{}, err
	}

	if out.Len()%frameSize != 0 {
		return picture{}, fmt.Errorf(
			"%w: converted webp frames do not match the canvas",
			errAnimation,
		)
	}

	frames := make([]Frame, 0, limit)
	for pix := range slices.Chunk(out.Bytes(), frameSize) {
		if len(frames) == limit {
			break
		}

		frames = append(frames, Frame{
			Image: &image.NRGBA{
				Pix:    pix,
				Stride: cfg.Width * nrgbaPixelSize,
				Rect:   image.Rect(0, 0, cfg.Width, cfg.Height),
			},
			PNGBytes: nil,
			Delay:    anim.delays[len(frames)],
		})
	}

	pic := picture{still: frames[0].Image}
	if len(frames) > 1 {
		pic.frames = frames
		pic.loopCount = anim.loopCount
	}

	return pic, nil
}
