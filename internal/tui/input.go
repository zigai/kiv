package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	defaultZoomStep    = 1.1
	defaultPanStep     = 6.0
	defaultFinePanStep = 1.0
)

func (v *viewer) activeScope() keymap.Scope {
	switch {
	case v.trashTarget != "":
		return keymap.ScopeConfirm
	case v.overlay == overlayHelp:
		return keymap.ScopeHelp
	case v.overlay == overlayInfo:
		return keymap.ScopeInfo
	case v.overlay == overlayPicker:
		return keymap.ScopePicker
	default:
		return keymap.ScopeViewer
	}
}

func (v *viewer) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	res := v.matcher.Feed(v.activeScope(), msg)
	if res.Text != "" && v.overlay == overlayPicker {
		v.picker.insertText(res.Text)
	}

	switch res.Kind {
	case keymap.MatchAction:
		return v.dispatch(res.Action)
	case keymap.MatchNone, keymap.MatchPending, keymap.MatchText:
		return nil
	}

	return nil
}

func (v *viewer) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if _, released := msg.(tea.MouseReleaseMsg); released {
		v.dragging = false

		return nil
	}

	if v.overlay != overlayNone || v.active == nil {
		return nil
	}

	mouse := msg.Mouse()

	switch msg.(type) {
	case tea.MouseWheelMsg:
		return v.handleWheel(mouse)
	case tea.MouseClickMsg:
		if mouse.Button == tea.MouseLeft && v.onCanvas(mouse) {
			v.dragging = true
			v.dragLastX, v.dragLastY = mouse.X, mouse.Y
		}
	case tea.MouseMotionMsg:
		return v.handleDrag(mouse)
	}

	return nil
}

func (v *viewer) handleWheel(mouse tea.Mouse) tea.Cmd {
	if !v.onCanvas(mouse) {
		return nil
	}

	factor := v.zoomStep

	//nolint:exhaustive // Other buttons do not zoom.
	switch mouse.Button {
	case tea.MouseWheelUp:
	case tea.MouseWheelDown:
		factor = 1.0 / v.zoomStep
	default:
		return nil
	}

	v.vp.ZoomBy(factor, mouse.X-v.canvasInset(), mouse.Y-v.canvasInset())

	return v.emit(v.placeSequence())
}

func (v *viewer) handleDrag(mouse tea.Mouse) tea.Cmd {
	dx, dy := mouse.X-v.dragLastX, mouse.Y-v.dragLastY
	if !v.dragging || (dx == 0 && dy == 0) {
		return nil
	}

	v.dragLastX, v.dragLastY = mouse.X, mouse.Y
	v.vp.PanCells(float64(-dx), float64(-dy))

	return v.emit(v.placeSequence())
}

func (v *viewer) onCanvas(mouse tea.Mouse) bool {
	col, row := mouse.X-v.canvasInset(), mouse.Y-v.canvasInset()

	return col >= 0 && row >= 0 && col < v.canvasCols() && row < v.canvasRows()
}

func (v *viewer) toggleOverlay(target overlay) tea.Cmd {
	if v.overlay == target {
		return v.closeOverlay()
	}

	return v.openOverlay(target)
}

func (v *viewer) openOverlay(target overlay) tea.Cmd {
	wasHidden := v.overlay.hidesImage()
	v.overlay = target
	v.dragging = false
	v.overlayScroll = 0
	v.matcher.Reset()

	if target.hidesImage() {
		if wasHidden {
			return nil
		}

		return tea.Batch(v.hidePlacement(), v.scheduleFrame())
	}

	return tea.Batch(v.schedulePaint(), v.scheduleFrame())
}

func (v *viewer) closeOverlay() tea.Cmd {
	v.overlay = overlayNone
	v.overlayScroll = 0
	v.matcher.Reset()

	return tea.Batch(v.schedulePaint(), v.scheduleFrame())
}

func (v *viewer) adjustView(adjust func(*viewport.State)) tea.Cmd {
	if v.active == nil {
		return nil
	}

	adjust(&v.vp)

	return v.emit(v.placeSequence())
}

func (v *viewer) zoomBy(factor float64) tea.Cmd {
	return v.adjustView(func(vp *viewport.State) { vp.ZoomCenter(factor) })
}

func (v *viewer) panBy(cols float64, rows float64) tea.Cmd {
	if v.active == nil || !v.vp.CanPan() {
		return nil
	}

	v.vp.PanCells(cols, rows)

	return v.emit(v.placeSequence())
}

func (v *viewer) panOrStep(direction int, step float64) tea.Cmd {
	if v.active != nil && v.vp.CanPan() {
		return v.panBy(float64(direction)*step, 0)
	}

	return v.stepImage(direction)
}

func (v *viewer) panToEdge(dx int, dy int) tea.Cmd {
	if v.active == nil || !v.vp.CanPan() {
		return nil
	}

	return v.adjustView(func(vp *viewport.State) { vp.PanToEdge(dx, dy) })
}

func (v *viewer) panSpan(dx int, dy int, fraction float64) tea.Cmd {
	span := float64(v.canvasRows())
	if dx != 0 {
		span = float64(v.canvasCols())
	}

	amount := max(span*fraction, 1)

	return v.panBy(float64(dx)*amount, float64(dy)*amount)
}
