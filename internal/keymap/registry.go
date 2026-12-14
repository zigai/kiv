package keymap

import (
	"maps"
	"slices"
)

const (
	catSession    = "Session"
	catZoom       = "Zoom & Fit"
	catPan        = "Panning"
	catGallery    = "Gallery"
	catCompare    = "Compare"
	catTransform  = "Transform"
	catAppearance = "Appearance"
	catAnimation  = "Animation"
	catMarking    = "Marking"
	catFiles      = "Files & Clipboard"
	catOverlays   = "Overlays"
	catScrolling  = "Scrolling"
	catHelp       = "Help"
	catInfo       = "Info"
	catPicker     = "Picker"
	catEditing    = "Editing"
	catConfirm    = "Confirm"
)

type ActionSpec struct {
	Action      Action
	Name        string
	Category    string
	Description string
	Scopes      []Scope
	Defaults    map[Scope][]string
}

type scopedName struct {
	scope Scope
	name  string
}

var (
	registry        = buildRegistry()
	specByAction    = indexSpecsByAction(registry)
	specByScopeName = indexSpecsByScopeName(registry)
)

func Registry() []ActionSpec {
	out := make([]ActionSpec, len(registry))
	for i, spec := range registry {
		out[i] = cloneSpec(spec)
	}

	return out
}

func ScopeSpecs(scope Scope) []ActionSpec {
	var out []ActionSpec

	for _, spec := range registry {
		if slices.Contains(spec.Scopes, scope) {
			out = append(out, cloneSpec(spec))
		}
	}

	return out
}

func LookupSpec(action Action) (ActionSpec, bool) {
	idx, ok := specByAction[action]
	if !ok {
		return emptySpec(), false
	}

	return cloneSpec(registry[idx]), true
}

func LookupAction(scope Scope, name string) (ActionSpec, bool) {
	idx, ok := specByScopeName[scopedName{scope: scope, name: name}]
	if !ok {
		return emptySpec(), false
	}

	return cloneSpec(registry[idx]), true
}

func emptySpec() ActionSpec {
	return ActionSpec{
		Action:      ActionNone,
		Name:        "",
		Category:    "",
		Description: "",
		Scopes:      nil,
		Defaults:    nil,
	}
}

func cloneSpec(spec ActionSpec) ActionSpec {
	defaults := make(map[Scope][]string, len(spec.Defaults))
	for scope, keys := range spec.Defaults {
		defaults[scope] = append([]string{}, keys...)
	}

	return ActionSpec{
		Action:      spec.Action,
		Name:        spec.Name,
		Category:    spec.Category,
		Description: spec.Description,
		Scopes:      append([]Scope{}, spec.Scopes...),
		Defaults:    defaults,
	}
}

func indexSpecsByAction(specs []ActionSpec) map[Action]int {
	out := make(map[Action]int, len(specs))
	for i, spec := range specs {
		out[spec.Action] = i
	}

	return out
}

func indexSpecsByScopeName(specs []ActionSpec) map[scopedName]int {
	out := make(map[scopedName]int, len(specs))

	for i, spec := range specs {
		for _, scope := range spec.Scopes {
			out[scopedName{scope: scope, name: spec.Name}] = i
		}
	}

	return out
}

func multi(
	action Action,
	name string,
	category string,
	description string,
	scopes []Scope,
	defaults map[Scope][]string,
) ActionSpec {
	return ActionSpec{
		Action:      action,
		Name:        name,
		Category:    category,
		Description: description,
		Scopes:      scopes,
		Defaults:    maps.Clone(defaults),
	}
}

func scoped(
	scope Scope,
	action Action,
	name string,
	category string,
	description string,
	keys []string,
) ActionSpec {
	return multi(
		action, name, category, description,
		[]Scope{scope},
		map[Scope][]string{scope: keys},
	)
}

func vw(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeViewer, action, name, category, description, keys)
}

func ov(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeOverlay, action, name, category, description, keys)
}

func hp(
	action Action,
	name string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeHelp, action, name, catHelp, description, keys)
}

func pk(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopePicker, action, name, category, description, keys)
}

func cf(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeConfirm, action, name, category, description, keys)
}

func buildRegistry() []ActionSpec {
	return slices.Concat(
		sessionSpecs(),
		zoomSpecs(),
		panSpecs(),
		gallerySpecs(),
		transformSpecs(),
		animationSpecs(),
		markingSpecs(),
		fileSpecs(),
		overlaySpecs(),
		helpSpecs(),
		infoSpecs(),
		pickerSpecs(),
		confirmSpecs(),
	)
}

func sessionSpecs() []ActionSpec {
	quitScopes := []Scope{ScopeGlobal, ScopeViewer, ScopeOverlay, ScopePicker, ScopeConfirm}

	return []ActionSpec{
		multi(ActionQuit, "quit", catSession, "Exit viewer", quitScopes, map[Scope][]string{
			ScopeGlobal:  {"ctrl+c"},
			ScopeViewer:  {"q", "esc"},
			ScopeOverlay: {"q"},
		}),
		multi(
			ActionQuitNoOutput, "quit_no_output", catSession,
			"Exit without printing marked paths", quitScopes, nil,
		),
		multi(
			ActionRedraw, "redraw", catSession, "Force full screen redraw",
			[]Scope{ScopeGlobal, ScopeViewer}, nil,
		),
	}
}

func zoomSpecs() []ActionSpec {
	return []ActionSpec{
		vw(ActionZoomIn, "zoom_in", catZoom, "Zoom in", "+", "=", "z"),
		vw(ActionZoomOut, "zoom_out", catZoom, "Zoom out", "-", "_"),
		vw(ActionFit, "fit", catZoom, "Fit image to window", "0", "f"),
		vw(ActionFitWidth, "fit_width", catZoom, "Fit image width", "w"),
		vw(ActionFitHeight, "fit_height", catZoom, "Fit image height", "e"),
		vw(ActionNative, "native", catZoom, "1:1 native pixels", "1"),
		vw(ActionZoomInFine, "zoom_in_fine", catZoom, "Zoom in half-step"),
		vw(ActionZoomOutFine, "zoom_out_fine", catZoom, "Zoom out half-step"),
		vw(ActionZoomInCoarse, "zoom_in_coarse", catZoom, "Zoom in double-step"),
		vw(ActionZoomOutCoarse, "zoom_out_coarse", catZoom, "Zoom out double-step"),
		vw(ActionZoom50, "zoom_50", catZoom, "Set zoom to 50%"),
		vw(ActionZoom200, "zoom_200", catZoom, "Set zoom to 200%"),
		vw(ActionToggleFitNative, "toggle_fit_native", catZoom, "Toggle fit and 1:1 native"),
		vw(ActionCycleFitMode, "cycle_fit_mode", catZoom, "Cycle fit mode"),
		vw(ActionResetView, "reset_view", catZoom, "Reset zoom, pan, and transform"),
	}
}

func panSpecs() []ActionSpec {
	return []ActionSpec{
		vw(
			ActionPanLeftOrPrev,
			"pan_left_or_prev",
			catPan,
			"Pan left, or previous image",
			"left",
			"h",
		),
		vw(
			ActionPanRightOrNext,
			"pan_right_or_next",
			catPan,
			"Pan right, or next image",
			"right",
			"l",
		),
		vw(ActionPanUp, "pan_up", catPan, "Pan up", "up", "k"),
		vw(ActionPanDown, "pan_down", catPan, "Pan down", "down", "j"),
		vw(ActionFinePanLeft, "fine_pan_left", catPan, "Fine pan left", "H", "shift+left"),
		vw(ActionFinePanRight, "fine_pan_right", catPan, "Fine pan right", "L", "shift+right"),
		vw(ActionFinePanUp, "fine_pan_up", catPan, "Fine pan up", "K", "shift+up"),
		vw(ActionFinePanDown, "fine_pan_down", catPan, "Fine pan down", "J", "shift+down"),
		vw(ActionPanLeft, "pan_left", catPan, "Pan left only"),
		vw(ActionPanRight, "pan_right", catPan, "Pan right only"),
		vw(ActionPanHalfPageUp, "pan_half_page_up", catPan, "Pan up half canvas"),
		vw(ActionPanHalfPageDown, "pan_half_page_down", catPan, "Pan down half canvas"),
		vw(ActionPanHalfPageLeft, "pan_half_page_left", catPan, "Pan left half canvas"),
		vw(ActionPanHalfPageRight, "pan_half_page_right", catPan, "Pan right half canvas"),
		vw(ActionPanPageUp, "pan_page_up", catPan, "Pan up full canvas"),
		vw(ActionPanPageDown, "pan_page_down", catPan, "Pan down full canvas"),
		vw(ActionPanPageLeft, "pan_page_left", catPan, "Pan left full canvas"),
		vw(ActionPanPageRight, "pan_page_right", catPan, "Pan right full canvas"),
		vw(ActionPanEdgeLeft, "pan_edge_left", catPan, "Pan to left edge"),
		vw(ActionPanEdgeRight, "pan_edge_right", catPan, "Pan to right edge"),
		vw(ActionPanEdgeTop, "pan_edge_top", catPan, "Pan to top edge"),
		vw(ActionPanEdgeBottom, "pan_edge_bottom", catPan, "Pan to bottom edge"),
		vw(ActionPanCenter, "pan_center", catPan, "Center pan without changing zoom"),
	}
}

func gallerySpecs() []ActionSpec {
	viewerAndInfo := []Scope{ScopeViewer, ScopeInfo}

	return []ActionSpec{
		multi(
			ActionNextImage, "next_image", catGallery, "Next image", viewerAndInfo,
			map[Scope][]string{ScopeViewer: {"]", "n", "pgdown"}},
		),
		multi(
			ActionPrevImage, "prev_image", catGallery, "Previous image", viewerAndInfo,
			map[Scope][]string{ScopeViewer: {"[", "p", "pgup"}},
		),
		vw(ActionFirstImage, "first_image", catGallery, "First image", "g", "home"),
		vw(ActionLastImage, "last_image", catGallery, "Last image", "G", "end"),
		vw(ActionNextImageClamp, "next_image_clamp", catGallery, "Next image without wrapping"),
		vw(ActionPrevImageClamp, "prev_image_clamp", catGallery, "Previous image without wrapping"),
		vw(ActionNextMarked, "next_marked", catGallery, "Jump to next marked image"),
		vw(ActionPrevMarked, "prev_marked", catGallery, "Jump to previous marked image"),
		vw(ActionJumpBack, "jump_back", catGallery, "Jump to previously viewed image"),
		vw(ActionSetAnchor, "set_anchor", catCompare, "Set compare anchor", "m"),
		vw(ActionCompare, "compare", catCompare, "Toggle compare, keeping view", "space", "b"),
		vw(ActionClearAnchor, "clear_anchor", catCompare, "Clear compare anchor"),
	}
}

func transformSpecs() []ActionSpec {
	return []ActionSpec{
		vw(ActionRotateCW, "rotate_cw", catTransform, "Rotate 90° clockwise", "r"),
		vw(ActionRotateCCW, "rotate_ccw", catTransform, "Rotate 90° counter-clockwise", "R"),
		vw(ActionFlipH, "flip_h", catTransform, "Flip horizontally", "x"),
		vw(ActionFlipV, "flip_v", catTransform, "Flip vertically", "X"),
		vw(ActionRotate180, "rotate_180", catTransform, "Rotate 180°"),
		vw(ActionResetTransform, "reset_transform", catTransform, "Reset rotation and flips"),
		vw(ActionCycleBG, "cycle_bg", catAppearance, "Cycle background", "t"),
		vw(
			ActionToggleBorderless,
			"toggle_borderless",
			catAppearance,
			"Toggle borderless mode",
			"tab",
		),
		vw(ActionCycleBGPrev, "cycle_bg_prev", catAppearance, "Cycle background backward"),
		vw(ActionSetBGDark, "set_bg_dark", catAppearance, "Set dark background"),
		vw(ActionSetBGLight, "set_bg_light", catAppearance, "Set light background"),
		vw(ActionSetBGChecker, "set_bg_checker", catAppearance, "Set checker background"),
		vw(ActionBorderlessOn, "borderless_on", catAppearance, "Enable borderless mode"),
		vw(ActionBorderlessOff, "borderless_off", catAppearance, "Disable borderless mode"),
	}
}

func animationSpecs() []ActionSpec {
	return []ActionSpec{
		vw(ActionTogglePlay, "toggle_play", catAnimation, "Play or pause animation", "a"),
		vw(ActionPrevFrame, "prev_frame", catAnimation, "Previous animation frame", ","),
		vw(ActionNextFrame, "next_frame", catAnimation, "Next animation frame", "."),
		vw(ActionPlay, "play", catAnimation, "Play animation"),
		vw(ActionPause, "pause", catAnimation, "Pause animation"),
		vw(ActionFirstFrame, "first_frame", catAnimation, "First animation frame"),
		vw(ActionLastFrame, "last_frame", catAnimation, "Last animation frame"),
		vw(
			ActionRestartAnimation,
			"restart_animation",
			catAnimation,
			"Restart animation from frame 1",
		),
	}
}

func markingSpecs() []ActionSpec {
	return []ActionSpec{
		vw(ActionToggleMark, "toggle_mark", catMarking, "Mark or unmark image", "s", "*"),
		vw(ActionMark, "mark", catMarking, "Mark image"),
		vw(ActionUnmark, "unmark", catMarking, "Unmark image"),
		vw(ActionMarkAndNext, "mark_and_next", catMarking, "Mark image and advance"),
		vw(ActionUnmarkAndNext, "unmark_and_next", catMarking, "Unmark image and advance"),
		vw(ActionMarkAll, "mark_all", catMarking, "Mark all images in gallery"),
		vw(ActionUnmarkAll, "unmark_all", catMarking, "Clear all marks"),
		vw(ActionInvertMarks, "invert_marks", catMarking, "Invert all marks"),
	}
}

func fileSpecs() []ActionSpec {
	return []ActionSpec{
		vw(ActionReload, "reload", catFiles, "Reload image from disk", "ctrl+r"),
		vw(ActionToggleWatch, "toggle_watch", catFiles, "Toggle live file watch", "W"),
		vw(ActionWatchOn, "watch_on", catFiles, "Enable live file watch"),
		vw(ActionWatchOff, "watch_off", catFiles, "Disable live file watch"),
		vw(ActionTrash, "trash", catFiles, "Move image to trash", "d", "delete"),
		vw(ActionTrashNow, "trash_now", catFiles, "Trash image without confirming"),
		multi(
			ActionCopyPath, "copy_path", catFiles, "Copy image path",
			[]Scope{ScopeViewer, ScopeInfo},
			map[Scope][]string{ScopeViewer: {"y"}},
		),
		vw(ActionCopyImage, "copy_image", catFiles, "Copy rendered image to clipboard", "Y"),
		vw(ActionCopyFilename, "copy_filename", catFiles, "Copy file name"),
		vw(ActionCopyDir, "copy_dir", catFiles, "Copy parent directory path"),
		vw(ActionOpenExternal, "open_external", catFiles, "Open in external viewer", "o"),
		vw(
			ActionOpenExternalQuit,
			"open_external_quit",
			catFiles,
			"Open in external viewer and quit",
			"O",
		),
	}
}

func overlaySpecs() []ActionSpec {
	return []ActionSpec{
		multi(
			ActionOpenHelp, "open_help", catOverlays, "Open help overlay",
			[]Scope{ScopeViewer, ScopePicker},
			map[Scope][]string{ScopeViewer: {"?"}},
		),
		vw(ActionOpenInfo, "open_info", catOverlays, "Open image info & EXIF", "i"),
		multi(
			ActionOpenPicker, "open_picker", catOverlays, "Open fuzzy jump picker",
			[]Scope{ScopeViewer, ScopeOverlay},
			map[Scope][]string{ScopeViewer: {"/"}, ScopeOverlay: {"/"}},
		),
		ov(ActionCloseOverlay, "close_overlay", catOverlays, "Close active overlay", "esc"),
		ov(ActionToggleHelp, "toggle_help", catOverlays, "Toggle help overlay", "?"),
		ov(ActionToggleInfo, "toggle_info", catOverlays, "Toggle info overlay", "i"),
		ov(ActionScrollDown, "scroll_down", catScrolling, "Scroll down one line", "down", "j"),
		ov(ActionScrollUp, "scroll_up", catScrolling, "Scroll up one line", "up", "k"),
		ov(ActionPageDown, "page_down", catScrolling, "Scroll down one page", "pgdown"),
		ov(ActionPageUp, "page_up", catScrolling, "Scroll up one page", "pgup"),
		ov(ActionScrollTop, "scroll_top", catScrolling, "Scroll to top", "g", "home"),
		ov(ActionScrollBottom, "scroll_bottom", catScrolling, "Scroll to bottom", "G", "end"),
		ov(ActionHalfPageDown, "half_page_down", catScrolling, "Scroll down half page"),
		ov(ActionHalfPageUp, "half_page_up", catScrolling, "Scroll up half page"),
	}
}

func helpSpecs() []ActionSpec {
	return []ActionSpec{
		hp(ActionHelpToggleUnbound, "toggle_unbound", "Show or hide unbound actions", "u"),
		hp(
			ActionHelpToggleActionNames,
			"toggle_action_names",
			"Show or hide config action names",
			"a",
		),
		hp(ActionHelpShowUnbound, "show_unbound", "Show unbound actions"),
		hp(ActionHelpHideUnbound, "hide_unbound", "Hide unbound actions"),
		hp(ActionHelpNextScope, "next_scope", "Jump to next scope section"),
		hp(ActionHelpPrevScope, "prev_scope", "Jump to previous scope section"),
	}
}

func infoSpecs() []ActionSpec {
	return []ActionSpec{
		scoped(
			ScopeInfo,
			ActionCopyInfo,
			"copy_info",
			catInfo,
			"Copy image info & EXIF summary",
			nil,
		),
	}
}

func pickerSpecs() []ActionSpec {
	return []ActionSpec{
		pk(ActionPickerAccept, "accept", catPicker, "Jump to selected match", "enter"),
		pk(ActionPickerCancel, "cancel", catPicker, "Close picker", "esc"),
		pk(ActionPickerMoveUp, "move_up", catPicker, "Move selection up", "up", "ctrl+p"),
		pk(ActionPickerMoveDown, "move_down", catPicker, "Move selection down", "down", "ctrl+n"),
		pk(
			ActionPickerEraseChar,
			"erase_char",
			catEditing,
			"Delete character before cursor",
			"backspace",
		),
		pk(ActionPickerEraseWord, "erase_word", catEditing, "Delete word before cursor", "ctrl+w"),
		pk(ActionPickerClearQuery, "clear_query", catEditing, "Clear filter query", "ctrl+u"),
		pk(
			ActionPickerCancelIfEmpty,
			"cancel_if_empty",
			catPicker,
			"Close picker if query is empty",
			"ctrl+d",
		),
		pk(ActionPickerPageUp, "page_up", catPicker, "Move selection up one page"),
		pk(ActionPickerPageDown, "page_down", catPicker, "Move selection down one page"),
		pk(ActionPickerHalfPageUp, "half_page_up", catPicker, "Move selection up half page"),
		pk(ActionPickerHalfPageDown, "half_page_down", catPicker, "Move selection down half page"),
		pk(ActionPickerMoveTop, "move_top", catPicker, "Jump to first match"),
		pk(ActionPickerMoveBottom, "move_bottom", catPicker, "Jump to last match"),
		pk(ActionPickerMoveUpWrap, "move_up_wrap", catPicker, "Move selection up, wrapping"),
		pk(ActionPickerMoveDownWrap, "move_down_wrap", catPicker, "Move selection down, wrapping"),
		pk(ActionPickerToggleMark, "toggle_mark", catPicker, "Mark or unmark highlighted match"),
		pk(
			ActionPickerAcceptKeepOpen,
			"accept_keep_open",
			catPicker,
			"Jump to match, keeping picker open",
		),
	}
}

func confirmSpecs() []ActionSpec {
	return []ActionSpec{
		cf(ActionConfirmAccept, "confirm", catConfirm, "Confirm pending action", "y", "Y"),
		cf(ActionConfirmCancel, "cancel", catConfirm, "Cancel pending action", "n", "N", "esc"),
	}
}
