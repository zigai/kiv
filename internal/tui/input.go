package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	defaultZoomStep    = 1.1
	defaultPanStep     = 6.0
	defaultFinePanStep = 1.0
)

func (v *viewer) buildViewerKeys() map[string]func(*viewer) tea.Cmd {
	keys := v.keys
	bindings := make(map[string]func(*viewer) tea.Cmd)
	bind := func(names []string, action func(*viewer) tea.Cmd) {
		for _, raw := range names {
			if key := strings.TrimSpace(raw); key != "" {
				bindings[key] = action
			}
		}
	}

	bind(keys.ZoomIn, zoomBy(v.zoomStep))
	bind(keys.ZoomOut, zoomBy(1.0/v.zoomStep))
	bind(keys.Fit, adjustView((*viewport.State).Fit))
	bind(keys.FitWidth, adjustView((*viewport.State).FitWidth))
	bind(keys.FitHeight, adjustView((*viewport.State).FitHeight))
	bind(keys.Native, adjustView((*viewport.State).SetNative))

	bind(keys.PanLeft, panOrStep(-1, v.panStep))
	bind(keys.PanRight, panOrStep(1, v.panStep))
	bind(keys.PanUp, panBy(0, -v.panStep))
	bind(keys.PanDown, panBy(0, v.panStep))
	bind(keys.FinePanLeft, panBy(-v.finePanStep, 0))
	bind(keys.FinePanRight, panBy(v.finePanStep, 0))
	bind(keys.FinePanUp, panBy(0, -v.finePanStep))
	bind(keys.FinePanDown, panBy(0, v.finePanStep))

	bind(keys.NextImage, func(v *viewer) tea.Cmd { return v.stepImage(1) })
	bind(keys.PrevImage, func(v *viewer) tea.Cmd { return v.stepImage(-1) })
	bind(keys.FirstImage, func(v *viewer) tea.Cmd { return v.jumpTo(0) })
	bind(keys.LastImage, func(v *viewer) tea.Cmd { return v.jumpTo(len(v.paths) - 1) })
	bind(keys.SetAnchor, (*viewer).setAnchor)
	bind(keys.Compare, (*viewer).toggleCompare)

	bind(keys.CycleBG, (*viewer).cycleBackground)
	bind(keys.RotateCW, transformBy(media.Transform.RotateCW))
	bind(keys.RotateCCW, transformBy(media.Transform.RotateCCW))
	bind(keys.FlipH, transformBy(media.Transform.ToggleFlipH))
	bind(keys.FlipV, transformBy(media.Transform.ToggleFlipV))
	bind(keys.TogglePlay, (*viewer).togglePlayback)
	bind(keys.PrevFrame, func(v *viewer) tea.Cmd { return v.stepFrame(-1) })
	bind(keys.NextFrame, func(v *viewer) tea.Cmd { return v.stepFrame(1) })

	bind(keys.Borderless, (*viewer).toggleBorderless)
	bind(keys.Reload, (*viewer).reload)
	bind(keys.Watch, (*viewer).toggleWatch)
	bind(keys.Mark, (*viewer).toggleMark)
	bind(keys.Trash, (*viewer).askTrash)
	bind(keys.CopyPath, (*viewer).copyPath)
	bind(keys.CopyImage, (*viewer).copyImage)
	bind(keys.OpenExternal, func(v *viewer) tea.Cmd { return v.openExternally(false) })
	bind(keys.OpenExternalQuit, func(v *viewer) tea.Cmd { return v.openExternally(true) })

	return bindings
}

func buildOverlayKeys(keys config.KeysConfig) map[string]func(*viewer) tea.Cmd {
	bindings := make(map[string]func(*viewer) tea.Cmd)
	bind := func(names []string, action func(*viewer) tea.Cmd) {
		for _, raw := range names {
			if key := strings.TrimSpace(raw); key != "" {
				bindings[key] = action
			}
		}
	}

	bind(keys.Quit, (*viewer).quit)
	bind(keys.Help, func(v *viewer) tea.Cmd { return v.toggleOverlay(overlayHelp) })
	bind(keys.Info, func(v *viewer) tea.Cmd { return v.toggleOverlay(overlayInfo) })
	bind(keys.Jump, (*viewer).openPicker)

	return bindings
}

func (v *viewer) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()

	switch {
	case v.trashTarget != "":
		return v.answerTrash(key == "y" || key == "Y")
	case key == "ctrl+c":
		return v.quit()
	case v.overlay == overlayPicker:
		return v.handlePickerKey(msg)
	case key == "esc":
		if v.overlay != overlayNone {
			return v.closeOverlay()
		}

		return v.quit()
	}

	if action, ok := v.viewerKeys[key]; ok {
		if v.overlay != overlayNone {
			return nil
		}

		return action(v)
	}

	if action, ok := v.overlayKeys[key]; ok {
		return action(v)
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

	return tea.Batch(v.schedulePaint(), v.scheduleFrame())
}

func adjustView(adjust func(*viewport.State)) func(*viewer) tea.Cmd {
	return func(v *viewer) tea.Cmd {
		if v.active == nil {
			return nil
		}

		adjust(&v.vp)

		return v.emit(v.placeSequence())
	}
}

func zoomBy(factor float64) func(*viewer) tea.Cmd {
	return adjustView(func(vp *viewport.State) { vp.ZoomCenter(factor) })
}

func panBy(cols float64, rows float64) func(*viewer) tea.Cmd {
	return func(v *viewer) tea.Cmd {
		if v.active == nil || !v.vp.CanPan() {
			return nil
		}

		v.vp.PanCells(cols, rows)

		return v.emit(v.placeSequence())
	}
}

func panOrStep(direction int, step float64) func(*viewer) tea.Cmd {
	pan := panBy(float64(direction)*step, 0)

	return func(v *viewer) tea.Cmd {
		if v.active != nil && v.vp.CanPan() {
			return pan(v)
		}

		return v.stepImage(direction)
	}
}

func transformBy(change func(media.Transform) media.Transform) func(*viewer) tea.Cmd {
	return func(v *viewer) tea.Cmd { return v.applyTransform(change) }
}
