package tui

import (
	"image"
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
	width    int
	height   int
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
	return v.active != nil && !v.overlay.hidesImage() && !v.paintPending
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

	p := scaleSourceCrop(v.offsetPlacement(), v.vp.ImageW, v.vp.ImageH, v.activeW, v.activeH)
	if v.framing == kitty.FramingTmuxPassthrough {
		seq := kitty.Place(v.activeID, placementID, p, v.framing)
		if seq != "" {
			v.placedCount = 1
		}

		return seq
	}

	strips := []viewport.Placement{p}

	if v.overlay == overlayInfo || v.overlay == overlayMenu {
		cardRect := v.floatingCardRect(v.canvasCols(), v.canvasRows())
		inset := v.canvasInset()
		strips = splitPlacement(p, cardRect.Add(image.Pt(inset, inset)))
	}

	var seq strings.Builder

	var placed uint32

	for _, strip := range strips {
		part := kitty.Place(v.activeID, placementID+placed, strip, v.framing)
		if part == "" {
			continue
		}

		seq.WriteString(part)

		placed++
	}

	for placeID := placementID + placed; placeID < placementID+v.placedCount; placeID++ {
		seq.WriteString(kitty.DeletePlacement(v.activeID, placeID, v.framing))
	}

	v.placedCount = placed

	return seq.String()
}

func splitPlacement(p viewport.Placement, hole image.Rectangle) []viewport.Placement {
	dst := image.Rect(p.DstCol, p.DstRow, p.DstCol+p.DstCols, p.DstRow+p.DstRows)

	cut := dst.Intersect(hole)
	if cut.Empty() {
		return []viewport.Placement{p}
	}

	regions := [4]image.Rectangle{
		image.Rect(dst.Min.X, dst.Min.Y, dst.Max.X, cut.Min.Y),
		image.Rect(dst.Min.X, cut.Max.Y, dst.Max.X, dst.Max.Y),
		image.Rect(dst.Min.X, cut.Min.Y, cut.Min.X, cut.Max.Y),
		image.Rect(cut.Max.X, cut.Min.Y, dst.Max.X, cut.Max.Y),
	}

	strips := make([]viewport.Placement, 0, len(regions))
	for _, region := range regions {
		if strip, ok := cropPlacement(p, region); ok {
			strips = append(strips, strip)
		}
	}

	return strips
}

func cropPlacement(p viewport.Placement, dst image.Rectangle) (viewport.Placement, bool) {
	if dst.Empty() || p.DstCols <= 0 || p.DstRows <= 0 {
		return viewport.Placement{}, false
	}

	x0 := p.SrcX + (dst.Min.X-p.DstCol)*p.SrcW/p.DstCols
	x1 := p.SrcX + (dst.Max.X-p.DstCol)*p.SrcW/p.DstCols
	y0 := p.SrcY + (dst.Min.Y-p.DstRow)*p.SrcH/p.DstRows

	y1 := p.SrcY + (dst.Max.Y-p.DstRow)*p.SrcH/p.DstRows
	if x1 <= x0 || y1 <= y0 {
		return viewport.Placement{}, false
	}

	return viewport.Placement{
		SrcX:    x0,
		SrcY:    y0,
		SrcW:    x1 - x0,
		SrcH:    y1 - y0,
		DstCol:  dst.Min.X,
		DstRow:  dst.Min.Y,
		DstCols: dst.Dx(),
		DstRows: dst.Dy(),
	}, true
}

func scaleSourceCrop(
	p viewport.Placement,
	fromW int,
	fromH int,
	toW int,
	toH int,
) viewport.Placement {
	if toW <= 0 || toH <= 0 || fromW <= 0 || fromH <= 0 || (toW == fromW && toH == fromH) {
		return p
	}

	x0 := p.SrcX * toW / fromW
	x1 := (p.SrcX + p.SrcW) * toW / fromW
	y0 := p.SrcY * toH / fromH
	y1 := (p.SrcY + p.SrcH) * toH / fromH

	p.SrcX = min(max(x0, 0), toW-1)
	p.SrcY = min(max(y0, 0), toH-1)
	p.SrcW = min(max(x1-p.SrcX, 1), toW-p.SrcX)
	p.SrcH = min(max(y1-p.SrcY, 1), toH-p.SrcY)

	return p
}

func (v *viewer) offsetPlacement() viewport.Placement {
	p := v.vp.Placement()
	p.DstCol += v.canvasInset()
	p.DstRow += v.canvasInset()

	return p
}

func (v *viewer) deletePlacements(id uint32, count uint32) string {
	if id == 0 || count == 0 {
		return ""
	}

	if v.framing == kitty.FramingTmuxPassthrough || count == 1 {
		return kitty.DeletePlacement(id, placementID, v.framing)
	}

	var seq strings.Builder

	for placeID := placementID; placeID < placementID+count; placeID++ {
		seq.WriteString(kitty.DeletePlacement(id, placeID, v.framing))
	}

	return seq.String()
}

func (v *viewer) hidePlacement() tea.Cmd {
	seq := v.deletePlacements(v.activeID, v.placedCount)
	v.placedCount = 0

	return v.emit(seq)
}

// clearCanvas removes the previous image when the current one has none to show.
func (v *viewer) clearCanvas() tea.Cmd {
	seq := v.deletePlacements(v.activeID, v.placedCount)
	v.activeID = 0
	v.activeW = 0
	v.activeH = 0
	v.placedCount = 0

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
		return v.startFrameEncode(key)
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
	prevPlaced := v.placedCount
	v.activeID = upload.id
	v.activeKey = key
	v.activeW = upload.width
	v.activeH = upload.height

	if previous != v.activeID {
		v.placedCount = 0
	}

	var seq strings.Builder

	seq.WriteString(upload.takeUnsent())

	// The new frame goes up before the old one comes down to avoid a blank gap.
	seq.WriteString(v.placeSequence())

	if previous != v.activeID {
		seq.WriteString(v.deletePlacements(previous, prevPlaced))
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
		v.activeW = 0
		v.activeH = 0
		v.placedCount = 0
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
