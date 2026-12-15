package keymap

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func keyText(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keyCode(code rune, mod tea.KeyMod) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code, Mod: mod}
}

func overridden(overrides map[Scope]map[string][]string) map[Scope]map[string][]string {
	raw := DefaultBindings()

	for scope, actions := range overrides {
		maps.Copy(raw[scope], actions)
	}

	return raw
}

func compileOverrides(t *testing.T, overrides map[Scope]map[string][]string) *Keymap {
	t.Helper()

	km, errs := Compile(overridden(overrides))
	if len(errs) > 0 {
		t.Fatalf("Compile returned errors: %v", errs)
	}

	return km
}

func compileErrors(t *testing.T, raw map[Scope]map[string][]string) []ValidationError {
	t.Helper()

	km, errs := Compile(raw)
	if len(errs) == 0 {
		t.Fatalf("Compile succeeded, want errors")
	}

	if km != nil {
		t.Fatalf("Compile returned a keymap alongside errors")
	}

	return errs
}

func TestDefaultCompilesAndRegistryIsComplete(t *testing.T) {
	t.Parallel()

	_, errs := Compile(DefaultBindings())
	if len(errs) > 0 {
		t.Fatalf("default bindings invalid: %v", errs)
	}

	for action := ActionNone + 1; action <= ActionConfirmCancel; action++ {
		if _, ok := LookupSpec(action); !ok {
			t.Errorf("action %d missing from registry", action)
		}
	}

	if got, want := len(Registry()), int(ActionConfirmCancel); got != want {
		t.Errorf("registry has %d specs, want %d", got, want)
	}
}

func TestRegistryIsConsistent(t *testing.T) {
	t.Parallel()

	seen := map[scopedName]bool{}

	for _, spec := range Registry() {
		if len(spec.Scopes) == 0 || spec.Name == "" || spec.Category == "" ||
			spec.Description == "" {
			t.Errorf("incomplete spec %+v", spec)
		}

		for _, scope := range spec.Scopes {
			key := scopedName{scope: scope, name: spec.Name}
			if seen[key] {
				t.Errorf("duplicate name %q in scope %q", spec.Name, scope)
			}

			seen[key] = true
		}

		for scope := range spec.Defaults {
			if !slices.Contains(spec.Scopes, scope) {
				t.Errorf("%s has defaults for scope %q it is not valid in", spec.Name, scope)
			}
		}
	}
}

func TestDefaultBindingsListEveryActionInScope(t *testing.T) {
	t.Parallel()

	defaults := DefaultBindings()

	for _, scope := range AllScopes() {
		for _, spec := range ScopeSpecs(scope) {
			keys, ok := defaults[scope][spec.Name]
			if !ok || keys == nil {
				t.Errorf("%s.%s missing or nil in DefaultBindings", scope, spec.Name)
			}
		}
	}

	defaults[ScopeViewer]["zoom_in"][0] = "changed"

	if got := DefaultBindings()[ScopeViewer]["zoom_in"][0]; got != "+" {
		t.Errorf("DefaultBindings shares state across calls, got %q", got)
	}
}

func TestLookupSpecByName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		scope Scope
		name  string
		want  Action
		found bool
	}{
		{ScopePicker, "page_up", ActionPickerPageUp, true},
		{ScopeOverlay, "page_up", ActionPageUp, true},
		{ScopeViewer, "page_up", ActionNone, false},
		{ScopeConfirm, "cancel", ActionConfirmCancel, true},
		{ScopePicker, "cancel", ActionPickerCancel, true},
		{ScopeViewer, "nope", ActionNone, false},
	}

	for _, tt := range tests {
		spec, ok := LookupSpecByName(tt.scope, tt.name)
		if ok != tt.found || spec.Action != tt.want {
			t.Errorf("LookupSpecByName(%s, %q) = %v, %v; want %v, %v",
				tt.scope, tt.name, spec.Action, ok, tt.want, tt.found)
		}
	}
}

func TestScopeChain(t *testing.T) {
	t.Parallel()

	tests := map[Scope][]Scope{
		ScopeViewer:  {ScopeViewer, ScopeGlobal},
		ScopeHelp:    {ScopeHelp, ScopeOverlay, ScopeGlobal},
		ScopeInfo:    {ScopeInfo, ScopeOverlay, ScopeGlobal},
		ScopeOverlay: {ScopeOverlay, ScopeGlobal},
		ScopeConfirm: {ScopeConfirm, ScopeGlobal},
		ScopePicker:  {ScopePicker},
		ScopeGlobal:  {ScopeGlobal},
	}

	for scope, want := range tests {
		if got := ScopeChain(scope); !slices.Equal(got, want) {
			t.Errorf("ScopeChain(%s) = %v, want %v", scope, got, want)
		}
	}

	if !IsTextScope(ScopePicker) || IsTextScope(ScopeViewer) {
		t.Errorf("only the picker scope should be a text scope")
	}
}

func TestParseKey(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"a":                  "a",
		"A":                  "A",
		"?":                  "?",
		"[":                  "[",
		"/":                  "/",
		"+":                  "+",
		"é":                  "é",
		"ctrl+c":             "ctrl+c",
		"Ctrl+C":             "ctrl+c",
		"control+r":          "ctrl+r",
		"ctrl++":             "ctrl++",
		"ctrl+alt++":         "ctrl+alt++",
		"alt+ctrl+x":         "ctrl+alt+x",
		"super+shift+meta+a": "shift+meta+super+a",
		"cmd+k":              "super+k",
		"opt+k":              "alt+k",
		"win+k":              "super+k",
		"ctrl+shift+r":       "ctrl+shift+r",
		"shift+ctrl+R":       "ctrl+shift+r",
		"shift+h":            "H",
		"shift+H":            "H",
		"alt+H":              "alt+h",
		"shift+1":            "shift+1",
		"shift+left":         "shift+left",
		"SHIFT+Left":         "shift+left",
		"escape":             "esc",
		"Esc":                "esc",
		"return":             "enter",
		"spc":                "space",
		"ctrl+spc":           "ctrl+space",
		"bs":                 "backspace",
		"del":                "delete",
		"pageup":             "pgup",
		"page_up":            "pgup",
		"PageDown":           "pgdown",
		"page_down":          "pgdown",
		"plus":               "+",
		"ctrl+plus":          "ctrl++",
		"tab":                "tab",
		"home":               "home",
		"f1":                 "f1",
		"F12":                "f12",
		"alt+f63":            "alt+f63",
	}

	for in, want := range tests {
		got, err := ParseKey(in)
		if err != nil || got != want {
			t.Errorf("ParseKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestParseKeyMatchesBubbleTeaStrings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw string
		msg tea.KeyPressMsg
	}{
		{"shift+h", tea.KeyPressMsg{Code: 'h', ShiftedCode: 'H', Mod: tea.ModShift, Text: "H"}},
		{"ctrl+c", keyCode('c', tea.ModCtrl)},
		{"ctrl+alt+x", keyCode('x', tea.ModCtrl|tea.ModAlt)},
		{"shift+left", keyCode(tea.KeyLeft, tea.ModShift)},
		{"space", keyText(' ')},
		{"pgdown", keyCode(tea.KeyPgDown, 0)},
		{"esc", keyCode(tea.KeyEscape, 0)},
		{"f5", keyCode(tea.KeyF5, 0)},
		{"?", keyText('?')},
	}

	for _, tt := range tests {
		got, err := ParseKey(tt.raw)
		if err != nil || got != tt.msg.String() {
			t.Errorf("ParseKey(%q) = %q, %v; Bubble Tea says %q", tt.raw, got, err, tt.msg.String())
		}
	}
}

func TestParseKeyRejectsInvalidSyntax(t *testing.T) {
	t.Parallel()

	tests := []string{
		"foobar",
		"arrow_up",
		"ctrl+",
		"ctrl+ctrl+a",
		"ctrl+Control+a",
		"hyperx+a",
		"ctrl+foobar",
		"ctrl+shift",
		"f0",
		"f64",
		"f01",
		"a+b",
		"++",
		"\x01",
		"\u200b",
	}

	for _, in := range tests {
		if _, err := ParseKey(in); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ParseKey(%q) error = %v, want ErrInvalidKey", in, err)
		}
	}

	if _, err := ParseKey(""); !errors.Is(err, ErrBlankBinding) {
		t.Errorf("ParseKey(\"\") error = %v, want ErrBlankBinding", err)
	}
}

func TestParseSequence(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"g":                  "g",
		"g g":                "g g",
		"  ctrl+X   Shift+A": "ctrl+x A",
		"ctrl+k\tctrl+c":     "ctrl+k ctrl+c",
		"g +":                "g +",
	}

	for in, want := range tests {
		seq, err := ParseSequence(in)
		if err != nil || seq.String() != want {
			t.Errorf("ParseSequence(%q) = %q, %v; want %q", in, seq, err, want)
		}
	}

	for _, blank := range []string{"", "   ", "\t\n"} {
		if _, err := ParseSequence(blank); !errors.Is(err, ErrBlankBinding) {
			t.Errorf("ParseSequence(%q) error = %v, want ErrBlankBinding", blank, err)
		}
	}

	if _, err := ParseSequence("g foobar"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("ParseSequence with bad token error = %v, want ErrInvalidKey", err)
	}
}

func TestCompileRejectsUnknownScope(t *testing.T) {
	t.Parallel()

	raw := DefaultBindings()
	raw["sidebar"] = map[string][]string{"quit": {"q"}}

	errs := compileErrors(t, raw)
	if len(errs) != 1 || !errors.Is(errs[0], ErrUnknownScope) || errs[0].Scope != "sidebar" {
		t.Errorf("errors = %v, want one ErrUnknownScope for sidebar", errs)
	}
}

func TestCompileSuggestsSimilarActionNames(t *testing.T) {
	t.Parallel()

	raw := overridden(nil)
	raw[ScopeViewer]["zoom_inn"] = []string{"Z"}
	raw[ScopeViewer]["banana_split"] = []string{"B"}

	errs := compileErrors(t, raw)
	if len(errs) != 2 {
		t.Fatalf("errors = %v, want 2", errs)
	}

	for _, err := range errs {
		if !errors.Is(err, ErrUnknownAction) || err.Scope != ScopeViewer {
			t.Errorf("unexpected error %v", err)
		}
	}

	if got := errs[0].Error(); errs[0].Action != "banana_split" ||
		strings.Contains(got, "did you mean") {
		t.Errorf("dissimilar name should not get a suggestion: %q", got)
	}

	if got := errs[1].Error(); !strings.Contains(got, `did you mean "zoom_in"?`) {
		t.Errorf("missing suggestion in %q", got)
	}
}

func TestCompileRejectsDuplicateBindingInScope(t *testing.T) {
	t.Parallel()

	errs := compileErrors(t, overridden(map[Scope]map[string][]string{
		ScopeViewer: {"zoom_out": {"-", "z"}},
	}))

	if len(errs) != 1 || !errors.Is(errs[0], ErrDuplicateBinding) {
		t.Fatalf("errors = %v, want one ErrDuplicateBinding", errs)
	}

	msg := errs[0].Error()
	for _, want := range []string{"zoom_in", "zoom_out", "set zoom_out = [] to unbind"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}

	same := compileErrors(t, overridden(map[Scope]map[string][]string{
		ScopeViewer: {"zoom_in": {"+", "shift+="}, "zoom_out": {"-", "_"}, "fit": {"0", "+"}},
	}))
	if len(same) != 1 || !errors.Is(same[0], ErrDuplicateBinding) {
		t.Errorf("errors = %v, want duplicate for reused '+'", same)
	}
}

func TestCompileRejectsPrefixConflicts(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string][]string{
		"longer after shorter": {"native": {"g"}, "first_image": {"g g"}},
		"shorter after longer": {"first_image": {"g g"}, "last_image": {"g"}},
		"same action":          {"first_image": {"g", "g g"}},
	}

	for name, viewer := range tests {
		errs := compileErrors(t, overridden(map[Scope]map[string][]string{ScopeViewer: viewer}))
		if !slices.ContainsFunc(
			errs,
			func(e ValidationError) bool { return errors.Is(e, ErrPrefixConflict) },
		) {
			t.Errorf("%s: errors = %v, want ErrPrefixConflict", name, errs)
		}
	}
}

func TestCompileAllowsSameKeyInDifferentScopes(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal:  {"redraw": {"x"}},
		ScopeViewer:  {"flip_h": {"x"}},
		ScopePicker:  {"move_top": {"x x"}},
		ScopeConfirm: {"confirm": {"x"}},
	})

	if got := km.FirstBinding(ScopeViewer, ActionFlipH); got != "x" {
		t.Errorf("FirstBinding = %q, want x", got)
	}
}

func TestCompileReportsKeySyntaxErrors(t *testing.T) {
	t.Parallel()

	errs := compileErrors(t, overridden(map[Scope]map[string][]string{
		ScopeViewer: {"zoom_in": {"foobar"}, "zoom_out": {"  "}},
	}))

	if len(errs) != 2 {
		t.Fatalf("errors = %v, want 2", errs)
	}

	var invalid, blank bool

	for _, err := range errs {
		invalid = invalid || errors.Is(err, ErrInvalidKey)
		blank = blank || errors.Is(err, ErrBlankBinding)
	}

	if !invalid || !blank {
		t.Errorf("errors = %v, want ErrInvalidKey and ErrBlankBinding", errs)
	}

	var verr ValidationError
	if !errors.As(errs[0], &verr) || verr.Scope != ScopeViewer {
		t.Errorf("errors.As failed on %v", errs[0])
	}
}

func TestCompileTreatsMissingActionsAsUnbound(t *testing.T) {
	t.Parallel()

	km, errs := Compile(map[Scope]map[string][]string{ScopeViewer: {"zoom_in": {"z"}}})
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}

	if got := km.FormatBindings(ScopeViewer, ActionZoomIn); got != "z" {
		t.Errorf("zoom_in = %q", got)
	}

	if got := km.FormatBindings(ScopeViewer, ActionQuit); got != "—" {
		t.Errorf("quit = %q, want unbound marker", got)
	}
}

func TestFormatting(t *testing.T) {
	t.Parallel()

	km := Default()

	if got := km.FormatBindings(ScopeViewer, ActionZoomIn); got != "+ / = / z" {
		t.Errorf("FormatBindings = %q", got)
	}

	if got := km.FormatBindings(ScopeViewer, ActionZoom50); got != "—" {
		t.Errorf("unbound FormatBindings = %q", got)
	}

	if got := km.FirstBinding(ScopeViewer, ActionQuit); got != "q" {
		t.Errorf("FirstBinding = %q", got)
	}

	if got := km.FirstBinding(ScopeViewer, ActionZoom50); got != "" {
		t.Errorf("unbound FirstBinding = %q", got)
	}

	if got := km.FormatBindings(ScopeConfirm, ActionZoomIn); got != "—" {
		t.Errorf("action outside scope = %q", got)
	}

	km.Bindings(ScopeViewer, ActionZoomIn)[0][0] = "mutated"

	if got := km.FirstBinding(ScopeViewer, ActionZoomIn); got != "+" {
		t.Errorf("Bindings leaks internal state, got %q", got)
	}
}

func TestMatcherSingleKeysAndScopeFallback(t *testing.T) {
	t.Parallel()

	m := NewMatcher(Default())

	tests := []struct {
		scope Scope
		msg   tea.KeyPressMsg
		want  Action
	}{
		{ScopeViewer, keyText('q'), ActionQuit},
		{ScopeViewer, keyCode(tea.KeyEscape, 0), ActionQuit},
		{ScopeViewer, keyCode('c', tea.ModCtrl), ActionQuit},
		{ScopeViewer, keyText('H'), ActionFinePanLeft},
		{ScopeViewer, keyCode(tea.KeyLeft, tea.ModShift), ActionFinePanLeft},
		{ScopeViewer, keyText(' '), ActionCompare},
		{ScopeOverlay, keyCode(tea.KeyEscape, 0), ActionCloseOverlay},
		{ScopeHelp, keyText('u'), ActionHelpToggleUnbound},
		{ScopeHelp, keyText('j'), ActionScrollDown},
		{ScopeHelp, keyText('q'), ActionQuit},
		{ScopeInfo, keyText('i'), ActionToggleInfo},
		{ScopeInfo, keyCode('c', tea.ModCtrl), ActionQuit},
		{ScopeConfirm, keyText('y'), ActionConfirmAccept},
		{ScopeConfirm, keyCode(tea.KeyEscape, 0), ActionConfirmCancel},
		{ScopeGlobal, keyCode('c', tea.ModCtrl), ActionQuit},
	}

	for _, tt := range tests {
		got := m.Feed(tt.scope, tt.msg)
		if got.Kind != MatchAction || got.Action != tt.want {
			t.Errorf("Feed(%s, %q) = %+v, want action %v", tt.scope, tt.msg.String(), got, tt.want)
		}
	}

	for _, tt := range []struct {
		scope Scope
		msg   tea.KeyPressMsg
	}{
		{ScopeViewer, keyText('~')},
		{ScopeConfirm, keyText('q')},
		{ScopeInfo, keyText('y')},
	} {
		if got := m.Feed(tt.scope, tt.msg); got.Kind != MatchNone {
			t.Errorf("Feed(%s, %q) = %+v, want no match", tt.scope, tt.msg.String(), got)
		}
	}
}

func TestMatcherUnboundKeysDoNothing(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"quit": {}},
		ScopeViewer: {"quit": {}},
	})
	m := NewMatcher(km)

	for _, msg := range []tea.KeyPressMsg{keyCode('c', tea.ModCtrl), keyCode(tea.KeyEscape, 0), keyText('q')} {
		if got := m.Feed(ScopeViewer, msg); got.Kind != MatchNone {
			t.Errorf("Feed(%q) = %+v, want no match after unbinding", msg.String(), got)
		}
	}
}

func TestMatcherChords(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeViewer: {"first_image": {"g g"}, "last_image": {"g e"}, "zoom_in": {"ctrl+k ctrl+z"}},
	})
	m := NewMatcher(km)

	got := m.Feed(ScopeViewer, keyText('g'))
	if got.Kind != MatchPending || !slices.Equal(got.Pending, []string{"g"}) {
		t.Fatalf("first g = %+v, want pending [g]", got)
	}

	if !slices.Equal(m.Pending(), []string{"g"}) {
		t.Errorf("Pending() = %v", m.Pending())
	}

	got = m.Feed(ScopeViewer, keyText('e'))
	if got.Kind != MatchAction || got.Action != ActionLastImage || len(m.Pending()) != 0 {
		t.Errorf("g e = %+v, pending %v", got, m.Pending())
	}

	m.Feed(ScopeViewer, keyText('g'))

	if got = m.Feed(ScopeViewer, keyText('g')); got.Action != ActionFirstImage {
		t.Errorf("chord gg = %+v", got)
	}

	m.Feed(ScopeViewer, keyCode('k', tea.ModCtrl))

	got = m.Feed(ScopeViewer, keyCode('z', tea.ModCtrl))
	if got.Kind != MatchAction || got.Action != ActionZoomIn {
		t.Errorf("ctrl+k ctrl+z = %+v", got)
	}
}

func TestMatcherMismatchCancelsChordWithoutFallback(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeViewer: {"first_image": {"g g"}},
	})
	m := NewMatcher(km)

	m.Feed(ScopeViewer, keyText('g'))

	if got := m.Feed(ScopeViewer, keyText('q')); got.Kind != MatchNone {
		t.Errorf("q after g = %+v, want no match (q must not quit mid-chord)", got)
	}

	if len(m.Pending()) != 0 {
		t.Errorf("pending not cleared: %v", m.Pending())
	}

	if got := m.Feed(ScopeViewer, keyText('q')); got.Action != ActionQuit {
		t.Errorf("q after canceled chord = %+v, want quit", got)
	}
}

func TestMatcherResetsWhenScopeChanges(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeViewer: {"first_image": {"g g"}},
	})
	m := NewMatcher(km)

	m.Feed(ScopeViewer, keyText('g'))

	got := m.Feed(ScopeOverlay, keyText('g'))
	if got.Kind != MatchAction || got.Action != ActionScrollTop {
		t.Errorf("overlay g = %+v, want scroll_top from a clean state", got)
	}

	m.Feed(ScopeViewer, keyText('g'))
	m.Reset()

	if got = m.Feed(ScopeViewer, keyText('g')); got.Kind != MatchPending || len(got.Pending) != 1 {
		t.Errorf("g after Reset = %+v, want fresh pending", got)
	}
}

func TestChildScopeShadowsParentBindings(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"redraw": {"x", "z z", "ctrl+l"}},
	})
	m := NewMatcher(km)

	if got := m.Feed(ScopeViewer, keyText('x')); got.Action != ActionFlipH {
		t.Errorf("viewer x = %+v, want viewer flip_h shadowing global redraw", got)
	}

	if got := m.Feed(
		ScopeViewer,
		keyText('z'),
	); got.Kind != MatchAction ||
		got.Action != ActionZoomIn {
		t.Errorf("viewer z = %+v, want zoom_in leaf shadowing global chord prefix", got)
	}

	if got := m.Feed(ScopeOverlay, keyText('x')); got.Action != ActionRedraw {
		t.Errorf("overlay x = %+v, want global redraw", got)
	}

	if got := m.Feed(ScopeViewer, keyCode('l', tea.ModCtrl)); got.Action != ActionRedraw {
		t.Errorf("viewer ctrl+l = %+v, want global redraw", got)
	}

	m.Feed(ScopeOverlay, keyText('z'))

	if got := m.Feed(ScopeOverlay, keyText('z')); got.Action != ActionRedraw {
		t.Errorf("overlay chord zz = %+v, want global chord", got)
	}
}

func TestChildPrefixShadowsParentLeaf(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"redraw": {"g"}},
		ScopeViewer: {"first_image": {"g g"}, "last_image": {"G"}},
	})
	m := NewMatcher(km)

	if got := m.Feed(ScopeViewer, keyText('g')); got.Kind != MatchPending {
		t.Errorf("viewer g = %+v, want pending", got)
	}

	if got := m.Feed(ScopeViewer, keyText('g')); got.Action != ActionFirstImage {
		t.Errorf("viewer chord gg = %+v", got)
	}

	if got := m.Feed(ScopeConfirm, keyText('g')); got.Action != ActionRedraw {
		t.Errorf("confirm g = %+v, want global redraw", got)
	}
}

func TestMatcherPickerText(t *testing.T) {
	t.Parallel()

	m := NewMatcher(Default())

	if got := m.Feed(ScopePicker, keyText('a')); got.Kind != MatchText || got.Text != "a" {
		t.Errorf("picker a = %+v, want text", got)
	}

	if got := m.Feed(ScopePicker, keyText('?')); got.Kind != MatchText || got.Text != "?" {
		t.Errorf("picker ? = %+v, want text since open_help is unbound there", got)
	}

	shifted := tea.KeyPressMsg{Code: 'h', ShiftedCode: 'H', Mod: tea.ModShift, Text: "H"}
	if got := m.Feed(ScopePicker, shifted); got.Kind != MatchText || got.Text != "H" {
		t.Errorf("picker shift+h = %+v, want text H", got)
	}

	if got := m.Feed(ScopePicker, keyText(' ')); got.Kind != MatchText || got.Text != " " {
		t.Errorf("picker space = %+v, want text", got)
	}

	if got := m.Feed(ScopePicker, keyCode(tea.KeyEnter, 0)); got.Action != ActionPickerAccept {
		t.Errorf("picker enter = %+v", got)
	}

	if got := m.Feed(ScopePicker, keyCode('p', tea.ModCtrl)); got.Action != ActionPickerMoveUp {
		t.Errorf("picker ctrl+p = %+v", got)
	}

	if got := m.Feed(ScopePicker, keyCode('c', tea.ModCtrl)); got.Action != ActionQuit {
		t.Errorf("picker ctrl+c = %+v, want global quit", got)
	}

	if got := m.Feed(ScopePicker, keyCode(tea.KeyF5, 0)); got.Kind != MatchNone {
		t.Errorf("picker f5 = %+v, want no match", got)
	}
}

func TestMatcherPickerBindingWinsOverTyping(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopePicker: {"move_down": {"down", "ctrl+n", "J"}},
	})
	m := NewMatcher(km)

	if got := m.Feed(
		ScopePicker,
		keyText('J'),
	); got.Kind != MatchAction ||
		got.Action != ActionPickerMoveDown {
		t.Errorf("picker J = %+v, want move_down", got)
	}

	if got := m.Feed(ScopePicker, keyText('j')); got.Kind != MatchText || got.Text != "j" {
		t.Errorf("picker j = %+v, want text", got)
	}
}

func TestMatcherPickerReplaysBufferedText(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopePicker: {"move_down": {"j j"}, "move_top": {"x y"}},
		ScopeGlobal: {"redraw": {"ctrl+l"}},
	})
	m := NewMatcher(km)

	tests := []struct {
		name string
		keys []tea.KeyPressMsg
		want MatchResult
	}{
		{
			"chord completes",
			[]tea.KeyPressMsg{keyText('j'), keyText('j')},
			MatchResult{Kind: MatchAction, Action: ActionPickerMoveDown},
		},
		{
			"printable mismatch replays text",
			[]tea.KeyPressMsg{keyText('j'), keyText('a')},
			MatchResult{Kind: MatchText, Text: "ja"},
		},
		{
			"binding after buffered text",
			[]tea.KeyPressMsg{keyText('j'), keyCode(tea.KeyEnter, 0)},
			MatchResult{Kind: MatchAction, Action: ActionPickerAccept, Text: "j"},
		},
		{
			"global binding after buffered text",
			[]tea.KeyPressMsg{keyText('j'), keyCode('l', tea.ModCtrl)},
			MatchResult{Kind: MatchAction, Action: ActionRedraw, Text: "j"},
		},
		{
			"unbound non-text key flushes text",
			[]tea.KeyPressMsg{keyText('j'), keyCode(tea.KeyF5, 0)},
			MatchResult{Kind: MatchText, Text: "j"},
		},
		{
			"new chord after buffered text",
			[]tea.KeyPressMsg{keyText('j'), keyText('x')},
			MatchResult{Kind: MatchPending, Pending: []string{"x"}, Text: "j"},
		},
	}

	for _, tt := range tests {
		m.Reset()

		var got MatchResult
		for _, msg := range tt.keys {
			got = m.Feed(ScopePicker, msg)
		}

		if got.Kind != tt.want.Kind || got.Action != tt.want.Action || got.Text != tt.want.Text ||
			!slices.Equal(got.Pending, tt.want.Pending) {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}

	m.Reset()
	m.Feed(ScopePicker, keyText('x'))
	m.Feed(ScopePicker, keyText('y'))

	if len(m.Pending()) != 0 {
		t.Errorf("pending after completed chord = %v", m.Pending())
	}
}

func TestMatcherPickerGlobalChord(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"quit": {"ctrl+x ctrl+c"}},
	})
	m := NewMatcher(km)

	if got := m.Feed(ScopePicker, keyCode('x', tea.ModCtrl)); got.Kind != MatchPending {
		t.Fatalf("ctrl+x = %+v, want pending", got)
	}

	if got := m.Feed(
		ScopePicker,
		keyCode('c', tea.ModCtrl),
	); got.Kind != MatchAction ||
		got.Action != ActionQuit {
		t.Errorf("ctrl+x ctrl+c = %+v, want quit", got)
	}

	m.Feed(ScopePicker, keyCode('x', tea.ModCtrl))

	if got := m.Feed(ScopePicker, keyText('a')); got.Kind != MatchNone {
		t.Errorf("a after ctrl+x = %+v, want cancel", got)
	}

	if got := m.Feed(ScopePicker, keyText('a')); got.Kind != MatchText {
		t.Errorf("a after cancel = %+v, want text", got)
	}
}
