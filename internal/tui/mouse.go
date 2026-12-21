package tui

import (
	"image"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	overlayWheelStep    = 3
	doubleClickInterval = 400 * time.Millisecond
	doubleClickRadius   = 2
)

func (v *viewer) handleMouse(msg tea.MouseMsg) tea.Cmd {
	mouse := msg.Mouse()

	switch msg.(type) {
	case tea.MouseReleaseMsg:
		return v.handleRelease()
	case tea.MouseMotionMsg:
		return v.handleMotion(mouse)
	}

	_, wheel := msg.(tea.MouseWheelMsg)

	if v.trashTarget != "" {
		return v.handleTrashMouse(mouse, wheel)
	}

	// Footer controls work whatever overlay is open.
	if mouse.Y == v.footerRow() {
		if hit, ok := hitTestFooter(v.footerHits(), mouse.X); ok {
			return v.handleFooterMouse(mouse, hit, wheel)
		}
	}

	if v.overlay != overlayNone {
		col, row := mouse.X-v.canvasInset(), mouse.Y-v.canvasInset()

		return v.handleOverlayMouse(mouse.Button, col, row, wheel)
	}

	return v.handleCanvasMouse(mouse, wheel)
}

func (v *viewer) handleRelease() tea.Cmd {
	v.dragging = false

	kind, moved, anchorX := v.scrubKind, v.scrubMoved, v.scrubAnchorX
	v.scrubKind, v.scrubMoved = footerHitNone, false

	if moved {
		return nil
	}

	//nolint:exhaustive // Only these footer items can be scrubbed.
	switch kind {
	case footerHitZoom:
		return v.adjustView(toggleFitNative)
	case footerHitAnimation:
		return v.togglePlayback()
	case footerHitGalleryPos:
		return v.toggleImageMenu(anchorX)
	}

	return nil
}

func (v *viewer) handleMotion(mouse tea.Mouse) tea.Cmd {
	switch {
	case v.scrubKind != footerHitNone:
		return v.scrub(mouse)
	case v.dragging:
		return v.handleDrag(mouse)
	}

	v.hoverHit = footerHit{}
	if mouse.Y == v.footerRow() {
		v.hoverHit, _ = hitTestFooter(v.footerHits(), mouse.X)
	}

	col, row := mouse.X-v.canvasInset(), mouse.Y-v.canvasInset()

	switch v.overlay {
	case overlayMenu:
		v.ensureMenuLayout()
		v.menu.setHover(col, row)
	case overlayPicker:
		v.pickerHoverRow = v.pickerRowAt(col, row)
	case overlayNone, overlayHelp, overlayInfo:
	}

	return nil
}

func (v *viewer) scrub(mouse tea.Mouse) tea.Cmd {
	dx := mouse.X - v.scrubLastX
	if dx == 0 {
		return nil
	}

	v.scrubLastX = mouse.X
	v.scrubMoved = true

	//nolint:exhaustive // Only these footer items can be scrubbed.
	switch v.scrubKind {
	case footerHitZoom:
		return v.zoomBy(math.Pow(v.zoomStep, float64(dx)))
	case footerHitAnimation:
		return v.stepFrame(dx)
	case footerHitGalleryPos:
		return v.stepImage(dx)
	}

	return nil
}

func (v *viewer) handleTrashMouse(mouse tea.Mouse, wheel bool) tea.Cmd {
	if wheel {
		return nil
	}

	//nolint:exhaustive // Other buttons leave the prompt open.
	switch mouse.Button {
	case tea.MouseLeft:
		if mouse.Y != v.footerRow() {
			return v.answerTrash(false)
		}

		hit, _ := hitTestFooter(v.footerHits(), mouse.X)

		return v.answerTrash(hit.kind == footerHitTrashAccept)
	case tea.MouseRight:
		return v.answerTrash(false)
	}

	return nil
}

func (v *viewer) handleFooterMouse(mouse tea.Mouse, hit footerHit, wheel bool) tea.Cmd {
	if wheel {
		if direction := wheelDirection(mouse.Button); direction != 0 {
			return v.footerWheel(hit, direction)
		}

		return nil
	}

	//nolint:exhaustive // Other buttons do nothing on the footer.
	switch mouse.Button {
	case tea.MouseLeft:
		return v.footerClick(mouse, hit)
	case tea.MouseRight:
		return v.footerRightClick(hit)
	}

	return nil
}

func wheelDirection(button tea.MouseButton) int {
	//nolint:exhaustive // Only vertical wheel motion scrolls.
	switch button {
	case tea.MouseWheelUp:
		return -1
	case tea.MouseWheelDown:
		return 1
	}

	return 0
}

func (v *viewer) footerClick(mouse tea.Mouse, hit footerHit) tea.Cmd {
	anchorX := hit.minX - v.canvasInset()

	switch hit.kind {
	case footerHitPendingKeys:
		v.matcher.Reset()
	case footerHitOverlayPill:
		return v.closeOverlay()
	case footerHitBreadcrumbFile:
		return v.toggleImageMenu(anchorX)
	case footerHitBreadcrumbDir, footerHitBreadcrumbEllipsis:
		return v.toggleDirMenu(hit.path, anchorX)
	case footerHitHelpButton:
		return v.toggleOverlay(overlayHelp)
	case footerHitWatch:
		return v.toggleWatch()
	case footerHitCompare:
		return v.toggleCompare()
	case footerHitMarkedCount:
		return v.jumpToMarked(1)
	case footerHitSelected:
		return v.toggleMark()
	case footerHitGalleryPrev:
		return v.stepImage(-1)
	case footerHitGalleryNext:
		return v.stepImage(1)
	case footerHitTransform:
		return v.applyTransform(media.Transform.RotateCW)
	case footerHitFit:
		return v.adjustView(cycleFitMode)
	case footerHitDimensions:
		return v.toggleOverlay(overlayInfo)
	case footerHitGalleryPos, footerHitAnimation, footerHitZoom:
		// A release without motion clicks the item; motion scrubs it instead.
		v.scrubKind = hit.kind
		v.scrubLastX = mouse.X
		v.scrubMoved = false
		v.scrubAnchorX = anchorX
	case footerHitNone, footerHitTrashAccept, footerHitTrashCancel, footerHitOverlayScroll:
	}

	return nil
}

func (v *viewer) footerRightClick(hit footerHit) tea.Cmd {
	switch hit.kind {
	case footerHitBreadcrumbFile:
		return v.copyPath()
	case footerHitBreadcrumbDir, footerHitBreadcrumbEllipsis:
		return v.copyText(hit.path, "copied directory")
	case footerHitCompare:
		return v.clearAnchor()
	case footerHitMarkedCount:
		v.clearMarks()

		return v.setStatus("cleared marks")
	case footerHitGalleryPos:
		return v.jumpTo(v.prevIndex)
	case footerHitTransform:
		return v.resetTransform()
	case footerHitAnimation:
		return v.restartPlayback()
	case footerHitFit, footerHitZoom:
		return v.adjustView((*viewport.State).Fit)
	case footerHitDimensions:
		return v.copyInfo()
	case footerHitNone, footerHitTrashAccept, footerHitTrashCancel, footerHitHelpButton,
		footerHitWatch, footerHitSelected, footerHitGalleryPrev, footerHitGalleryNext,
		footerHitOverlayPill, footerHitOverlayScroll, footerHitPendingKeys:
	}

	return nil
}

func (v *viewer) footerWheel(hit footerHit, direction int) tea.Cmd {
	//nolint:exhaustive // Other footer items do not react to the wheel.
	switch hit.kind {
	case footerHitBreadcrumbFile, footerHitGalleryPrev, footerHitGalleryPos, footerHitGalleryNext:
		return v.stepImage(direction)
	case footerHitZoom:
		if direction < 0 {
			return v.zoomBy(v.zoomStep)
		}

		return v.zoomBy(1.0 / v.zoomStep)
	case footerHitAnimation:
		return v.stepFrame(direction)
	case footerHitTransform:
		if direction < 0 {
			return v.applyTransform(media.Transform.RotateCCW)
		}

		return v.applyTransform(media.Transform.RotateCW)
	case footerHitMarkedCount:
		return v.jumpToMarked(direction)
	case footerHitOverlayScroll:
		return v.scrollOverlay(direction * overlayWheelStep)
	}

	return nil
}

func (v *viewer) handleOverlayMouse(button tea.MouseButton, col int, row int, wheel bool) tea.Cmd {
	if wheel {
		if direction := wheelDirection(button); direction != 0 {
			return v.overlayWheel(direction)
		}

		return nil
	}

	switch v.overlay {
	case overlayMenu:
		return v.menuClick(button, col, row)
	case overlayPicker:
		return v.pickerClick(button, col, row)
	case overlayInfo:
		rect := v.floatingCardRect(v.canvasCols(), v.canvasRows())
		if button == tea.MouseLeft && !image.Pt(col, row).In(rect) {
			return v.closeOverlay()
		}
	case overlayHelp:
		if button == tea.MouseLeft {
			return v.helpClick(col, row)
		}
	case overlayNone:
	}

	return nil
}

func (v *viewer) overlayWheel(direction int) tea.Cmd {
	switch v.overlay {
	case overlayMenu:
		return v.scrollMenu(direction)
	case overlayPicker:
		v.picker.move(direction)
	case overlayHelp, overlayInfo:
		return v.scrollOverlay(direction * overlayWheelStep)
	case overlayNone:
	}

	return nil
}

func (v *viewer) menuClick(button tea.MouseButton, col int, row int) tea.Cmd {
	v.ensureMenuLayout()
	entry, _, onEntry := v.menu.hitRow(col, row)

	//nolint:exhaustive // Other buttons do nothing in the menu.
	switch button {
	case tea.MouseLeft:
		if onEntry {
			return v.acceptMenuEntry(entry)
		}

		if !v.menu.contains(col, row) {
			return v.closeOverlay()
		}
	case tea.MouseRight:
		switch {
		case !onEntry:
		case entry.kind == menuEntryImage:
			return v.toggleMarkOf(entry.path)
		case entry.kind == menuEntryDir:
			return v.switchDirectory(entry.path, "")
		}
	}

	return nil
}

func (v *viewer) pickerClick(button tea.MouseButton, col int, row int) tea.Cmd {
	index, onMatch := v.pickerMatchAt(col, row)

	//nolint:exhaustive // Other buttons do nothing in the picker.
	switch button {
	case tea.MouseLeft:
		if onMatch {
			v.picker.cursor = index

			return v.acceptPick()
		}

		if !image.Pt(col, row).In(v.pickerCard(v.canvasCols(), v.canvasRows()).rect) {
			return v.closeOverlay()
		}
	case tea.MouseRight:
		if onMatch {
			return v.toggleMarkOf(v.paths[v.picker.matches[index]])
		}
	}

	return nil
}

func (v *viewer) helpClick(col int, row int) tea.Cmd {
	switch v.helpHintTargetAt(col, row) {
	case helpHintUnbound:
		return v.dispatchHelp(keymap.ActionHelpToggleUnbound)
	case helpHintActionNames:
		return v.dispatchHelp(keymap.ActionHelpToggleActionNames)
	case helpHintClose:
		return v.closeOverlay()
	case helpHintNone:
	}

	return nil
}

func (v *viewer) handleCanvasMouse(mouse tea.Mouse, wheel bool) tea.Cmd {
	if !v.onCanvas(mouse) {
		return nil
	}

	if wheel {
		return v.canvasWheel(mouse)
	}

	//nolint:exhaustive // Other buttons do nothing on the canvas.
	switch mouse.Button {
	case tea.MouseLeft:
		return v.canvasClick(mouse)
	case tea.MouseMiddle:
		return v.adjustView(toggleFitNative)
	case tea.MouseBackward:
		return v.stepImage(-1)
	case tea.MouseForward:
		return v.stepImage(1)
	}

	return nil
}

func (v *viewer) canvasWheel(mouse tea.Mouse) tea.Cmd {
	//nolint:exhaustive // Only wheel buttons reach here.
	switch mouse.Button {
	case tea.MouseWheelUp:
		return v.zoomAt(v.zoomStep, mouse)
	case tea.MouseWheelDown:
		return v.zoomAt(1.0/v.zoomStep, mouse)
	case tea.MouseWheelLeft:
		return v.panOrStep(-1, v.panStep)
	case tea.MouseWheelRight:
		return v.panOrStep(1, v.panStep)
	}

	return nil
}

func (v *viewer) zoomAt(factor float64, mouse tea.Mouse) tea.Cmd {
	if v.active == nil {
		return nil
	}

	v.vp.ZoomBy(factor, mouse.X-v.canvasInset(), mouse.Y-v.canvasInset())

	return v.emit(v.placeSequence())
}

func (v *viewer) canvasClick(mouse tea.Mouse) tea.Cmd {
	now := time.Now()

	if v.isDoubleClick(now, mouse) {
		v.lastCanvasClickAt = time.Time{}

		return v.adjustView(toggleFitNative)
	}

	v.lastCanvasClickAt = now
	v.lastCanvasClickX, v.lastCanvasClickY = mouse.X, mouse.Y

	if v.active != nil {
		v.dragging = true
		v.dragLastX, v.dragLastY = mouse.X, mouse.Y
	}

	return nil
}

func (v *viewer) isDoubleClick(now time.Time, mouse tea.Mouse) bool {
	if v.lastCanvasClickAt.IsZero() || now.Sub(v.lastCanvasClickAt) > doubleClickInterval {
		return false
	}

	distance := abs(mouse.X-v.lastCanvasClickX) + abs(mouse.Y-v.lastCanvasClickY)

	return distance <= doubleClickRadius
}

func abs(n int) int {
	if n < 0 {
		return -n
	}

	return n
}

func (v *viewer) handleDrag(mouse tea.Mouse) tea.Cmd {
	dx, dy := mouse.X-v.dragLastX, mouse.Y-v.dragLastY
	if !v.dragging || (dx == 0 && dy == 0) {
		return nil
	}

	// A pan that ends where it started must not count toward a double click.
	v.lastCanvasClickAt = time.Time{}
	v.dragLastX, v.dragLastY = mouse.X, mouse.Y
	v.vp.PanCells(float64(-dx), float64(-dy))

	return v.emit(v.placeSequence())
}

func (v *viewer) onCanvas(mouse tea.Mouse) bool {
	col, row := mouse.X-v.canvasInset(), mouse.Y-v.canvasInset()

	return col >= 0 && row >= 0 && col < v.canvasCols() && row < v.canvasRows()
}
