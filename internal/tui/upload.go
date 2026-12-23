package tui

import (
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
)

const (
	maxConcurrentEncodes   = 3
	minPassthroughKittyID  = 16
	maxPassthroughKittyID  = 255
	passthroughKittyIDSpan = maxPassthroughKittyID - minPassthroughKittyID + 1
)

// frameUpload is a transmit sequence and the shared memory object it names, if
// any. An upload that is never sent must be discarded.
//
//exhaustruct:optional
type frameUpload struct {
	seq     string
	shmPath string
	width   int
	height  int
}

type encodeTarget struct {
	img *media.Image // a reload produces a new image for the same key
	key uploadKey
}

type frameEncodedMsg struct {
	target encodeTarget
	id     uint32
	upload frameUpload
	err    error
}

// frameEncoder prepares uploads away from the UI goroutine.
type frameEncoder struct {
	framing            kitty.Framing
	localTransport     bool
	shmTransport       bool
	maxUploadDimension int
	maxUploadBytes     int64
	shared             *sharedPixels
}

func (e frameEncoder) encode(target encodeTarget, id uint32) (frameUpload, error) {
	img, key := target.img, target.key
	w, h := key.transform.Dimensions(img.Width, img.Height)
	limits := media.RenderLimits{MaxDimension: e.maxUploadDimension, MaxBytes: e.maxUploadBytes}
	fitsDirect := (limits.MaxDimension <= 0 || max(w, h) <= limits.MaxDimension) &&
		(limits.MaxBytes <= 0 || int64(w)*int64(h) <= limits.MaxBytes/4)

	if e.localTransport && fitsDirect {
		if path, ok := readablePNG(img, key); ok {
			return frameUpload{seq: kitty.UploadFile(id, path), width: w, height: h}, nil
		}
	}

	if e.shmTransport {
		pixels := img.RenderImageCapped(key.frame, key.transform, key.bg, limits)
		size := pixels.Bounds().Size()

		// The PNG path below works without shared memory, such as when it is full.
		if upload, err := e.shared.upload(id, pixels); err == nil {
			upload.width, upload.height = size.X, size.Y

			return upload, nil
		}
	}

	outW, outH, pngBytes, err := img.RenderCapped(
		key.frame,
		key.transform,
		key.bg,
		limits,
	)
	if err != nil {
		return frameUpload{}, fmt.Errorf("prepare upload: %w", err)
	}

	return frameUpload{
		seq:    kitty.UploadPNG(id, pngBytes, e.framing),
		width:  outW,
		height: outH,
	}, nil
}

// readablePNG returns the path of a file that the terminal can read to show
// exactly what img would render for key.
func readablePNG(img *media.Image, key uploadKey) (string, bool) {
	untouched := key.transform.IsIdentity() && (key.bg == media.BackgroundDark || !img.HasAlpha)
	if !untouched || img.IsAnimated() || img.Format != "PNG" ||
		img.EXIF.Orientation > 1 || key.path == StdinPath {
		return "", false
	}

	return unchangedFile(img, key.path)
}

func unchangedFile(img *media.Image, path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}

	// Paths such as /dev/fd/3 name a different file in the terminal's process.
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}

	// The file may have been replaced since it was loaded.
	info, err := os.Stat(resolved)
	unchanged := err == nil && info.Mode().IsRegular() &&
		info.Size() == img.FileSize && info.ModTime().Equal(img.ModTime)

	return resolved, unchanged
}

func (v *viewer) startFrameEncode(key uploadKey) tea.Cmd {
	target := encodeTarget{img: v.active, key: key}

	// Renders cannot be canceled, so holding a key must not start one for every
	// view passed. handleFrameEncoded retries when a slot frees up.
	if _, busy := v.encodes[target]; busy || len(v.encodes) >= maxConcurrentEncodes {
		return nil
	}

	id := v.allocateKittyID()
	v.encodes[target] = id
	encoder := v.encoder

	return func() tea.Msg {
		upload, err := encoder.encode(target, id)

		return frameEncodedMsg{target: target, id: id, upload: upload, err: err}
	}
}

func (v *viewer) allocateKittyID() uint32 {
	if v.framing != kitty.FramingTmuxPassthrough {
		v.nextKittyID++

		return v.nextKittyID
	}

	// Keep passthrough image IDs in 16..255 so 256-color SGR 38;5;<id> encodes
	// them cleanly across tmux configurations without needing 24-bit RGB passthrough.
	for range passthroughKittyIDSpan {
		if v.nextKittyID < minPassthroughKittyID || v.nextKittyID >= maxPassthroughKittyID {
			v.nextKittyID = minPassthroughKittyID
		} else {
			v.nextKittyID++
		}

		if !v.kittyIDInUse(v.nextKittyID) {
			return v.nextKittyID
		}
	}

	v.nextKittyID++

	return v.nextKittyID
}

func (v *viewer) kittyIDInUse(id uint32) bool {
	if v.activeID == id {
		return true
	}

	for _, upload := range v.uploads {
		if upload.id == id {
			return true
		}
	}

	for _, used := range v.encodes {
		if used == id {
			return true
		}
	}

	return false
}

func (v *viewer) handleFrameEncoded(msg frameEncodedMsg) tea.Cmd {
	delete(v.encodes, msg.target)

	active := msg.target.img == v.active
	current := active && msg.target.key == v.currentUploadKey()
	next, hasNext := v.nextFrameKey()

	switch {
	case msg.err != nil && current:
		return v.failDisplay(msg.err)
	case msg.err != nil:
		return v.uploadMissingFrame()
	case current:
		v.storeUpload(msg)

		return tea.Batch(v.showFrame(), v.scheduleFrame())
	case active && hasNext && msg.target.key == next:
		upload := v.storeUpload(msg)
		if !v.painted {
			return v.uploadMissingFrame()
		}

		return tea.Batch(v.emit(upload.takeUnsent()+v.evictUploads()), v.uploadMissingFrame())
	default:
		v.encoder.shared.discard(msg.upload.shmPath)

		return v.uploadMissingFrame()
	}
}

func (v *viewer) storeUpload(msg frameEncodedMsg) *gpuUpload {
	v.useClock++
	upload := &gpuUpload{
		id:       msg.id,
		lastUse:  v.useClock,
		animated: msg.target.img.IsAnimated(),
		width:    msg.upload.width,
		height:   msg.upload.height,
		unsent:   msg.upload,
	}
	v.uploads[msg.target.key] = upload

	return upload
}

func (v *viewer) uploadMissingFrame() tea.Cmd {
	if v.frameReady() {
		return nil
	}

	return v.showFrame()
}

func (v *viewer) frameReady() bool {
	_, ok := v.uploads[v.currentUploadKey()]

	return ok || v.protocol == kitty.ProtocolHalfblock
}

func (u *gpuUpload) takeUnsent() string {
	seq := u.unsent.seq
	u.unsent = frameUpload{}

	return seq
}
