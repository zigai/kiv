package tui

import (
	"math"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	halfPage = 0.5
	fullPage = 1.0
)

func (v *viewer) dispatch(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionNone:
		return nil
	case keymap.ActionQuit, keymap.ActionQuitNoOutput, keymap.ActionRedraw:
		return v.dispatchSession(action)
	case keymap.ActionZoomIn, keymap.ActionZoomOut, keymap.ActionFit, keymap.ActionFitWidth,
		keymap.ActionFitHeight, keymap.ActionNative, keymap.ActionZoomInFine,
		keymap.ActionZoomOutFine, keymap.ActionZoomInCoarse, keymap.ActionZoomOutCoarse,
		keymap.ActionZoom50, keymap.ActionZoom200, keymap.ActionToggleFitNative,
		keymap.ActionCycleFitMode, keymap.ActionResetView:
		return v.dispatchZoom(action)
	case keymap.ActionPanLeftOrPrev, keymap.ActionPanRightOrNext, keymap.ActionPanUp,
		keymap.ActionPanDown, keymap.ActionFinePanLeft, keymap.ActionFinePanRight,
		keymap.ActionFinePanUp, keymap.ActionFinePanDown, keymap.ActionPanLeft,
		keymap.ActionPanRight, keymap.ActionPanHalfPageUp, keymap.ActionPanHalfPageDown,
		keymap.ActionPanHalfPageLeft, keymap.ActionPanHalfPageRight, keymap.ActionPanPageUp,
		keymap.ActionPanPageDown, keymap.ActionPanPageLeft, keymap.ActionPanPageRight,
		keymap.ActionPanEdgeLeft, keymap.ActionPanEdgeRight, keymap.ActionPanEdgeTop,
		keymap.ActionPanEdgeBottom, keymap.ActionPanCenter:
		return v.dispatchPan(action)
	case keymap.ActionNextImage, keymap.ActionPrevImage, keymap.ActionFirstImage,
		keymap.ActionLastImage, keymap.ActionNextImageClamp, keymap.ActionPrevImageClamp,
		keymap.ActionNextMarked, keymap.ActionPrevMarked, keymap.ActionJumpBack,
		keymap.ActionSetAnchor, keymap.ActionCompare, keymap.ActionClearAnchor:
		return v.dispatchGallery(action)
	case keymap.ActionRotateCW, keymap.ActionRotateCCW, keymap.ActionFlipH, keymap.ActionFlipV,
		keymap.ActionRotate180, keymap.ActionResetTransform, keymap.ActionCycleBG,
		keymap.ActionToggleBorderless, keymap.ActionCycleBGPrev, keymap.ActionSetBGDark,
		keymap.ActionSetBGLight, keymap.ActionSetBGChecker, keymap.ActionBorderlessOn,
		keymap.ActionBorderlessOff:
		return v.dispatchAppearance(action)
	case keymap.ActionTogglePlay, keymap.ActionPrevFrame, keymap.ActionNextFrame,
		keymap.ActionPlay, keymap.ActionPause, keymap.ActionFirstFrame,
		keymap.ActionLastFrame, keymap.ActionRestartAnimation:
		return v.dispatchAnimation(action)
	case keymap.ActionToggleMark, keymap.ActionMark, keymap.ActionUnmark,
		keymap.ActionMarkAndNext, keymap.ActionUnmarkAndNext, keymap.ActionMarkAll,
		keymap.ActionUnmarkAll, keymap.ActionInvertMarks:
		return v.dispatchMarking(action)
	case keymap.ActionReload, keymap.ActionToggleWatch, keymap.ActionWatchOn,
		keymap.ActionWatchOff, keymap.ActionTrash, keymap.ActionTrashNow,
		keymap.ActionCopyPath, keymap.ActionCopyImage, keymap.ActionCopyFilename,
		keymap.ActionCopyDir, keymap.ActionOpenExternal, keymap.ActionOpenExternalQuit:
		return v.dispatchFiles(action)
	case keymap.ActionOpenHelp, keymap.ActionOpenInfo, keymap.ActionOpenPicker,
		keymap.ActionCloseOverlay, keymap.ActionToggleHelp, keymap.ActionToggleInfo,
		keymap.ActionScrollDown, keymap.ActionScrollUp, keymap.ActionPageDown,
		keymap.ActionPageUp, keymap.ActionScrollTop, keymap.ActionScrollBottom,
		keymap.ActionHalfPageDown, keymap.ActionHalfPageUp:
		return v.dispatchOverlay(action)
	case keymap.ActionHelpToggleUnbound, keymap.ActionHelpToggleActionNames,
		keymap.ActionHelpShowUnbound, keymap.ActionHelpHideUnbound,
		keymap.ActionHelpNextScope, keymap.ActionHelpPrevScope, keymap.ActionCopyInfo:
		return v.dispatchHelp(action)
	case keymap.ActionPickerAccept, keymap.ActionPickerCancel, keymap.ActionPickerMoveUp,
		keymap.ActionPickerMoveDown, keymap.ActionPickerEraseChar,
		keymap.ActionPickerEraseWord, keymap.ActionPickerClearQuery,
		keymap.ActionPickerCancelIfEmpty, keymap.ActionPickerPageUp,
		keymap.ActionPickerPageDown, keymap.ActionPickerHalfPageUp,
		keymap.ActionPickerHalfPageDown, keymap.ActionPickerMoveTop,
		keymap.ActionPickerMoveBottom, keymap.ActionPickerMoveUpWrap,
		keymap.ActionPickerMoveDownWrap, keymap.ActionPickerToggleMark,
		keymap.ActionPickerAcceptKeepOpen:
		return v.dispatchPicker(action)
	case keymap.ActionConfirmAccept:
		return v.answerTrash(true)
	case keymap.ActionConfirmCancel:
		return v.answerTrash(false)
	}

	return nil
}

//nolint:exhaustive // dispatch routes only session actions here.
func (v *viewer) dispatchSession(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionQuit:
		return v.quit()
	case keymap.ActionQuitNoOutput:
		v.suppressOutput = true

		return v.quit()
	case keymap.ActionRedraw:
		return v.redraw()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only zoom actions here.
func (v *viewer) dispatchZoom(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionZoomIn:
		return v.zoomBy(v.zoomStep)
	case keymap.ActionZoomOut:
		return v.zoomBy(1.0 / v.zoomStep)
	case keymap.ActionZoomInFine:
		return v.zoomBy(math.Sqrt(v.zoomStep))
	case keymap.ActionZoomOutFine:
		return v.zoomBy(1.0 / math.Sqrt(v.zoomStep))
	case keymap.ActionZoomInCoarse:
		return v.zoomBy(v.zoomStep * v.zoomStep)
	case keymap.ActionZoomOutCoarse:
		return v.zoomBy(1.0 / (v.zoomStep * v.zoomStep))
	case keymap.ActionZoom50:
		return v.adjustView(func(vp *viewport.State) { vp.SetScale(0.5) })
	case keymap.ActionZoom200:
		return v.adjustView(func(vp *viewport.State) { vp.SetScale(2.0) })
	case keymap.ActionFit:
		return v.adjustView((*viewport.State).Fit)
	case keymap.ActionFitWidth:
		return v.adjustView((*viewport.State).FitWidth)
	case keymap.ActionFitHeight:
		return v.adjustView((*viewport.State).FitHeight)
	case keymap.ActionNative:
		return v.adjustView((*viewport.State).SetNative)
	case keymap.ActionToggleFitNative:
		return v.adjustView(toggleFitNative)
	case keymap.ActionCycleFitMode:
		return v.adjustView(cycleFitMode)
	case keymap.ActionResetView:
		return v.resetView()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only pan actions here.
func (v *viewer) dispatchPan(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionPanLeftOrPrev:
		return v.panOrStep(-1, v.panStep)
	case keymap.ActionPanRightOrNext:
		return v.panOrStep(1, v.panStep)
	case keymap.ActionPanLeft:
		return v.panBy(-v.panStep, 0)
	case keymap.ActionPanRight:
		return v.panBy(v.panStep, 0)
	case keymap.ActionPanUp:
		return v.panBy(0, -v.panStep)
	case keymap.ActionPanDown:
		return v.panBy(0, v.panStep)
	case keymap.ActionFinePanLeft:
		return v.panBy(-v.finePanStep, 0)
	case keymap.ActionFinePanRight:
		return v.panBy(v.finePanStep, 0)
	case keymap.ActionFinePanUp:
		return v.panBy(0, -v.finePanStep)
	case keymap.ActionFinePanDown:
		return v.panBy(0, v.finePanStep)
	case keymap.ActionPanCenter:
		return v.adjustView((*viewport.State).Center)
	}

	return v.dispatchPanSpan(action)
}

//nolint:exhaustive // dispatchPan routes only page and edge pan actions here.
func (v *viewer) dispatchPanSpan(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionPanHalfPageUp:
		return v.panSpan(0, -1, halfPage)
	case keymap.ActionPanHalfPageDown:
		return v.panSpan(0, 1, halfPage)
	case keymap.ActionPanHalfPageLeft:
		return v.panSpan(-1, 0, halfPage)
	case keymap.ActionPanHalfPageRight:
		return v.panSpan(1, 0, halfPage)
	case keymap.ActionPanPageUp:
		return v.panSpan(0, -1, fullPage)
	case keymap.ActionPanPageDown:
		return v.panSpan(0, 1, fullPage)
	case keymap.ActionPanPageLeft:
		return v.panSpan(-1, 0, fullPage)
	case keymap.ActionPanPageRight:
		return v.panSpan(1, 0, fullPage)
	case keymap.ActionPanEdgeLeft:
		return v.panToEdge(-1, 0)
	case keymap.ActionPanEdgeRight:
		return v.panToEdge(1, 0)
	case keymap.ActionPanEdgeTop:
		return v.panToEdge(0, -1)
	case keymap.ActionPanEdgeBottom:
		return v.panToEdge(0, 1)
	}

	return nil
}

//nolint:exhaustive // dispatch routes only gallery actions here.
func (v *viewer) dispatchGallery(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionNextImage:
		return v.stepImage(1)
	case keymap.ActionPrevImage:
		return v.stepImage(-1)
	case keymap.ActionFirstImage:
		return v.jumpTo(0)
	case keymap.ActionLastImage:
		return v.jumpTo(len(v.paths) - 1)
	case keymap.ActionNextImageClamp:
		return v.jumpTo(v.index + 1)
	case keymap.ActionPrevImageClamp:
		return v.jumpTo(v.index - 1)
	case keymap.ActionNextMarked:
		return v.jumpToMarked(1)
	case keymap.ActionPrevMarked:
		return v.jumpToMarked(-1)
	case keymap.ActionJumpBack:
		return v.jumpTo(v.prevIndex)
	case keymap.ActionSetAnchor:
		return v.setAnchor()
	case keymap.ActionCompare:
		return v.toggleCompare()
	case keymap.ActionClearAnchor:
		return v.clearAnchor()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only transform and appearance actions here.
func (v *viewer) dispatchAppearance(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionRotateCW:
		return v.applyTransform(media.Transform.RotateCW)
	case keymap.ActionRotateCCW:
		return v.applyTransform(media.Transform.RotateCCW)
	case keymap.ActionRotate180:
		return v.applyTransform(media.Transform.Rotate180)
	case keymap.ActionFlipH:
		return v.applyTransform(media.Transform.ToggleFlipH)
	case keymap.ActionFlipV:
		return v.applyTransform(media.Transform.ToggleFlipV)
	case keymap.ActionResetTransform:
		return v.resetTransform()
	case keymap.ActionCycleBG:
		return v.cycleBackground(1)
	case keymap.ActionCycleBGPrev:
		return v.cycleBackground(-1)
	case keymap.ActionSetBGDark:
		return v.setBackground(media.BackgroundDark)
	case keymap.ActionSetBGLight:
		return v.setBackground(media.BackgroundLight)
	case keymap.ActionSetBGChecker:
		return v.setBackground(media.BackgroundChecker)
	case keymap.ActionToggleBorderless:
		return v.toggleBorderless()
	case keymap.ActionBorderlessOn:
		return v.setBorderless(true)
	case keymap.ActionBorderlessOff:
		return v.setBorderless(false)
	}

	return nil
}

//nolint:exhaustive // dispatch routes only animation actions here.
func (v *viewer) dispatchAnimation(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionTogglePlay:
		return v.togglePlayback()
	case keymap.ActionPlay:
		return v.play()
	case keymap.ActionPause:
		return v.pause()
	case keymap.ActionPrevFrame:
		return v.stepFrame(-1)
	case keymap.ActionNextFrame:
		return v.stepFrame(1)
	case keymap.ActionFirstFrame:
		return v.seekFrame(0)
	case keymap.ActionLastFrame:
		return v.seekLastFrame()
	case keymap.ActionRestartAnimation:
		return v.restartPlayback()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only marking actions here.
func (v *viewer) dispatchMarking(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionToggleMark:
		return v.toggleMark()
	case keymap.ActionMark:
		return v.setMark(true)
	case keymap.ActionUnmark:
		return v.setMark(false)
	case keymap.ActionMarkAndNext:
		return tea.Batch(v.setMark(true), v.stepImage(1))
	case keymap.ActionUnmarkAndNext:
		return tea.Batch(v.setMark(false), v.stepImage(1))
	case keymap.ActionMarkAll:
		v.markAll()
	case keymap.ActionUnmarkAll:
		v.clearMarks()
	case keymap.ActionInvertMarks:
		v.invertMarks()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only file actions here.
func (v *viewer) dispatchFiles(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionReload:
		return v.reload()
	case keymap.ActionToggleWatch:
		return v.toggleWatch()
	case keymap.ActionWatchOn:
		return v.watchOn()
	case keymap.ActionWatchOff:
		return v.watchOff()
	case keymap.ActionTrash:
		return v.askTrash()
	case keymap.ActionTrashNow:
		return v.trashNow()
	case keymap.ActionCopyPath:
		return v.copyPath()
	case keymap.ActionCopyImage:
		return v.copyImage()
	case keymap.ActionCopyFilename:
		return v.copyFilename()
	case keymap.ActionCopyDir:
		return v.copyDir()
	case keymap.ActionOpenExternal:
		return v.openExternally(false)
	case keymap.ActionOpenExternalQuit:
		return v.openExternally(true)
	}

	return nil
}

//nolint:exhaustive // dispatch routes only overlay actions here.
func (v *viewer) dispatchOverlay(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionOpenHelp:
		return v.openOverlay(overlayHelp)
	case keymap.ActionOpenInfo:
		return v.openOverlay(overlayInfo)
	case keymap.ActionOpenPicker:
		return v.openPicker()
	case keymap.ActionCloseOverlay:
		return v.closeOverlay()
	case keymap.ActionToggleHelp:
		return v.toggleOverlay(overlayHelp)
	case keymap.ActionToggleInfo:
		return v.toggleOverlay(overlayInfo)
	case keymap.ActionScrollDown:
		return v.scrollOverlay(1)
	case keymap.ActionScrollUp:
		return v.scrollOverlay(-1)
	case keymap.ActionPageDown:
		return v.scrollOverlay(v.overlayPageStep())
	case keymap.ActionPageUp:
		return v.scrollOverlay(-v.overlayPageStep())
	case keymap.ActionHalfPageDown:
		return v.scrollOverlay(max(v.overlayPageStep()/2, 1))
	case keymap.ActionHalfPageUp:
		return v.scrollOverlay(-max(v.overlayPageStep()/2, 1))
	case keymap.ActionScrollTop:
		return v.scrollOverlayTo(0)
	case keymap.ActionScrollBottom:
		return v.scrollOverlayToBottom()
	}

	return nil
}

//nolint:exhaustive // dispatch routes only help and info actions here.
func (v *viewer) dispatchHelp(action keymap.Action) tea.Cmd {
	switch action {
	case keymap.ActionHelpToggleUnbound:
		v.helpShowUnbound = !v.helpShowUnbound
	case keymap.ActionHelpToggleActionNames:
		v.helpShowActionNames = !v.helpShowActionNames
	case keymap.ActionHelpShowUnbound:
		v.helpShowUnbound = true
	case keymap.ActionHelpHideUnbound:
		v.helpShowUnbound = false
	case keymap.ActionHelpNextScope:
		return v.jumpHelpScope(1)
	case keymap.ActionHelpPrevScope:
		return v.jumpHelpScope(-1)
	case keymap.ActionCopyInfo:
		return v.copyInfo()
	}

	v.clampOverlayScroll()

	return nil
}

//nolint:exhaustive // dispatch routes only picker actions here.
func (v *viewer) dispatchPicker(action keymap.Action) tea.Cmd {
	if v.overlay == overlayMenu {
		return v.dispatchMenu(action)
	}

	v.pickerHoverRow = -1

	switch action {
	case keymap.ActionPickerAccept:
		return v.acceptPick()
	case keymap.ActionPickerAcceptKeepOpen:
		return v.acceptPickKeepOpen()
	case keymap.ActionPickerCancel:
		return v.closeOverlay()
	case keymap.ActionPickerCancelIfEmpty:
		if v.picker.query == "" {
			return v.closeOverlay()
		}
	case keymap.ActionPickerToggleMark:
		return v.toggleMarkOfMatch()
	case keymap.ActionPickerEraseChar:
		v.picker.eraseRune()
	case keymap.ActionPickerEraseWord:
		v.picker.eraseWord()
	case keymap.ActionPickerClearQuery:
		v.picker.setQuery("")
	default:
		v.movePicker(action)
	}

	return nil
}

//nolint:exhaustive // dispatchPicker routes only picker movement actions here.
func (v *viewer) movePicker(action keymap.Action) {
	switch action {
	case keymap.ActionPickerMoveUp:
		v.picker.move(-1)
	case keymap.ActionPickerMoveDown:
		v.picker.move(1)
	case keymap.ActionPickerPageUp:
		v.picker.move(-v.pickerPageRows())
	case keymap.ActionPickerPageDown:
		v.picker.move(v.pickerPageRows())
	case keymap.ActionPickerHalfPageUp:
		v.picker.move(-max(v.pickerPageRows()/2, 1))
	case keymap.ActionPickerHalfPageDown:
		v.picker.move(max(v.pickerPageRows()/2, 1))
	case keymap.ActionPickerMoveTop:
		v.picker.cursor = 0
	case keymap.ActionPickerMoveBottom:
		v.picker.cursor = max(len(v.picker.matches)-1, 0)
	case keymap.ActionPickerMoveUpWrap:
		v.picker.wrap(-1)
	case keymap.ActionPickerMoveDownWrap:
		v.picker.wrap(1)
	}
}

func toggleFitNative(vp *viewport.State) {
	if vp.IsFitContain() {
		vp.SetNative()

		return
	}

	vp.Fit()
}

func cycleFitMode(vp *viewport.State) {
	switch vp.FitMode {
	case viewport.FitContain:
		vp.FitWidth()
	case viewport.FitWidth:
		vp.FitHeight()
	case viewport.FitHeight:
		vp.SetNative()
	case viewport.FitNone:
		vp.Fit()
	}
}
