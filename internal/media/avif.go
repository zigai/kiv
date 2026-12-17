package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"time"
)

const (
	isoBoxHeaderSize      = 8
	isoLargeBoxHeaderSize = 16
	isoFullBoxHeaderSize  = 4

	elstRepeatFlag = 1
	avifAlphaURN   = "urn:mpeg:mpegB:cicp:systems:auxiliary:alpha"
)

//exhaustruct:optional
type avifSequence struct {
	animation

	width       int
	height      int
	colorStream int
	alphaStream int
}

// parseAVIFSequence reads the frame size, delays, and play count of the image
// sequence in an animated AVIF, keeping at most MaxAnimationFrames delays.
func parseAVIFSequence(data []byte) (avifSequence, bool) {
	moov, ok := findISOBox(data, "moov")
	if !ok {
		return avifSequence{}, false
	}

	movieTimescale := uint32(0)
	if mvhd, ok := findISOBox(moov, "mvhd"); ok {
		movieTimescale = parseMediaTimescale(mvhd)
	}

	seq := avifSequence{colorStream: -1, alphaStream: -1}
	videoIndex := 0

	for box := range isoBoxes(moov) {
		if box.typ != "trak" {
			continue
		}

		if !parseAVIFTrack(&seq, box.body, movieTimescale, &videoIndex) {
			return avifSequence{}, false
		}
	}

	return seq, seq.colorStream >= 0
}

func parseAVIFTrack(
	seq *avifSequence,
	trak []byte,
	movieTimescale uint32,
	videoIndex *int,
) bool {
	switch trackHandler(trak) {
	case "auxv":
		if seq.alphaStream < 0 && bytes.Contains(trak, []byte(avifAlphaURN)) {
			seq.alphaStream = *videoIndex
		}

		*videoIndex++
	case "pict":
		if seq.colorStream < 0 {
			if !parseAVIFColorTrack(seq, trak, movieTimescale, *videoIndex) {
				return false
			}
		}

		*videoIndex++
	case "vide":
		*videoIndex++
	}

	return true
}

func parseAVIFColorTrack(
	seq *avifSequence,
	trak []byte,
	movieTimescale uint32,
	streamIndex int,
) bool {
	delays, ok := trackDelays(trak)
	if !ok || len(delays) < 2 {
		return false
	}

	w, h, ok := trackFrameSize(trak)
	if !ok {
		return false
	}

	seq.width = w
	seq.height = h
	seq.delays = delays
	seq.loopCount = trackPlayCount(trak, movieTimescale)
	seq.colorStream = streamIndex

	return true
}

func decodeAnimatedAVIF(
	ctx context.Context,
	s source,
	seq avifSequence,
	maxFrames int,
) (picture, error) {
	convert := func(count int, out *bytes.Buffer) error {
		// Hiding the meta box leaves the sequence tracks as ffmpeg's only
		// streams, and their offsets stay valid because the file size is unchanged.
		track := source{file: "", data: hideMetaBox(s.data), format: s.format}
		ffmpegConv := ffmpegAVIFFrames(seq, count)

		ffmpegErr := runConverter(ctx, track, out, ffmpegConv)
		if ffmpegErr == nil || ctx.Err() != nil {
			return ffmpegErr
		}

		if err := runConverter(ctx, s, out, magickFrames(s.format, count)); err != nil {
			return errors.Join(ffmpegErr, err)
		}

		return nil
	}

	return decodeAnimation(s.format, seq.width, seq.height, seq.animation, maxFrames, convert)
}

func ffmpegAVIFFrames(seq avifSequence, count int) converter {
	if seq.alphaStream >= 0 {
		filter := fmt.Sprintf(
			"[0:v:%d]format=rgba[c];[0:v:%d]format=gray[a];[c][a]alphamerge",
			seq.colorStream,
			seq.alphaStream,
		)

		return converter{name: "ffmpeg", args: []string{
			"-v", "error", "-i", "-", "-filter_complex", filter,
			"-fps_mode", "passthrough", "-frames:v", strconv.Itoa(count),
			"-f", "rawvideo", "-pix_fmt", "rgba", "-",
		}}
	}

	return converter{name: "ffmpeg", args: []string{
		"-v", "error", "-i", "-", "-map", fmt.Sprintf("0:v:%d", seq.colorStream),
		"-fps_mode", "passthrough", "-frames:v", strconv.Itoa(count),
		"-f", "rawvideo", "-pix_fmt", "rgba", "-",
	}}
}

func hideMetaBox(data []byte) []byte {
	out := slices.Clone(data)

	for box := range isoBoxes(data) {
		if box.typ == "meta" {
			copy(out[box.offset+4:], "free")
		}
	}

	return out
}

// trackFrameSize reads the coded size from the track's first sample entry.
func trackFrameSize(trak []byte) (int, int, bool) {
	stsd, ok := findISOBoxPath(trak, "mdia", "minf", "stbl", "stsd")
	// A full box header and entry count, then the entry's box header, six
	// reserved bytes, a reference index, and sixteen bytes before the size.
	const sizeOffset = 8 + isoBoxHeaderSize + 24
	if !ok || len(stsd) < sizeOffset+4 {
		return 0, 0, false
	}

	w := int(binary.BigEndian.Uint16(stsd[sizeOffset:]))
	h := int(binary.BigEndian.Uint16(stsd[sizeOffset+2:]))

	return w, h, w > 0 && h > 0
}

func trackHandler(trak []byte) string {
	mdia, ok := findISOBox(trak, "mdia")
	if !ok {
		return ""
	}

	hdlr, ok := findISOBox(mdia, "hdlr")
	// The handler type follows the version, flags, and a reserved word.
	if !ok || len(hdlr) < 12 {
		return ""
	}

	return string(hdlr[8:12])
}

func trackDelays(trak []byte) ([]time.Duration, bool) {
	mdia, _ := findISOBox(trak, "mdia")

	mdhd, ok := findISOBox(mdia, "mdhd")
	if !ok {
		return nil, false
	}

	timescale := parseMediaTimescale(mdhd)
	if timescale == 0 {
		return nil, false
	}

	stts, ok := findISOBoxPath(mdia, "minf", "stbl", "stts")
	if !ok || len(stts) < 8 {
		return nil, false
	}

	entries := stts[8:]
	count := min(int(binary.BigEndian.Uint32(stts[4:])), len(entries)/8)

	var delays []time.Duration

	for entry := range count {
		samples := binary.BigEndian.Uint32(entries[entry*8:])
		delta := binary.BigEndian.Uint32(entries[entry*8+4:])
		ns := uint64(delta) * uint64(time.Second) / uint64(timescale)
		delay := frameDelay(clampedDuration(ns))

		for range min(int(samples), MaxAnimationFrames-len(delays)) {
			delays = append(delays, delay)
		}

		if len(delays) == MaxAnimationFrames {
			break
		}
	}

	return delays, true
}

func clampedDuration(ns uint64) time.Duration {
	if ns > math.MaxInt64 {
		return time.Duration(math.MaxInt64)
	}

	return time.Duration(ns)
}

// trackPlayCount follows libavif: without an edit list the count is unknown and
// the sequence loops; an edit list without the repeat flag plays once; with it,
// the track duration spans every repetition of the edit.
func trackPlayCount(trak []byte, movieTimescale uint32) int {
	elst, ok := findISOBoxPath(trak, "edts", "elst")
	if !ok || len(elst) < 8 {
		return 0
	}

	if binary.BigEndian.Uint32(elst)&elstRepeatFlag == 0 {
		return 1
	}

	tkhd, ok := findISOBox(trak, "tkhd")
	if !ok || movieTimescale == 0 {
		return 0
	}

	trackDuration, ok := parseTrackDuration(tkhd)
	if !ok {
		return 0
	}

	var editDuration uint64

	switch elst[0] {
	case 0:
		if len(elst) >= 12 {
			editDuration = uint64(binary.BigEndian.Uint32(elst[8:]))
		}
	case 1:
		if len(elst) >= 16 {
			editDuration = binary.BigEndian.Uint64(elst[8:])
		}
	}

	if editDuration == 0 {
		return 0
	}

	plays := (trackDuration + editDuration - 1) / editDuration
	if plays > math.MaxInt32 {
		return 0
	}

	return max(int(plays), 1)
}

// parseMediaTimescale reads the timescale of an mvhd or mdhd box, which share
// their leading layout.
func parseMediaTimescale(box []byte) uint32 {
	offset := isoFullBoxHeaderSize + 8
	if len(box) > 0 && box[0] == 1 {
		offset = isoFullBoxHeaderSize + 16
	}

	if len(box) < offset+4 {
		return 0
	}

	return binary.BigEndian.Uint32(box[offset:])
}

// parseTrackDuration reports false for an unknown (all ones) duration.
func parseTrackDuration(tkhd []byte) (uint64, bool) {
	if len(tkhd) > 0 && tkhd[0] == 1 {
		const offset = isoFullBoxHeaderSize + 24
		if len(tkhd) < offset+8 {
			return 0, false
		}

		d := binary.BigEndian.Uint64(tkhd[offset:])

		return d, d != math.MaxUint64
	}

	const offset = isoFullBoxHeaderSize + 16
	if len(tkhd) < offset+4 {
		return 0, false
	}

	d := binary.BigEndian.Uint32(tkhd[offset:])

	return uint64(d), d != math.MaxUint32
}

func findISOBoxPath(data []byte, path ...string) ([]byte, bool) {
	for _, typ := range path {
		var ok bool
		if data, ok = findISOBox(data, typ); !ok {
			return nil, false
		}
	}

	return data, true
}

func findISOBox(data []byte, want string) ([]byte, bool) {
	for box := range isoBoxes(data) {
		if box.typ == want {
			return box.body, true
		}
	}

	return nil, false
}

type isoBox struct {
	typ    string
	offset int // of the box header within the walked data
	body   []byte
}

func isoBoxes(data []byte) iter.Seq[isoBox] {
	return func(yield func(isoBox) bool) {
		rest := data
		for len(rest) >= isoBoxHeaderSize {
			size := uint64(binary.BigEndian.Uint32(rest))
			typ := string(rest[4:8])
			header := uint64(isoBoxHeaderSize)

			switch size {
			case 0:
				size = uint64(len(rest))
			case 1:
				if len(rest) < isoLargeBoxHeaderSize {
					return
				}

				size = binary.BigEndian.Uint64(rest[8:])
				header = isoLargeBoxHeaderSize
			}

			if size < header || size > uint64(len(rest)) {
				return
			}

			box := isoBox{typ: typ, offset: len(data) - len(rest), body: rest[header:size]}
			if !yield(box) {
				return
			}

			rest = rest[size:]
		}
	}
}
