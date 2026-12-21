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

type animation struct {
	loopCount int
	delays    []time.Duration
}

func (img *Image) IsAnimated() bool {
	return len(img.Frames) > 1
}

// FrameImage returns the pixels of frame index, wrapping around the frame count.
// Static images return the same pixels for every index, decoding them on first
// use. Pixels that turn out to be corrupt yield a single transparent pixel.
func (img *Image) FrameImage(index int) image.Image {
	frame, err := img.decodeFrame(index)
	if err != nil {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}

	return frame
}

func (img *Image) decodeFrame(idx int) (image.Image, error) {
	switch {
	case img.IsAnimated():
		wrapped := img.wrapFrame(idx)
		if frame := img.Frames[wrapped].Image; frame != nil {
			return frame, nil
		}

		if img.decodeAnimFrame != nil {
			return img.decodeAnimFrame(wrapped)
		}

		return nil, errAnimation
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

	if int64(w) > int64(maxAnimationBytes)/int64(rgbaPixelSize)/int64(h) {
		return 0, fmt.Errorf("%w: canvas %dx%d is too large", ErrUnsupported, w, h)
	}

	limit := int(int64(maxAnimationBytes) / (int64(w) * int64(h) * int64(rgbaPixelSize)))

	return min(limit, maxFrames), nil
}

func frameDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultFrameDelay
	}

	return d
}

func decodeGIF(data []byte, maxFrames int) (picture, error) {
	cfg, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode gif header: %w", err)
	}

	if _, err := frameLimit(cfg.Width, cfg.Height, 1); err != nil {
		return picture{}, err
	}

	if maxFrames > 1 {
		// A GIF damaged after its first frame still displays as a still image.
		if g, err := gif.DecodeAll(bytes.NewReader(data)); err == nil && len(g.Image) > 1 {
			return compositeGIF(g, maxFrames)
		}
	}

	first, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode gif: %w", err)
	}

	pic := picture{still: first}

	canvasRect := image.Rect(0, 0, cfg.Width, cfg.Height)
	if first.Bounds() != canvasRect {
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

func parseWebPAnimation(data []byte) (animation, bool) {
	var (
		anim     animation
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
			) & 0xffffff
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
	anim animation,
	maxFrames int,
) (picture, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode webp header: %w", err)
	}

	return decodeAnimation(
		formatWebP,
		cfg.Width,
		cfg.Height,
		anim,
		maxFrames,
		func(count int, out *bytes.Buffer) error {
			return runConverter(
				ctx,
				source{file: "", data: data, format: formatWebP},
				out,
				magickFrames(formatWebP, count),
				ffmpegFrames(count),
			)
		},
	)
}

// decodeAnimation splits the output of convert, which writes count
// full-canvas RGBA frames.
func decodeAnimation(
	format string,
	w int,
	h int,
	anim animation,
	maxFrames int,
	convert func(count int, out *bytes.Buffer) error,
) (picture, error) {
	limit, err := frameLimit(w, h, maxFrames)
	if err != nil {
		return picture{}, err
	}

	limit = min(limit, len(anim.delays))
	if limit == 0 {
		return picture{}, fmt.Errorf("%w: %s has no frames", errAnimation, format)
	}

	frameSize := w * h * rgbaPixelSize

	var out bytes.Buffer

	// bytes.Buffer.ReadFrom needs spare room to see EOF without reallocating.
	out.Grow(limit*frameSize + bytes.MinRead)

	if err := convert(limit, &out); err != nil {
		return picture{}, err
	}

	if out.Len()%frameSize != 0 {
		return picture{}, fmt.Errorf(
			"%w: converted %s frames do not match the canvas",
			errAnimation,
			format,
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
				Stride: w * rgbaPixelSize,
				Rect:   image.Rect(0, 0, w, h),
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

func magickFrames(format string, count int) converter {
	return converter{name: "magick", args: []string{
		magickInput(format, fmt.Sprintf("[0-%d]", count-1)),
		"-coalesce", "-depth", "8", "rgba:-",
	}}
}

func ffmpegFrames(count int) converter {
	return converter{name: "ffmpeg", args: []string{
		"-v", "error", "-i", "-", "-map", "0:v:0", "-fps_mode", "passthrough",
		"-frames:v", strconv.Itoa(count), "-f", "rawvideo", "-pix_fmt", "rgba", "-",
	}}
}
