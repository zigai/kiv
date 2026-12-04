package cli

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const (
	byteEsc = 0x1b
	byteDel = 0x7f
	byteBel = 0x07
	byteSub = 0x1a // ctrl+z, the last control code named after a letter

	ctrlLetterOffset = 'a' - 1
	ctrlSymbolOffset = '@'

	csiParamFirst = 0x30
	csiParamLast  = 0x3f
	csiInterFirst = 0x20
	csiInterLast  = 0x2f
	csiFinalFirst = 0x40
	csiFinalLast  = 0x7e
	ss3First      = 0x21

	modifyOtherKeysParam = 27
	pasteStartParam      = 200
	pasteEndParam        = 201
	modifyOtherKeysLen   = 3
	sgrMouseLen          = 3

	kittyEventRepeat  = 2
	kittyEventRelease = 3

	mouseShift  = 0b0000_0100
	mouseAlt    = 0b0000_1000
	mouseCtrl   = 0b0001_0000
	mouseMotion = 0b0010_0000
	mouseWheel  = 0b0100_0000
	mouseExtra  = 0b1000_0000
	mouseButton = 0b0000_0011

	x10MouseLen    = 3
	x10MouseOffset = 32
)

const pasteEnd = "\x1b[201~"

var (
	csiLetterKeys = map[byte]keySpec{
		'A': {tea.KeyUp, 0},
		'B': {tea.KeyDown, 0},
		'C': {tea.KeyRight, 0},
		'D': {tea.KeyLeft, 0},
		'E': {tea.KeyBegin, 0},
		'F': {tea.KeyEnd, 0},
		'H': {tea.KeyHome, 0},
		'P': {tea.KeyF1, 0},
		'Q': {tea.KeyF2, 0},
		'S': {tea.KeyF4, 0},
		'Z': {tea.KeyTab, tea.ModShift},
		'a': {tea.KeyUp, tea.ModShift},
		'b': {tea.KeyDown, tea.ModShift},
		'c': {tea.KeyRight, tea.ModShift},
		'd': {tea.KeyLeft, tea.ModShift},
	}

	ss3Keys = map[byte]keySpec{
		'A': {tea.KeyUp, 0},
		'B': {tea.KeyDown, 0},
		'C': {tea.KeyRight, 0},
		'D': {tea.KeyLeft, 0},
		'E': {tea.KeyBegin, 0},
		'F': {tea.KeyEnd, 0},
		'H': {tea.KeyHome, 0},
		'P': {tea.KeyF1, 0},
		'Q': {tea.KeyF2, 0},
		'R': {tea.KeyF3, 0},
		'S': {tea.KeyF4, 0},
		'M': {tea.KeyKpEnter, 0},
		'X': {tea.KeyKpEqual, 0},
		'a': {tea.KeyUp, tea.ModCtrl},
		'b': {tea.KeyDown, tea.ModCtrl},
		'c': {tea.KeyRight, tea.ModCtrl},
		'd': {tea.KeyLeft, tea.ModCtrl},
	}

	tildeKeys = map[int]rune{
		1: tea.KeyHome, 2: tea.KeyInsert, 3: tea.KeyDelete, 4: tea.KeyEnd,
		5: tea.KeyPgUp, 6: tea.KeyPgDown, 7: tea.KeyHome, 8: tea.KeyEnd,
		11: tea.KeyF1, 12: tea.KeyF2, 13: tea.KeyF3, 14: tea.KeyF4, 15: tea.KeyF5,
		17: tea.KeyF6, 18: tea.KeyF7, 19: tea.KeyF8, 20: tea.KeyF9, 21: tea.KeyF10,
		23: tea.KeyF11, 24: tea.KeyF12, 25: tea.KeyF13, 26: tea.KeyF14,
		28: tea.KeyF15, 29: tea.KeyF16,
		31: tea.KeyF17, 32: tea.KeyF18, 33: tea.KeyF19, 34: tea.KeyF20,
	}

	// Kitty reports functional keys with codes from the Unicode private use area.
	kittyKeys = map[rune]rune{
		'\b': tea.KeyBackspace, '\t': tea.KeyTab, '\r': tea.KeyEnter,
		byteEsc: tea.KeyEscape, byteDel: tea.KeyBackspace,

		57344: tea.KeyEscape, 57345: tea.KeyEnter, 57346: tea.KeyTab,
		57347: tea.KeyBackspace, 57348: tea.KeyInsert, 57349: tea.KeyDelete,
		57350: tea.KeyLeft, 57351: tea.KeyRight, 57352: tea.KeyUp, 57353: tea.KeyDown,
		57354: tea.KeyPgUp, 57355: tea.KeyPgDown, 57356: tea.KeyHome, 57357: tea.KeyEnd,

		57399: tea.KeyKp0, 57400: tea.KeyKp1, 57401: tea.KeyKp2, 57402: tea.KeyKp3,
		57403: tea.KeyKp4, 57404: tea.KeyKp5, 57405: tea.KeyKp6, 57406: tea.KeyKp7,
		57407: tea.KeyKp8, 57408: tea.KeyKp9, 57409: tea.KeyKpDecimal,
		57410: tea.KeyKpDivide, 57411: tea.KeyKpMultiply, 57412: tea.KeyKpMinus,
		57413: tea.KeyKpPlus, 57414: tea.KeyKpEnter, 57415: tea.KeyKpEqual,
		57416: tea.KeyKpSep, 57417: tea.KeyKpLeft, 57418: tea.KeyKpRight,
		57419: tea.KeyKpUp, 57420: tea.KeyKpDown, 57421: tea.KeyKpPgUp,
		57422: tea.KeyKpPgDown, 57423: tea.KeyKpHome, 57424: tea.KeyKpEnd,
		57425: tea.KeyKpInsert, 57426: tea.KeyKpDelete, 57427: tea.KeyKpBegin,
	}

	keypadText = map[rune]string{
		tea.KeyKp0: "0", tea.KeyKp1: "1", tea.KeyKp2: "2", tea.KeyKp3: "3", tea.KeyKp4: "4",
		tea.KeyKp5: "5", tea.KeyKp6: "6", tea.KeyKp7: "7", tea.KeyKp8: "8", tea.KeyKp9: "9",
		tea.KeyKpEqual: "=", tea.KeyKpMultiply: "*", tea.KeyKpPlus: "+", tea.KeyKpMinus: "-",
		tea.KeyKpDecimal: ".", tea.KeyKpDivide: "/", tea.KeyKpSep: ",",
	}

	kittyMods = []tea.KeyMod{
		tea.ModShift, tea.ModAlt, tea.ModCtrl, tea.ModSuper,
		tea.ModHyper, tea.ModMeta, tea.ModCapsLock, tea.ModNumLock,
	}
)

//exhaustruct:optional
type inputParser struct {
	pasting bool
}

type pasteStartMsg struct{}

type keySpec struct {
	code rune
	mod  tea.KeyMod
}

type csiSequence struct {
	prefix byte
	inter  byte
	final  byte
	params [][]rune
}

func (p *inputParser) parse(buf []byte, emit func(tea.Msg)) int {
	used := 0

	for used < len(buf) {
		if p.pasting {
			n, ended := skipPaste(buf[used:])
			used += n

			if !ended {
				return used
			}

			p.pasting = false

			continue
		}

		// The rest of a sequence may still be on its way.
		n, msg := decodeInput(buf[used:])
		if n == 0 {
			return used
		}

		used += n

		switch msg.(type) {
		case nil:
		case pasteStartMsg:
			// Pasted text is dropped so that it cannot trigger key bindings.
			p.pasting = true
		default:
			emit(msg)
		}
	}

	return used
}

func (p *inputParser) flush(buf []byte, emit func(tea.Msg)) {
	// Without the rest of a sequence, a lone escape is the Esc key and one
	// before an introducer is that key with Alt.
	if p.pasting || len(buf) == 0 || buf[0] != byteEsc {
		return
	}

	switch len(buf) {
	case 1:
		emit(newKey(tea.KeyEscape, 0, ""))
	case 2: //nolint:mnd // An escape and the byte after it.
		inner := newKey(tea.KeyEscape, 0, "")

		if n, msg := decodeInput(buf[1:]); n == 1 {
			if k, ok := msg.(tea.KeyPressMsg); ok {
				inner = k
			}
		}

		emit(withAlt(inner))
	}
}

func newKey(code rune, mod tea.KeyMod, text string) tea.KeyPressMsg {
	return tea.KeyPressMsg{
		Text:        text,
		Mod:         mod,
		Code:        code,
		ShiftedCode: 0,
		BaseCode:    0,
		IsRepeat:    false,
	}
}

func withAlt(k tea.KeyPressMsg) tea.KeyPressMsg {
	k.Text = ""
	k.Mod |= tea.ModAlt

	return k
}

func skipPaste(buf []byte) (int, bool) {
	if end := bytes.Index(buf, []byte(pasteEnd)); end >= 0 {
		return end + len(pasteEnd), true
	}

	// The end marker may be split across reads.
	return max(len(buf)-len(pasteEnd)+1, 0), false
}

func decodeInput(buf []byte) (int, tea.Msg) {
	switch b := buf[0]; {
	case b == byteEsc:
		return decodeEscape(buf)
	case b < ' ' || b == byteDel:
		return 1, controlKey(b)
	case b < utf8.RuneSelf:
		return 1, printableKey(rune(b))
	}

	if !utf8.FullRune(buf) {
		return 0, nil
	}

	r, n := utf8.DecodeRune(buf)
	if r == utf8.RuneError {
		return n, nil
	}

	return n, newKey(r, 0, string(r))
}

func controlKey(b byte) tea.KeyPressMsg {
	switch b {
	case '\b', byteDel:
		return newKey(tea.KeyBackspace, 0, "")
	case '\t':
		return newKey(tea.KeyTab, 0, "")
	case '\n', '\r':
		return newKey(tea.KeyEnter, 0, "")
	}

	return ctrlKey(b)
}

func ctrlKey(b byte) tea.KeyPressMsg {
	switch {
	case b == 0:
		return newKey(tea.KeySpace, tea.ModCtrl, "")
	case b <= byteSub:
		return newKey(rune(b)+ctrlLetterOffset, tea.ModCtrl, "")
	default:
		return newKey(rune(b)+ctrlSymbolOffset, tea.ModCtrl, "")
	}
}

func printableKey(r rune) tea.KeyPressMsg {
	if r == ' ' {
		return newKey(tea.KeySpace, 0, " ")
	}

	k := newKey(r, 0, string(r))
	if r >= 'A' && r <= 'Z' {
		k.Code = unicode.ToLower(r)
		k.ShiftedCode = r
		k.Mod = tea.ModShift
	}

	return k
}

func decodeEscape(buf []byte) (int, tea.Msg) {
	if len(buf) == 1 {
		return 0, nil
	}

	switch buf[1] {
	case '[':
		return decodeCSI(buf)
	case 'O':
		return decodeSS3(buf)
	case ']', 'P', '_', '^', 'X':
		return skipString(buf)
	}

	n, msg := decodeInput(buf[1:])
	if n == 0 {
		return 0, nil
	}

	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return 1, newKey(tea.KeyEscape, 0, "")
	}

	return n + 1, withAlt(k)
}

func skipString(buf []byte) (int, tea.Msg) {
	for i := 2; i < len(buf); i++ {
		switch buf[i] {
		case byteBel:
			return i + 1, nil
		case byteEsc:
			if i+1 == len(buf) {
				return 0, nil
			}

			// An escape that does not form the terminator starts the next event.
			if buf[i+1] != '\\' {
				return i, nil
			}

			return i + 2, nil //nolint:mnd // ESC and backslash.
		}
	}

	return 0, nil
}

func decodeSS3(buf []byte) (int, tea.Msg) {
	i := 2

	mod := 0
	for ; i < len(buf) && buf[i] >= '0' && buf[i] <= '9'; i++ {
		mod = mod*10 + int(buf[i]-'0') //nolint:mnd // Decimal digits.
	}

	if i == len(buf) {
		return 0, nil
	}

	if buf[i] < ss3First || buf[i] > csiFinalLast {
		return i, nil
	}

	key, ok := ss3Keys[buf[i]]
	if !ok {
		return i + 1, nil
	}

	return i + 1, newKey(key.code, key.mod|ss3Mod(mod), "")
}

func ss3Mod(mod int) tea.KeyMod {
	if mod <= 0 {
		return 0
	}

	return tea.KeyMod(mod - 1)
}

func decodeCSI(buf []byte) (int, tea.Msg) {
	// Without a final byte, the sequence is malformed or, when n is 0, still
	// arriving.
	seq, n := scanCSI(buf)
	if seq.final == 0 {
		return n, nil
	}

	// X10 mouse reports carry three raw bytes after the final byte.
	if seq.final == 'M' && seq.prefix == 0 && len(seq.params) == 0 {
		if len(buf) < n+x10MouseLen {
			return 0, nil
		}

		return n + x10MouseLen, x10Mouse(buf[n : n+x10MouseLen])
	}

	return n, seq.message()
}

func scanCSI(buf []byte) (csiSequence, int) {
	seq := csiSequence{prefix: 0, inter: 0, final: 0, params: nil}
	i := 2

	if i < len(buf) && buf[i] >= '<' && buf[i] <= '?' {
		seq.prefix = buf[i]
		i++
	}

	end := skipRange(buf, i, csiParamFirst, csiParamLast)
	seq.params = parseParams(buf[i:end])

	i = skipRange(buf, end, csiInterFirst, csiInterLast)
	if i > end {
		seq.inter = buf[i-1]
	}

	switch {
	case i == len(buf):
		return seq, 0
	case buf[i] < csiFinalFirst || buf[i] > csiFinalLast:
		return seq, i
	}

	seq.final = buf[i]

	return seq, i + 1
}

func skipRange(buf []byte, i int, first byte, last byte) int {
	for i < len(buf) && buf[i] >= first && buf[i] <= last {
		i++
	}

	return i
}

func parseParams(raw []byte) [][]rune {
	if len(raw) == 0 {
		return nil
	}

	var params [][]rune

	for field := range bytes.SplitSeq(raw, []byte(";")) {
		var values []rune

		for sub := range bytes.SplitSeq(field, []byte(":")) {
			value, err := strconv.ParseInt(string(sub), 10, 32)
			if err != nil || value < 0 {
				value = -1
			}

			values = append(values, rune(value))
		}

		params = append(params, values)
	}

	return params
}

func (s csiSequence) param(i int, sub int, fallback rune) int {
	return int(s.char(i, sub, fallback))
}

func (s csiSequence) char(i int, sub int, fallback rune) rune {
	if i >= len(s.params) || sub >= len(s.params[i]) || s.params[i][sub] < 0 {
		return fallback
	}

	return s.params[i][sub]
}

func (s csiSequence) message() tea.Msg {
	switch {
	case s.prefix == '<' && s.inter == 0 && (s.final == 'M' || s.final == 'm'):
		return s.sgrMouse()
	case s.prefix != 0 || s.inter != 0:
		return nil
	}

	switch s.final {
	case 'u':
		return s.kittyKey()
	case '~':
		return s.tildeKey()
	}

	key, ok := csiLetterKeys[s.final]
	if !ok || s.param(0, 0, 1) != 1 {
		return nil
	}

	return s.modified(newKey(key.code, key.mod, ""))
}

func (s csiSequence) modified(k tea.KeyPressMsg) tea.Msg {
	if mod := s.param(1, 0, 1); mod > 1 {
		k.Mod |= tea.KeyMod(mod - 1)
	}

	return s.withEvent(k)
}

func (s csiSequence) withEvent(k tea.KeyPressMsg) tea.Msg {
	switch s.param(1, 1, 1) {
	case kittyEventRelease:
		return nil
	case kittyEventRepeat:
		k.IsRepeat = true
	}

	return k
}

func (s csiSequence) tildeKey() tea.Msg {
	switch number := s.param(0, 0, -1); number {
	case modifyOtherKeysParam:
		return s.modifyOtherKeys()
	case pasteStartParam:
		return pasteStartMsg{}
	case pasteEndParam:
		return nil
	default:
		code, ok := tildeKeys[number]
		if !ok {
			return nil
		}

		return s.modified(newKey(code, 0, ""))
	}
}

func (s csiSequence) modifyOtherKeys() tea.Msg {
	if len(s.params) != modifyOtherKeysLen {
		return nil
	}

	mod := tea.KeyMod(max(s.param(1, 0, 1)-1, 0))
	code := s.char(2, 0, -1) //nolint:mnd // The key code is third.

	switch code {
	case '\b', byteDel:
		return newKey(tea.KeyBackspace, mod, "")
	case '\t':
		return newKey(tea.KeyTab, mod, "")
	case '\r':
		return newKey(tea.KeyEnter, mod, "")
	case byteEsc:
		return newKey(tea.KeyEscape, mod, "")
	}

	if !utf8.ValidRune(code) {
		return nil
	}

	k := newKey(code, mod, "")
	if mod <= tea.ModShift {
		k.Text = string(code)
	}

	return k
}

func (s csiSequence) kittyKey() tea.Msg {
	if len(s.params) == 0 {
		return nil
	}

	k, ok := kittyBaseKey(s.char(0, 0, 1))
	if !ok {
		return nil
	}

	if shifted := s.char(0, 1, 0); unicode.IsPrint(shifted) {
		k.ShiftedCode = shifted
	}

	if base := s.char(0, 2, 0); unicode.IsPrint(base) { //nolint:mnd // Third subparameter.
		k.BaseCode = base
	}

	if mod := s.param(1, 0, 1); mod > 1 {
		k.Mod = kittyMod(mod - 1)
	}

	k.Text = s.kittyTextField()
	if k.Text == "" {
		k.Text = kittyText(k)
	}

	return s.withEvent(k)
}

func (s csiSequence) kittyTextField() string {
	if len(s.params) <= 2 { //nolint:mnd // The text field is third.
		return ""
	}

	var text strings.Builder

	for _, code := range s.params[2] {
		if code > 0 && utf8.ValidRune(code) {
			text.WriteRune(code)
		}
	}

	return text.String()
}

func kittyBaseKey(code rune) (tea.KeyPressMsg, bool) {
	if special, ok := kittyKeys[code]; ok {
		return newKey(special, 0, ""), true
	}

	// Some terminals report control characters instead of the letter keys.
	if code >= 0 && code < ' ' {
		return ctrlKey(byte(code)), true
	}

	if !utf8.ValidRune(code) {
		return newKey(0, 0, ""), false
	}

	return newKey(code, 0, ""), true
}

func kittyMod(bits int) tea.KeyMod {
	var mod tea.KeyMod

	for i, flag := range kittyMods {
		if bits&(1<<i) != 0 {
			mod |= flag
		}
	}

	return mod
}

func kittyText(k tea.KeyPressMsg) string {
	mod := k.Mod &^ tea.ModNumLock
	if mod > tea.ModShift && mod != tea.ModCapsLock && mod != tea.ModShift|tea.ModCapsLock {
		return ""
	}

	if text, ok := keypadText[k.Code]; ok {
		return text
	}

	switch {
	case !unicode.IsPrint(k.Code):
		return ""
	case mod == 0:
		return string(k.Code)
	case k.ShiftedCode != 0:
		return string(k.ShiftedCode)
	default:
		return string(unicode.ToUpper(k.Code))
	}
}

func (s csiSequence) sgrMouse() tea.Msg {
	if len(s.params) != sgrMouseLen {
		return nil
	}

	mouse, _, motion := decodeMouseButton(s.param(0, 0, 0))
	mouse.X = s.param(1, 0, 1) - 1
	mouse.Y = s.param(2, 0, 1) - 1 //nolint:mnd // The row is third.

	return mouseMessage(mouse, motion, s.final == 'm')
}

func x10Mouse(raw []byte) tea.Msg {
	mouse, released, motion := decodeMouseButton(max(int(raw[0])-x10MouseOffset, 0))
	mouse.X = int(raw[1]) - x10MouseOffset - 1
	mouse.Y = int(raw[2]) - x10MouseOffset - 1

	return mouseMessage(mouse, motion, released)
}

func decodeMouseButton(b int) (tea.Mouse, bool, bool) {
	mouse := tea.Mouse{X: 0, Y: 0, Button: tea.MouseNone, Mod: 0}
	released := false

	if b&mouseAlt != 0 {
		mouse.Mod |= tea.ModAlt
	}

	if b&mouseCtrl != 0 {
		mouse.Mod |= tea.ModCtrl
	}

	if b&mouseShift != 0 {
		mouse.Mod |= tea.ModShift
	}

	switch {
	case b&mouseExtra != 0:
		mouse.Button = tea.MouseBackward + tea.MouseButton(b&mouseButton)
	case b&mouseWheel != 0:
		mouse.Button = tea.MouseWheelUp + tea.MouseButton(b&mouseButton)
	case b&mouseButton == mouseButton:
		// X10 reports releases without the button.
		released = true
	default:
		mouse.Button = tea.MouseLeft + tea.MouseButton(b&mouseButton)
	}

	return mouse, released, b&mouseMotion != 0 && !isWheel(mouse.Button)
}

func isWheel(button tea.MouseButton) bool {
	return button >= tea.MouseWheelUp && button <= tea.MouseWheelRight
}

func mouseMessage(mouse tea.Mouse, motion bool, released bool) tea.Msg {
	switch {
	case isWheel(mouse.Button):
		return tea.MouseWheelMsg(mouse)
	case motion:
		return tea.MouseMotionMsg(mouse)
	case released:
		return tea.MouseReleaseMsg(mouse)
	default:
		return tea.MouseClickMsg(mouse)
	}
}
