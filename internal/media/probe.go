package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
)

const (
	headerProbeSize = 64 << 10
	sniffSize       = 4 << 10
)

var errNeedsWholeFile = errors.New("header probe needs the whole file")

type probeReader struct {
	file      *os.File
	remaining int
}

func (p *probeReader) ReadAt(buf []byte, offset int64) (int, error) {
	// Files made of countless tiny chunks are cheaper to read in one go.
	if len(buf) > p.remaining {
		return 0, errNeedsWholeFile
	}

	p.remaining -= len(buf)

	return p.file.ReadAt(buf, offset) //nolint:wrapcheck // callers compare with io.EOF
}

func probeDimensions(ctx context.Context, path string) (int, int, error) {
	info, err := os.Stat(path)
	// Reading a pipe here would leave nothing for the whole-file path.
	if err != nil || !info.Mode().IsRegular() || info.Size() <= headerProbeSize {
		return 0, 0, errNeedsWholeFile
	}

	f, err := os.Open(path)
	if err != nil {
		return 0, 0, errNeedsWholeFile
	}
	defer func() { _ = f.Close() }()

	probe := &probeReader{file: f, remaining: headerProbeSize}

	head, err := readRange(probe, 0, sniffSize)
	if err != nil {
		return 0, 0, errNeedsWholeFile
	}

	if format := isoBMFFFormat(head); format != "" {
		return isoBMFFDimensions(ctx, source{file: path, data: nil, format: format})
	}

	switch {
	case isICO(head):
		return icoDimensions(io.NewSectionReader(probe, 0, info.Size()))
	case bytes.HasPrefix(head, pngSignature), isWebP(head):
		// EXIF may follow the pixels, so these are walked chunk by chunk.
		return probeRaster(head, io.NewSectionReader(probe, 0, info.Size()))
	}

	prefix := make([]byte, headerProbeSize)
	copy(prefix, head)

	if err := readInto(probe, prefix[sniffSize:], sniffSize); err != nil {
		return 0, 0, errNeedsWholeFile
	}

	if isSVG(prefix) {
		if w, h, ok := svgRasterSize(prefix); ok {
			return w, h, nil
		}

		return 0, 0, errNeedsWholeFile
	}

	// The section keeps the real file size, so parsers fail when they need bytes
	// beyond the prefix instead of mistaking its end for the end of the file.
	return probeRaster(prefix, io.NewSectionReader(bytes.NewReader(prefix), 0, info.Size()))
}

func probeRaster(head []byte, r *io.SectionReader) (int, int, error) {
	cfg, name, err := image.DecodeConfig(r)
	if err != nil || name == "tiff" || checkDimensions(cfg.Width, cfg.Height) != nil {
		return 0, 0, errNeedsWholeFile
	}

	var orientation int

	if find := exifFinder(head); find != nil {
		block, err := find(r)
		if err != nil {
			return 0, 0, errNeedsWholeFile
		}

		orientation = parseEXIFBlock(block).Orientation
	}

	w, h := orientationTransform(orientation).Dimensions(cfg.Width, cfg.Height)

	return w, h, nil
}

func readRange(r io.ReaderAt, offset int64, size int64) ([]byte, error) {
	buf := make([]byte, size)

	return buf, readInto(r, buf, offset)
}

func readInto(r io.ReaderAt, buf []byte, offset int64) error {
	if _, err := r.ReadAt(buf, offset); err != nil {
		return fmt.Errorf("read %d bytes at offset %d: %w", len(buf), offset, err)
	}

	return nil
}
