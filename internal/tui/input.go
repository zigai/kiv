package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	zoomInFactor     = 1.25
	zoomOutFactor    = 0.8
	panStepCells     = 6.0
	finePanStepCells = 1.0
)

var viewerKeys = keyMap(map[string]func(*viewer) tea.Cmd{
	"+ = z": zoomBy(zoomInFactor),
	"- _":   zoomBy(zoomOutFactor),
	"0 f":   adjustView((*viewport.State).Fit),
	"w":     adjustView((*viewport.State).FitWidth),
	"e":     adjustView((*viewport.State).FitHeight),
	"1":     adjustView((*viewport.State).SetNative),

	"left h":        panOrStep(-1),
	"right l":       panOrStep(1),
	"up k":          panBy(0, -panStepCells),
	"down j":        panBy(0, panStepCells),
	"H shift+left":  panBy(-finePanStepCells, 0),
	"L shift+right": panBy(finePanStepCells, 0),
	"K shift+up":    panBy(0, -finePanStepCells),
	"J shift+down":  panBy(0, finePanStepCells),

	"] n pgdown": func(v *viewer) tea.Cmd { return v.stepImage(1) },
	"[ p pgup":   func(v *viewer) tea.Cmd { return v.stepImage(-1) },
	"g home":     func(v *viewer) tea.Cmd { return v.jumpTo(0) },
	"G end":      func(v *viewer) tea.Cmd { return v.jumpTo(len(v.paths) - 1) },
	"m":          (*viewer).setAnchor,
	"space b":    (*viewer).toggleCompare,

	"t": (*viewer).cycleBackground,
	"r": transformBy(media.Transform.RotateCW),
	"R": transformBy(media.Transform.RotateCCW),
	"x": transformBy(media.Transform.ToggleFlipH),
	"X": transformBy(media.Transform.ToggleFlipV),
	"a": (*viewer).togglePlayback,
	",": func(v *viewer) tea.Cmd { return v.stepFrame(-1) },
	".": func(v *viewer) tea.Cmd { return v.stepFrame(1) },

	"tab":      (*viewer).toggleBorderless,
	"ctrl+r":   (*viewer).reload,
	"W":        (*viewer).toggleWatch,
	"s *":      (*viewer).toggleMark,
	"d delete": (*viewer).askTrash,
	"y":        (*viewer).copyPath,
	"Y":        (*viewer).copyImage,
	"o":        (*viewer).openExternally,
})

func (v *viewer) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()

	switch {
	case v.trashTarget != "":
		return v.answerTrash(key == "y" || key == "Y")
	case key == "ctrl+c":
		return v.quit()
	case v.overlay == overlayPicker:
		return v.handlePickerKey(msg)
	}

	if action, ok := viewerKeys[key]; ok {
		if v.overlay != overlayNone {
			return nil
		}

		return action(v)
	}

	return v.handleOverlayKey(key)
}

func (v *viewer) handleOverlayKey(key string) tea.Cmd {
	switch key {
	case "esc":
		if v.overlay != overlayNone {
			return v.closeOverlay()
		}

		return v.quit()
	case "q":
		return v.quit()
	case "?":
		return v.toggleOverlay(overlayHelp)
	case "i":
		return v.toggleOverlay(overlayInfo)
	case "/":
		return v.openPicker()
	default:
		return nil
	}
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

	factor := zoomInFactor

	//nolint:exhaustive // Other buttons do not zoom.
	switch mouse.Button {
	case tea.MouseWheelUp:
	case tea.MouseWheelDown:
		factor = zoomOutFactor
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

func keyMap(bindings map[string]func(*viewer) tea.Cmd) map[string]func(*viewer) tea.Cmd {
	expanded := make(map[string]func(*viewer) tea.Cmd)

	for keys, action := range bindings {
		for key := range strings.FieldsSeq(keys) {
			expanded[key] = action
		}
	}

	return expanded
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

func panOrStep(direction int) func(*viewer) tea.Cmd {
	pan := panBy(float64(direction)*panStepCells, 0)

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
