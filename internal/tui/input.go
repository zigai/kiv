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
	case v.overlay == overlayPicker || v.overlay == overlayMenu:
		return keymap.ScopePicker
	default:
		return keymap.ScopeViewer
	}
}

func (v *viewer) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	res := v.matcher.Feed(v.activeScope(), msg)

	var inserted tea.Cmd

	if res.Text != "" {
		switch v.overlay {
		case overlayPicker:
			v.picker.insertText(res.Text)
			v.pickerHoverRow = -1
		case overlayMenu:
			inserted = v.insertMenuText(res.Text)
		case overlayNone, overlayHelp, overlayInfo:
		}
	}

	switch res.Kind {
	case keymap.MatchAction:
		return tea.Batch(inserted, v.dispatch(res.Action))
	case keymap.MatchNone, keymap.MatchPending, keymap.MatchText:
		return inserted
	}

	return inserted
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
	v.hoverHit = footerHit{}
	v.pickerHoverRow = -1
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
	v.hoverHit = footerHit{}
	v.pickerHoverRow = -1
	v.matcher.Reset()

	return tea.Batch(v.schedulePaint(), v.scheduleFrame())
}

func (v *viewer) adjustView(adjust func(*viewport.State)) tea.Cmd {
	if v.active == nil {
		return nil
	}

	return v.changeView(func() { adjust(&v.vp) })
}

// changeView redraws after a viewport change and resizes the popup if the zoom changed.
func (v *viewer) changeView(change func()) tea.Cmd {
	scale, mode := v.vp.Scale, v.vp.FitMode

	change()

	place := v.emit(v.placeSequence())
	if v.vp.Scale == scale && v.vp.FitMode == mode {
		return place
	}

	return tea.Batch(place, v.requestPopupResize(v.vp.ImageW, v.vp.ImageH))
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
