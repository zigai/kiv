package keymap

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxFunctionKey = 63
	functionPrefix = "f"
)

type modifier uint8

const (
	modifierCtrl modifier = 1 << iota
	modifierAlt
	modifierShift
	modifierMeta
	modifierHyper
	modifierSuper
)

type modifierName struct {
	mod  modifier
	name string
}

var modifierOrder = []modifierName{
	{mod: modifierCtrl, name: "ctrl"},
	{mod: modifierAlt, name: "alt"},
	{mod: modifierShift, name: "shift"},
	{mod: modifierMeta, name: "meta"},
	{mod: modifierHyper, name: "hyper"},
	{mod: modifierSuper, name: "super"},
}

var modifierAliases = map[string]modifier{
	"ctrl":    modifierCtrl,
	"control": modifierCtrl,
	"alt":     modifierAlt,
	"opt":     modifierAlt,
	"option":  modifierAlt,
	"shift":   modifierShift,
	"meta":    modifierMeta,
	"hyper":   modifierHyper,
	"super":   modifierSuper,
	"cmd":     modifierSuper,
	"win":     modifierSuper,
}

var keyAliases = map[string]string{
	"escape":    "esc",
	"return":    "enter",
	"spc":       "space",
	"bs":        "backspace",
	"del":       "delete",
	"pageup":    "pgup",
	"page_up":   "pgup",
	"pagedown":  "pgdown",
	"page_down": "pgdown",
	"plus":      "+",
}

var specialKeys = map[string]struct{}{
	"enter":     {},
	"tab":       {},
	"backspace": {},
	"esc":       {},
	"space":     {},
	"up":        {},
	"down":      {},
	"left":      {},
	"right":     {},
	"insert":    {},
	"delete":    {},
	"pgup":      {},
	"pgdown":    {},
	"home":      {},
	"end":       {},
	"begin":     {},
	"find":      {},
	"select":    {},
}

// Sequence is a canonical chord of one or more keystrokes.
type Sequence []string

func (s Sequence) String() string {
	return strings.Join(s, " ")
}

// ParseSequence parses whitespace-separated keystrokes into canonical form.
func ParseSequence(raw string) (Sequence, error) {
	tokens := strings.Fields(raw)
	if len(tokens) == 0 {
		return nil, ErrBlankBinding
	}

	seq := make(Sequence, 0, len(tokens))

	for _, token := range tokens {
		key, err := ParseKey(token)
		if err != nil {
			return nil, err
		}

		seq = append(seq, key)
	}

	return seq, nil
}

// ParseKey canonicalizes one keystroke to the form produced by Bubble Tea's
// KeyPressMsg.String.
func ParseKey(token string) (string, error) {
	if token == "" {
		return "", ErrBlankBinding
	}

	mods, base, err := splitModifiers(token)
	if err != nil {
		return "", err
	}

	if alias, ok := keyAliases[strings.ToLower(base)]; ok {
		base = alias
	}

	if utf8.RuneCountInString(base) == 1 {
		r, _ := utf8.DecodeRuneInString(base)
		if r == utf8.RuneError || !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return "", invalidKeyError(token, "unsupported character")
		}

		return canonicalRune(mods, r), nil
	}

	name := strings.ToLower(base)
	if !isNamedKey(name) {
		return "", invalidKeyError(token, "unknown key "+strconv.Quote(base))
	}

	return modifierPrefix(mods) + name, nil
}

func splitModifiers(token string) (modifier, string, error) {
	var mods modifier

	rest := token

	for {
		idx := strings.IndexByte(rest, '+')
		if idx <= 0 {
			break
		}

		name := rest[:idx]

		mod, ok := modifierAliases[strings.ToLower(name)]
		if !ok {
			return 0, "", invalidKeyError(token, "unknown modifier "+strconv.Quote(name))
		}

		if mods&mod != 0 {
			return 0, "", invalidKeyError(token, "duplicate modifier "+strconv.Quote(name))
		}

		mods |= mod
		rest = rest[idx+1:]
	}

	if rest == "" {
		return 0, "", invalidKeyError(token, "missing key")
	}

	return mods, rest, nil
}

func canonicalRune(mods modifier, r rune) string {
	switch {
	case mods == 0:
		return string(r)
	case mods == modifierShift && unicode.IsLetter(r):
		return string(unicode.ToUpper(r))
	default:
		return modifierPrefix(mods) + string(unicode.ToLower(r))
	}
}

func modifierPrefix(mods modifier) string {
	var sb strings.Builder

	for _, entry := range modifierOrder {
		if mods&entry.mod != 0 {
			sb.WriteString(entry.name)
			sb.WriteByte('+')
		}
	}

	return sb.String()
}

func isNamedKey(name string) bool {
	if _, ok := specialKeys[name]; ok {
		return true
	}

	digits, ok := strings.CutPrefix(name, functionPrefix)
	if !ok {
		return false
	}

	n, err := strconv.Atoi(digits)
	if err != nil {
		return false
	}

	return n >= 1 && n <= maxFunctionKey && strconv.Itoa(n) == digits
}

func invalidKeyError(token string, reason string) error {
	return fmt.Errorf("%w %q: %s", ErrInvalidKey, token, reason)
}
