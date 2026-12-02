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
	paintDelay          = 20 * time.Millisecond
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
}

// schedulePaint defers the next Kitty placement until Bubble Tea has flushed
// the text it draws this frame, which could otherwise overwrite the image.
func (v *viewer) schedulePaint() tea.Cmd {
	if v.protocol == kitty.ProtocolHalfblock {
		return nil
	}

	v.paintSeq++
	v.paintPending = true
	seq := v.paintSeq

	return tea.Tick(paintDelay, func(time.Time) tea.Msg {
		return paintImageMsg{seq: seq}
	})
}

func (v *viewer) handlePaint(msg paintImageMsg) tea.Cmd {
	if msg.seq != v.paintSeq {
		return nil
	}

	v.paintPending = false
	v.painted = true

	return v.showFrame()
}

func (v *viewer) placeSequence() string {
	if v.activeID == 0 || v.active == nil || v.overlay != overlayNone || v.paintPending {
		return ""
	}

	return kitty.Place(v.activeID, placementID, v.offsetPlacement(), v.passthrough)
}

func (v *viewer) offsetPlacement() viewport.Placement {
	p := v.vp.Placement()
	p.DstCol += v.canvasInset()
	p.DstRow += v.canvasInset()

	return p
}

func (v *viewer) hidePlacement() tea.Cmd {
	return rawCmd(kitty.DeletePlacement(v.activeID, placementID, v.passthrough))
}

// clearCanvas removes the previous image when the current one has none to show.
func (v *viewer) clearCanvas() tea.Cmd {
	seq := kitty.DeletePlacement(v.activeID, placementID, v.passthrough)
	v.activeID = 0

	return rawCmd(seq + v.evictUploads())
}

// showFrame uploads the current frame when needed and places it.
func (v *viewer) showFrame() tea.Cmd {
	// Kitty keeps separate images for the main and alternate screens, so nothing
	// may be uploaded before Bubble Tea has switched to the alternate one.
	if v.protocol == kitty.ProtocolHalfblock || v.active == nil || !v.painted {
		return nil
	}

	var seq strings.Builder

	key := v.currentUploadKey()

	upload, ok := v.uploads[key]
	if !ok {
		_, pngBytes, err := v.active.Render(key.frame, key.transform, key.bg)
		if err != nil {
			return v.failDisplay(err)
		}

		v.nextKittyID++
		upload = &gpuUpload{id: v.nextKittyID, lastUse: 0, animated: v.active.IsAnimated()}
		v.uploads[key] = upload

		seq.WriteString(kitty.UploadPNG(upload.id, pngBytes, v.passthrough))
	}

	v.useClock++
	upload.lastUse = v.useClock
	previous := v.activeID
	v.activeID = upload.id

	// The new frame goes up before the old one comes down to avoid a blank gap.
	seq.WriteString(v.placeSequence())

	if previous != v.activeID {
		seq.WriteString(kitty.DeletePlacement(previous, placementID, v.passthrough))
	}

	seq.WriteString(v.evictUploads())

	return rawCmd(seq.String())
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

	return rawCmd(seq.String())
}

func (v *viewer) deleteUpload(key uploadKey) string {
	id := v.uploads[key].id
	delete(v.uploads, key)

	if id == v.activeID {
		v.activeID = 0
	}

	return kitty.DeleteImage(id, v.passthrough)
}

func rawCmd(seq string) tea.Cmd {
	if seq == "" {
		return nil
	}

	return tea.Raw(seq)
}
