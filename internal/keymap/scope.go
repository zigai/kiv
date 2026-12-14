package keymap

type Scope string

const (
	ScopeGlobal  Scope = "global"
	ScopeViewer  Scope = "viewer"
	ScopeOverlay Scope = "overlay"
	ScopeHelp    Scope = "help"
	ScopeInfo    Scope = "info"
	ScopePicker  Scope = "picker"
	ScopeConfirm Scope = "confirm"
)

func AllScopes() []Scope {
	return []Scope{
		ScopeGlobal,
		ScopeViewer,
		ScopeOverlay,
		ScopeHelp,
		ScopeInfo,
		ScopePicker,
		ScopeConfirm,
	}
}

func ScopeTitle(s Scope) string {
	switch s {
	case ScopeGlobal:
		return "Global"
	case ScopeViewer:
		return "Viewer"
	case ScopeOverlay:
		return "Overlay"
	case ScopeHelp:
		return "Help"
	case ScopeInfo:
		return "Info"
	case ScopePicker:
		return "Picker"
	case ScopeConfirm:
		return "Confirm"
	}

	return string(s)
}

func IsTextScope(s Scope) bool {
	return s == ScopePicker
}

// ScopeChain lists the scopes consulted for s, from highest to lowest precedence.
// The picker scope only lists itself because the Matcher handles its text input
// and global fallback separately.
func ScopeChain(s Scope) []Scope {
	switch s {
	case ScopeGlobal:
		return []Scope{ScopeGlobal}
	case ScopeViewer:
		return []Scope{ScopeViewer, ScopeGlobal}
	case ScopeOverlay:
		return []Scope{ScopeOverlay, ScopeGlobal}
	case ScopeHelp:
		return []Scope{ScopeHelp, ScopeOverlay, ScopeGlobal}
	case ScopeInfo:
		return []Scope{ScopeInfo, ScopeOverlay, ScopeGlobal}
	case ScopePicker:
		return []Scope{ScopePicker}
	case ScopeConfirm:
		return []Scope{ScopeConfirm, ScopeGlobal}
	}

	return nil
}

func isKnownScope(s Scope) bool {
	return ScopeChain(s) != nil
}
