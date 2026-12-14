package keymap

type Action uint16

const (
	ActionNone Action = iota

	ActionQuit
	ActionQuitNoOutput
	ActionRedraw

	ActionZoomIn
	ActionZoomOut
	ActionFit
	ActionFitWidth
	ActionFitHeight
	ActionNative
	ActionZoomInFine
	ActionZoomOutFine
	ActionZoomInCoarse
	ActionZoomOutCoarse
	ActionZoom50
	ActionZoom200
	ActionToggleFitNative
	ActionCycleFitMode
	ActionResetView

	ActionPanLeftOrPrev
	ActionPanRightOrNext
	ActionPanUp
	ActionPanDown
	ActionFinePanLeft
	ActionFinePanRight
	ActionFinePanUp
	ActionFinePanDown
	ActionPanLeft
	ActionPanRight
	ActionPanHalfPageUp
	ActionPanHalfPageDown
	ActionPanHalfPageLeft
	ActionPanHalfPageRight
	ActionPanPageUp
	ActionPanPageDown
	ActionPanPageLeft
	ActionPanPageRight
	ActionPanEdgeLeft
	ActionPanEdgeRight
	ActionPanEdgeTop
	ActionPanEdgeBottom
	ActionPanCenter

	ActionNextImage
	ActionPrevImage
	ActionFirstImage
	ActionLastImage
	ActionNextImageClamp
	ActionPrevImageClamp
	ActionNextMarked
	ActionPrevMarked
	ActionJumpBack
	ActionSetAnchor
	ActionCompare
	ActionClearAnchor

	ActionRotateCW
	ActionRotateCCW
	ActionFlipH
	ActionFlipV
	ActionRotate180
	ActionResetTransform
	ActionCycleBG
	ActionToggleBorderless
	ActionCycleBGPrev
	ActionSetBGDark
	ActionSetBGLight
	ActionSetBGChecker
	ActionBorderlessOn
	ActionBorderlessOff
	ActionTogglePlay
	ActionPrevFrame
	ActionNextFrame
	ActionPlay
	ActionPause
	ActionFirstFrame
	ActionLastFrame
	ActionRestartAnimation

	ActionToggleMark
	ActionMark
	ActionUnmark
	ActionMarkAndNext
	ActionUnmarkAndNext
	ActionMarkAll
	ActionUnmarkAll
	ActionInvertMarks
	ActionReload
	ActionToggleWatch
	ActionWatchOn
	ActionWatchOff
	ActionTrash
	ActionTrashNow
	ActionCopyPath
	ActionCopyImage
	ActionCopyFilename
	ActionCopyDir
	ActionOpenExternal
	ActionOpenExternalQuit

	ActionOpenHelp
	ActionOpenInfo
	ActionOpenPicker
	ActionCloseOverlay
	ActionToggleHelp
	ActionToggleInfo
	ActionScrollDown
	ActionScrollUp
	ActionPageDown
	ActionPageUp
	ActionScrollTop
	ActionScrollBottom
	ActionHalfPageDown
	ActionHalfPageUp

	ActionHelpToggleUnbound
	ActionHelpToggleActionNames
	ActionHelpShowUnbound
	ActionHelpHideUnbound
	ActionHelpNextScope
	ActionHelpPrevScope

	ActionCopyInfo

	ActionPickerAccept
	ActionPickerCancel
	ActionPickerMoveUp
	ActionPickerMoveDown
	ActionPickerEraseChar
	ActionPickerEraseWord
	ActionPickerClearQuery
	ActionPickerCancelIfEmpty
	ActionPickerPageUp
	ActionPickerPageDown
	ActionPickerHalfPageUp
	ActionPickerHalfPageDown
	ActionPickerMoveTop
	ActionPickerMoveBottom
	ActionPickerMoveUpWrap
	ActionPickerMoveDownWrap
	ActionPickerToggleMark
	ActionPickerAcceptKeepOpen

	ActionConfirmAccept
	ActionConfirmCancel
)
