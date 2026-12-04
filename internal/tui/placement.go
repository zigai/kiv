package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	maxCachedUploads    = 6
	maxAnimationUploads = 24
	placementID         = uint32(1)
	paintDelay          = 10 * time.Millisecond
)

type paintImageMsg struct{ seq int }

type uploadKey struct {
	path      string
	frame     int
	transform media.Transform
	bg        media.Background
}

type gpuUpload struct {
	id       uint32
	lastUse  uint64
	animated bool
	unsent   frameUpload // held back until the frame can be placed
}

// schedulePaint defers the next Kitty placement until the program has flushed
// the text it draws this frame, which could otherwise overwrite the image.
func (v *viewer) schedulePaint() tea.Cmd {
	if v.protocol == kitty.ProtocolHalfblock {
		return nil
	}

	v.paintSeq++
	v.paintPending = true
	seq := v.paintSeq

	if v.writeRaw != nil {
		return nil
	}

	return tea.Tick(paintDelay, func(time.Time) tea.Msg {
		return paintImageMsg{seq: seq}
	})
}

func (v *viewer) handlePaint(msg paintImageMsg) tea.Cmd {
	if msg.seq != v.paintSeq {
		return nil
	}

	v.paintPending = false

	// Sequences written at once can reach the terminal before the program's
	// switch to the alternate screen, however long the paint waited.
	if v.altReported && !v.painted {
		return nil
	}

	v.painted = true

	// Until the current frame is ready, the one on screen must follow the layout.
	previous := ""
	if !v.frameReady() {
		previous = v.placeSequence()
	}

	return tea.Sequence(v.emit(previous), v.showFrame())
}

func (v *viewer) handleFrameFlushed() tea.Cmd {
	if !v.paintPending {
		return nil
	}

	return v.handlePaint(paintImageMsg{seq: v.paintSeq})
}

func (v *viewer) handleAltScreenEntered() tea.Cmd {
	if v.painted {
		return nil
	}

	// The first frame is written along with the switch, so a pending paint has
	// nothing left to wait for.
	v.paintSeq++
	v.paintPending = false
	v.painted = true

	return v.showFrame()
}

func (v *viewer) canPlace() bool {
	return v.active != nil && v.overlay == overlayNone && !v.paintPending
}

func (v *viewer) hasActiveView() bool {
	key := v.currentUploadKey()
	sameView := v.activeKey.path == key.path && v.activeKey.transform == key.transform

	return v.activeID != 0 && sameView && v.canPlace()
}

func (v *viewer) placeSequence() string {
	// While the current view is being rendered, the viewport may already describe
	// an image or rotation other than the one on screen.
	if !v.hasActiveView() {
		return ""
	}

	return kitty.Place(v.activeID, placementID, v.offsetPlacement(), v.framing)
}

func (v *viewer) offsetPlacement() viewport.Placement {
	p := v.vp.Placement()
	p.DstCol += v.canvasInset()
	p.DstRow += v.canvasInset()

	return p
}

func (v *viewer) hidePlacement() tea.Cmd {
	return v.emit(kitty.DeletePlacement(v.activeID, placementID, v.framing))
}

// clearCanvas removes the previous image when the current one has none to show.
func (v *viewer) clearCanvas() tea.Cmd {
	seq := kitty.DeletePlacement(v.activeID, placementID, v.framing)
	v.activeID = 0

	return v.emit(seq + v.evictUploads())
}

// showFrame places the current frame, or starts rendering it in the background
// when the terminal does not have it yet.
func (v *viewer) showFrame() tea.Cmd {
	if v.protocol == kitty.ProtocolHalfblock || v.active == nil {
		return nil
	}

	key := v.currentUploadKey()

	upload, ok := v.uploads[key]
	if !ok {
		return v.startFrameUpload(key)
	}

	// Kitty keeps separate images for the main and alternate screens, so nothing
	// may be sent before the program has switched to the alternate one. The paint
	// that follows every relayout and closed overlay shows the frame.
	if !v.painted || !v.canPlace() {
		return nil
	}

	v.useClock++
	upload.lastUse = v.useClock
	previous := v.activeID
	v.activeID = upload.id
	v.activeKey = key

	var seq strings.Builder

	seq.WriteString(upload.takeUnsent())

	// The new frame goes up before the old one comes down to avoid a blank gap.
	seq.WriteString(v.placeSequence())

	if previous != v.activeID {
		seq.WriteString(kitty.DeletePlacement(previous, placementID, v.framing))
	}

	// The next animation frame may have been rendered before anything could be sent.
	if next, ok := v.nextFrameKey(); ok {
		if ahead, ok := v.uploads[next]; ok {
			seq.WriteString(ahead.takeUnsent())
		}
	}

	seq.WriteString(v.evictUploads())

	return v.emit(seq.String())
}

func (v *viewer) currentUploadKey() uploadKey {
	path := v.currentPath()

	return uploadKey{path: path, frame: v.animFrame, transform: v.transforms[path], bg: v.bg}
}

func (v *viewer) anchorUploadKey() uploadKey {
	path := v.anchorPath()

	return uploadKey{path: path, frame: 0, transform: v.transforms[path], bg: v.bg}
}

func (v *viewer) evictUploads() string {
	var seq strings.Builder

	anchor := v.anchorUploadKey()

	for key, upload := range v.uploads {
		if upload.animated && key.path != v.currentPath() && key != anchor {
			seq.WriteString(v.deleteUpload(key))
		}
	}

	seq.WriteString(v.evictOldestUploads(false, maxCachedUploads))
	seq.WriteString(v.evictOldestUploads(true, maxAnimationUploads))

	return seq.String()
}

func (v *viewer) evictOldestUploads(animated bool, limit int) string {
	var seq strings.Builder

	anchor := v.anchorUploadKey()

	for {
		var (
			oldestKey uploadKey
			oldest    *gpuUpload
			count     int
		)

		for key, upload := range v.uploads {
			if upload.animated != animated {
				continue
			}

			count++

			if upload.id == v.activeID || key == anchor {
				continue
			}

			if oldest == nil || upload.lastUse < oldest.lastUse {
				oldestKey, oldest = key, upload
			}
		}

		if count <= limit || oldest == nil {
			return seq.String()
		}

		seq.WriteString(v.deleteUpload(oldestKey))
	}
}

func (v *viewer) deleteUploads(path string) tea.Cmd {
	var seq strings.Builder

	for key := range v.uploads {
		if key.path == path {
			seq.WriteString(v.deleteUpload(key))
		}
	}

	return v.emit(seq.String())
}

func (v *viewer) deleteUpload(key uploadKey) string {
	upload := v.uploads[key]
	delete(v.uploads, key)

	if upload.unsent.seq != "" {
		v.encoder.shared.discard(upload.unsent.shmPath)

		return ""
	}

	if upload.id == v.activeID {
		v.activeID = 0
	}

	return kitty.DeleteImage(upload.id, v.framing)
}

func (v *viewer) emit(seq string) tea.Cmd {
	switch {
	case seq == "":
		return nil
	case v.writeRaw != nil:
		v.writeRaw(seq)

		return nil
	default:
		return tea.Raw(seq)
	}
}
