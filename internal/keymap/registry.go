package keymap

import (
	"maps"
	"slices"
)

const (
	categorySession    = "Session"
	categoryZoom       = "Zoom & Fit"
	categoryPan        = "Panning"
	categoryGallery    = "Gallery"
	categoryCompare    = "Compare"
	categoryTransform  = "Transform"
	categoryAppearance = "Appearance"
	categoryAnimation  = "Animation"
	categoryMarking    = "Marking"
	categoryFiles      = "Files & Clipboard"
	categoryOverlays   = "Overlays"
	categoryScrolling  = "Scrolling"
	categoryHelp       = "Help"
	categoryInfo       = "Info"
	categoryPicker     = "Picker"
	categoryEditing    = "Editing"
	categoryConfirm    = "Confirm"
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

func LookupSpecByName(scope Scope, name string) (ActionSpec, bool) {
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

func viewerSpec(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeViewer, action, name, category, description, keys)
}

func overlaySpec(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeOverlay, action, name, category, description, keys)
}

func helpSpec(
	action Action,
	name string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopeHelp, action, name, categoryHelp, description, keys)
}

func pickerSpec(
	action Action,
	name string,
	category string,
	description string,
	keys ...string,
) ActionSpec {
	return scoped(ScopePicker, action, name, category, description, keys)
}

func confirmSpec(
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
		multi(ActionQuit, "quit", categorySession, "Exit viewer", quitScopes, map[Scope][]string{
			ScopeGlobal:  {"ctrl+c"},
			ScopeViewer:  {"q", "esc"},
			ScopeOverlay: {"q"},
		}),
		multi(
			ActionQuitNoOutput, "quit_no_output", categorySession,
			"Exit without printing marked paths", quitScopes, nil,
		),
		multi(
			ActionRedraw, "redraw", categorySession, "Force full screen redraw",
			[]Scope{ScopeGlobal, ScopeViewer}, nil,
		),
	}
}

func zoomSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(ActionZoomIn, "zoom_in", categoryZoom, "Zoom in", "+", "=", "z"),
		viewerSpec(ActionZoomOut, "zoom_out", categoryZoom, "Zoom out", "-", "_"),
		viewerSpec(ActionFit, "fit", categoryZoom, "Fit image to window", "0", "f"),
		viewerSpec(ActionFitWidth, "fit_width", categoryZoom, "Fit image width", "w"),
		viewerSpec(ActionFitHeight, "fit_height", categoryZoom, "Fit image height", "e"),
		viewerSpec(ActionNative, "native", categoryZoom, "1:1 native pixels", "1"),
		viewerSpec(ActionZoomInFine, "zoom_in_fine", categoryZoom, "Zoom in half-step"),
		viewerSpec(ActionZoomOutFine, "zoom_out_fine", categoryZoom, "Zoom out half-step"),
		viewerSpec(ActionZoomInCoarse, "zoom_in_coarse", categoryZoom, "Zoom in double-step"),
		viewerSpec(ActionZoomOutCoarse, "zoom_out_coarse", categoryZoom, "Zoom out double-step"),
		viewerSpec(ActionZoom50, "zoom_50", categoryZoom, "Set zoom to 50%"),
		viewerSpec(ActionZoom200, "zoom_200", categoryZoom, "Set zoom to 200%"),
		viewerSpec(
			ActionToggleFitNative,
			"toggle_fit_native",
			categoryZoom,
			"Toggle fit and 1:1 native",
		),
		viewerSpec(ActionCycleFitMode, "cycle_fit_mode", categoryZoom, "Cycle fit mode"),
		viewerSpec(ActionResetView, "reset_view", categoryZoom, "Reset zoom, pan, and transform"),
	}
}

func panSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(
			ActionPanLeftOrPrev,
			"pan_left_or_prev",
			categoryPan,
			"Pan left, or previous image",
			"left",
			"h",
		),
		viewerSpec(
			ActionPanRightOrNext,
			"pan_right_or_next",
			categoryPan,
			"Pan right, or next image",
			"right",
			"l",
		),
		viewerSpec(ActionPanUp, "pan_up", categoryPan, "Pan up", "up", "k"),
		viewerSpec(ActionPanDown, "pan_down", categoryPan, "Pan down", "down", "j"),
		viewerSpec(
			ActionFinePanLeft,
			"fine_pan_left",
			categoryPan,
			"Fine pan left",
			"H",
			"shift+left",
		),
		viewerSpec(
			ActionFinePanRight,
			"fine_pan_right",
			categoryPan,
			"Fine pan right",
			"L",
			"shift+right",
		),
		viewerSpec(ActionFinePanUp, "fine_pan_up", categoryPan, "Fine pan up", "K", "shift+up"),
		viewerSpec(
			ActionFinePanDown,
			"fine_pan_down",
			categoryPan,
			"Fine pan down",
			"J",
			"shift+down",
		),
		viewerSpec(ActionPanLeft, "pan_left", categoryPan, "Pan left only"),
		viewerSpec(ActionPanRight, "pan_right", categoryPan, "Pan right only"),
		viewerSpec(ActionPanHalfPageUp, "pan_half_page_up", categoryPan, "Pan up half canvas"),
		viewerSpec(
			ActionPanHalfPageDown,
			"pan_half_page_down",
			categoryPan,
			"Pan down half canvas",
		),
		viewerSpec(
			ActionPanHalfPageLeft,
			"pan_half_page_left",
			categoryPan,
			"Pan left half canvas",
		),
		viewerSpec(
			ActionPanHalfPageRight,
			"pan_half_page_right",
			categoryPan,
			"Pan right half canvas",
		),
		viewerSpec(ActionPanPageUp, "pan_page_up", categoryPan, "Pan up full canvas"),
		viewerSpec(ActionPanPageDown, "pan_page_down", categoryPan, "Pan down full canvas"),
		viewerSpec(ActionPanPageLeft, "pan_page_left", categoryPan, "Pan left full canvas"),
		viewerSpec(ActionPanPageRight, "pan_page_right", categoryPan, "Pan right full canvas"),
		viewerSpec(ActionPanEdgeLeft, "pan_edge_left", categoryPan, "Pan to left edge"),
		viewerSpec(ActionPanEdgeRight, "pan_edge_right", categoryPan, "Pan to right edge"),
		viewerSpec(ActionPanEdgeTop, "pan_edge_top", categoryPan, "Pan to top edge"),
		viewerSpec(ActionPanEdgeBottom, "pan_edge_bottom", categoryPan, "Pan to bottom edge"),
		viewerSpec(ActionPanCenter, "pan_center", categoryPan, "Center pan without changing zoom"),
	}
}

func gallerySpecs() []ActionSpec {
	viewerAndInfo := []Scope{ScopeViewer, ScopeInfo}

	return []ActionSpec{
		multi(
			ActionNextImage, "next_image", categoryGallery, "Next image", viewerAndInfo,
			map[Scope][]string{ScopeViewer: {"]", "n", "pgdown"}},
		),
		multi(
			ActionPrevImage, "prev_image", categoryGallery, "Previous image", viewerAndInfo,
			map[Scope][]string{ScopeViewer: {"[", "p", "pgup"}},
		),
		viewerSpec(ActionFirstImage, "first_image", categoryGallery, "First image", "g", "home"),
		viewerSpec(ActionLastImage, "last_image", categoryGallery, "Last image", "G", "end"),
		viewerSpec(
			ActionNextImageClamp,
			"next_image_clamp",
			categoryGallery,
			"Next image without wrapping",
		),
		viewerSpec(
			ActionPrevImageClamp,
			"prev_image_clamp",
			categoryGallery,
			"Previous image without wrapping",
		),
		viewerSpec(ActionNextMarked, "next_marked", categoryGallery, "Jump to next marked image"),
		viewerSpec(
			ActionPrevMarked,
			"prev_marked",
			categoryGallery,
			"Jump to previous marked image",
		),
		viewerSpec(ActionJumpBack, "jump_back", categoryGallery, "Jump to previously viewed image"),
		viewerSpec(ActionSetAnchor, "set_anchor", categoryCompare, "Set compare anchor", "m"),
		viewerSpec(
			ActionCompare,
			"compare",
			categoryCompare,
			"Toggle compare, keeping view",
			"space",
			"b",
		),
		viewerSpec(ActionClearAnchor, "clear_anchor", categoryCompare, "Clear compare anchor"),
	}
}

func transformSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(ActionRotateCW, "rotate_cw", categoryTransform, "Rotate 90° clockwise", "r"),
		viewerSpec(
			ActionRotateCCW,
			"rotate_ccw",
			categoryTransform,
			"Rotate 90° counter-clockwise",
			"R",
		),
		viewerSpec(ActionFlipH, "flip_h", categoryTransform, "Flip horizontally", "x"),
		viewerSpec(ActionFlipV, "flip_v", categoryTransform, "Flip vertically", "X"),
		viewerSpec(ActionRotate180, "rotate_180", categoryTransform, "Rotate 180°"),
		viewerSpec(
			ActionResetTransform,
			"reset_transform",
			categoryTransform,
			"Reset rotation and flips",
		),
		viewerSpec(ActionCycleBG, "cycle_bg", categoryAppearance, "Cycle background", "t"),
		viewerSpec(
			ActionToggleBorderless,
			"toggle_borderless",
			categoryAppearance,
			"Toggle borderless mode",
			"tab",
		),
		viewerSpec(
			ActionCycleBGPrev,
			"cycle_bg_prev",
			categoryAppearance,
			"Cycle background backward",
		),
		viewerSpec(ActionSetBGDark, "set_bg_dark", categoryAppearance, "Set dark background"),
		viewerSpec(ActionSetBGLight, "set_bg_light", categoryAppearance, "Set light background"),
		viewerSpec(
			ActionSetBGChecker,
			"set_bg_checker",
			categoryAppearance,
			"Set checker background",
		),
		viewerSpec(
			ActionBorderlessOn,
			"borderless_on",
			categoryAppearance,
			"Enable borderless mode",
		),
		viewerSpec(
			ActionBorderlessOff,
			"borderless_off",
			categoryAppearance,
			"Disable borderless mode",
		),
	}
}

func animationSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(
			ActionTogglePlay,
			"toggle_play",
			categoryAnimation,
			"Play or pause animation",
			"a",
		),
		viewerSpec(
			ActionPrevFrame,
			"prev_frame",
			categoryAnimation,
			"Previous animation frame",
			",",
		),
		viewerSpec(ActionNextFrame, "next_frame", categoryAnimation, "Next animation frame", "."),
		viewerSpec(ActionPlay, "play", categoryAnimation, "Play animation"),
		viewerSpec(ActionPause, "pause", categoryAnimation, "Pause animation"),
		viewerSpec(ActionFirstFrame, "first_frame", categoryAnimation, "First animation frame"),
		viewerSpec(ActionLastFrame, "last_frame", categoryAnimation, "Last animation frame"),
		viewerSpec(
			ActionRestartAnimation,
			"restart_animation",
			categoryAnimation,
			"Restart animation from frame 1",
		),
	}
}

func markingSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(
			ActionToggleMark,
			"toggle_mark",
			categoryMarking,
			"Mark or unmark image",
			"s",
			"*",
		),
		viewerSpec(ActionMark, "mark", categoryMarking, "Mark image"),
		viewerSpec(ActionUnmark, "unmark", categoryMarking, "Unmark image"),
		viewerSpec(ActionMarkAndNext, "mark_and_next", categoryMarking, "Mark image and advance"),
		viewerSpec(
			ActionUnmarkAndNext,
			"unmark_and_next",
			categoryMarking,
			"Unmark image and advance",
		),
		viewerSpec(ActionMarkAll, "mark_all", categoryMarking, "Mark all images in gallery"),
		viewerSpec(ActionUnmarkAll, "unmark_all", categoryMarking, "Clear all marks"),
		viewerSpec(ActionInvertMarks, "invert_marks", categoryMarking, "Invert all marks"),
	}
}

func fileSpecs() []ActionSpec {
	return []ActionSpec{
		viewerSpec(ActionReload, "reload", categoryFiles, "Reload image from disk", "ctrl+r"),
		viewerSpec(ActionToggleWatch, "toggle_watch", categoryFiles, "Toggle live file watch", "W"),
		viewerSpec(ActionWatchOn, "watch_on", categoryFiles, "Enable live file watch"),
		viewerSpec(ActionWatchOff, "watch_off", categoryFiles, "Disable live file watch"),
		viewerSpec(ActionTrash, "trash", categoryFiles, "Move image to trash", "d", "delete"),
		viewerSpec(ActionTrashNow, "trash_now", categoryFiles, "Trash image without confirming"),
		multi(
			ActionCopyPath, "copy_path", categoryFiles, "Copy image path",
			[]Scope{ScopeViewer, ScopeInfo},
			map[Scope][]string{ScopeViewer: {"y"}},
		),
		viewerSpec(
			ActionCopyImage,
			"copy_image",
			categoryFiles,
			"Copy rendered image to clipboard",
			"Y",
		),
		viewerSpec(ActionCopyFilename, "copy_filename", categoryFiles, "Copy file name"),
		viewerSpec(ActionCopyDir, "copy_dir", categoryFiles, "Copy parent directory path"),
		viewerSpec(
			ActionOpenExternal,
			"open_external",
			categoryFiles,
			"Open in external viewer",
			"o",
		),
		viewerSpec(
			ActionOpenExternalQuit,
			"open_external_quit",
			categoryFiles,
			"Open in external viewer and quit",
			"O",
		),
	}
}

func overlaySpecs() []ActionSpec {
	return []ActionSpec{
		multi(
			ActionOpenHelp, "open_help", categoryOverlays, "Open help overlay",
			[]Scope{ScopeViewer, ScopePicker},
			map[Scope][]string{ScopeViewer: {"?"}},
		),
		viewerSpec(ActionOpenInfo, "open_info", categoryOverlays, "Open image info & EXIF", "i"),
		multi(
			ActionOpenPicker, "open_picker", categoryOverlays, "Open fuzzy jump picker",
			[]Scope{ScopeViewer, ScopeOverlay},
			map[Scope][]string{ScopeViewer: {"/"}, ScopeOverlay: {"/"}},
		),
		overlaySpec(
			ActionCloseOverlay,
			"close_overlay",
			categoryOverlays,
			"Close active overlay",
			"esc",
		),
		overlaySpec(ActionToggleHelp, "toggle_help", categoryOverlays, "Toggle help overlay", "?"),
		overlaySpec(ActionToggleInfo, "toggle_info", categoryOverlays, "Toggle info overlay", "i"),
		overlaySpec(
			ActionScrollDown,
			"scroll_down",
			categoryScrolling,
			"Scroll down one line",
			"down",
			"j",
		),
		overlaySpec(
			ActionScrollUp,
			"scroll_up",
			categoryScrolling,
			"Scroll up one line",
			"up",
			"k",
		),
		overlaySpec(
			ActionPageDown,
			"page_down",
			categoryScrolling,
			"Scroll down one page",
			"pgdown",
		),
		overlaySpec(ActionPageUp, "page_up", categoryScrolling, "Scroll up one page", "pgup"),
		overlaySpec(ActionScrollTop, "scroll_top", categoryScrolling, "Scroll to top", "g", "home"),
		overlaySpec(
			ActionScrollBottom,
			"scroll_bottom",
			categoryScrolling,
			"Scroll to bottom",
			"G",
			"end",
		),
		overlaySpec(
			ActionHalfPageDown,
			"half_page_down",
			categoryScrolling,
			"Scroll down half page",
		),
		overlaySpec(ActionHalfPageUp, "half_page_up", categoryScrolling, "Scroll up half page"),
	}
}

func helpSpecs() []ActionSpec {
	return []ActionSpec{
		helpSpec(ActionHelpToggleUnbound, "toggle_unbound", "Show or hide unbound actions", "u"),
		helpSpec(
			ActionHelpToggleActionNames,
			"toggle_action_names",
			"Show or hide config action names",
			"a",
		),
		helpSpec(ActionHelpShowUnbound, "show_unbound", "Show unbound actions"),
		helpSpec(ActionHelpHideUnbound, "hide_unbound", "Hide unbound actions"),
		helpSpec(ActionHelpNextScope, "next_scope", "Jump to next scope section"),
		helpSpec(ActionHelpPrevScope, "prev_scope", "Jump to previous scope section"),
	}
}

func infoSpecs() []ActionSpec {
	return []ActionSpec{
		scoped(
			ScopeInfo,
			ActionCopyInfo,
			"copy_info",
			categoryInfo,
			"Copy image info & EXIF summary",
			nil,
		),
	}
}

func pickerSpecs() []ActionSpec {
	return []ActionSpec{
		pickerSpec(ActionPickerAccept, "accept", categoryPicker, "Jump to selected match", "enter"),
		pickerSpec(ActionPickerCancel, "cancel", categoryPicker, "Close picker", "esc"),
		pickerSpec(
			ActionPickerMoveUp,
			"move_up",
			categoryPicker,
			"Move selection up",
			"up",
			"ctrl+p",
		),
		pickerSpec(
			ActionPickerMoveDown,
			"move_down",
			categoryPicker,
			"Move selection down",
			"down",
			"ctrl+n",
		),
		pickerSpec(
			ActionPickerEraseChar,
			"erase_char",
			categoryEditing,
			"Delete character before cursor",
			"backspace",
		),
		pickerSpec(
			ActionPickerEraseWord,
			"erase_word",
			categoryEditing,
			"Delete word before cursor",
			"ctrl+w",
		),
		pickerSpec(
			ActionPickerClearQuery,
			"clear_query",
			categoryEditing,
			"Clear filter query",
			"ctrl+u",
		),
		pickerSpec(
			ActionPickerCancelIfEmpty,
			"cancel_if_empty",
			categoryPicker,
			"Close picker if query is empty",
			"ctrl+d",
		),
		pickerSpec(ActionPickerPageUp, "page_up", categoryPicker, "Move selection up one page"),
		pickerSpec(
			ActionPickerPageDown,
			"page_down",
			categoryPicker,
			"Move selection down one page",
		),
		pickerSpec(
			ActionPickerHalfPageUp,
			"half_page_up",
			categoryPicker,
			"Move selection up half page",
		),
		pickerSpec(
			ActionPickerHalfPageDown,
			"half_page_down",
			categoryPicker,
			"Move selection down half page",
		),
		pickerSpec(ActionPickerMoveTop, "move_top", categoryPicker, "Jump to first match"),
		pickerSpec(ActionPickerMoveBottom, "move_bottom", categoryPicker, "Jump to last match"),
		pickerSpec(
			ActionPickerMoveUpWrap,
			"move_up_wrap",
			categoryPicker,
			"Move selection up, wrapping",
		),
		pickerSpec(
			ActionPickerMoveDownWrap,
			"move_down_wrap",
			categoryPicker,
			"Move selection down, wrapping",
		),
		pickerSpec(
			ActionPickerToggleMark,
			"toggle_mark",
			categoryPicker,
			"Mark or unmark highlighted match",
		),
		pickerSpec(
			ActionPickerAcceptKeepOpen,
			"accept_keep_open",
			categoryPicker,
			"Jump to match, keeping picker open",
		),
	}
}

func confirmSpecs() []ActionSpec {
	return []ActionSpec{
		confirmSpec(
			ActionConfirmAccept,
			"confirm",
			categoryConfirm,
			"Confirm pending action",
			"y",
			"Y",
		),
		confirmSpec(
			ActionConfirmCancel,
			"cancel",
			categoryConfirm,
			"Cancel pending action",
			"n",
			"N",
			"esc",
		),
	}
}
