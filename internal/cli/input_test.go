package cli

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/tui"
)

// The text keys bound by default in internal/keymap.
var boundTextKeys = []string{
	"+", "=", "z", "-", "_", "0", "f", "w", "e", "1", "h", "l", "k", "j",
	"H", "L", "K", "J", "]", "n", "[", "p", "g", "G", "m", "b", "t", "r",
	"R", "x", "X", "a", ",", ".", "W", "s", "*", "d", "y", "Y", "o", "O",
	"q", "?", "i", "/",
}

func parseAll(t *testing.T, input string) []tea.Msg {
	t.Helper()

	var (
		parser inputParser
		msgs   []tea.Msg
	)

	emit := func(msg tea.Msg) { msgs = append(msgs, msg) }
	used := parser.parse([]byte(input), emit)
	parser.flush([]byte(input[used:]), emit)

	return msgs
}

func parseKey(t *testing.T, input string) tea.KeyPressMsg {
	t.Helper()

	msgs := parseAll(t, input)
	if len(msgs) != 1 {
		t.Fatalf("%q decoded to %#v, want one key", input, msgs)
	}

	key, ok := msgs[0].(tea.KeyPressMsg)
	if !ok {
		t.Fatalf("%q decoded to %#v, want a key", input, msgs[0])
	}

	return key
}

func requireKey(t *testing.T, input string, name string, text string) {
	t.Helper()

	key := parseKey(t, input)
	if key.String() != name || key.Text != text {
		t.Errorf("%q decoded to %q with text %q, want %q with text %q",
			input, key.String(), key.Text, name, text)
	}
}

func TestBoundTextKeysDecodeInEveryEncoding(t *testing.T) {
	for _, name := range boundTextKeys {
		code := []rune(name)[0]

		requireKey(t, name, name, name)
		requireKey(t, fmt.Sprintf("\x1b[%du", code), name, name)

		mod := 1
		if code >= 'A' && code <= 'Z' {
			mod = 2
			lower := code - 'A' + 'a'
			requireKey(t, fmt.Sprintf("\x1b[%d;2u", lower), name, name)
			requireKey(t, fmt.Sprintf("\x1b[%d:%d;2u", lower, code), name, name)
		}

		requireKey(t, fmt.Sprintf("\x1b[27;%d;%d~", mod, code), name, name)
	}
}

func TestShiftedSymbolsUseTheReportedAlternateKey(t *testing.T) {
	requireKey(t, "\x1b[47:63;2u", "?", "?")
	requireKey(t, "\x1b[61:43;2u", "+", "+")
	requireKey(t, "\x1b[56:42;2u", "*", "*")
	requireKey(t, "\x1b[45:95;2u", "_", "_")
}

func TestSpecialKeysDecodeInEveryEncoding(t *testing.T) {
	for name, inputs := range map[string][]string{
		"space":       {" ", "\x1b[32u", "\x1b[27;1;32~"},
		"esc":         {"\x1b", "\x1b[27u", "\x1b[57344u"},
		"enter":       {"\r", "\n", "\x1b[13u", "\x1b[57414u"},
		"tab":         {"\t", "\x1b[9u"},
		"backspace":   {"\x7f", "\b", "\x1b[127u"},
		"delete":      {"\x1b[3~", "\x1b[57426u"},
		"up":          {"\x1b[A", "\x1bOA", "\x1b[57352u", "\x1b[57419u"},
		"down":        {"\x1b[B", "\x1bOB"},
		"right":       {"\x1b[C", "\x1bOC"},
		"left":        {"\x1b[D", "\x1bOD"},
		"shift+up":    {"\x1b[1;2A", "\x1b[a"},
		"shift+down":  {"\x1b[1;2B"},
		"shift+right": {"\x1b[1;2C"},
		"shift+left":  {"\x1b[1;2D", "\x1b[1;2:1D"},
		"home":        {"\x1b[H", "\x1bOH", "\x1b[1~", "\x1b[7~"},
		"end":         {"\x1b[F", "\x1bOF", "\x1b[4~", "\x1b[8~"},
		"pgup":        {"\x1b[5~"},
		"pgdown":      {"\x1b[6~"},
		"ctrl+c":      {"\x03", "\x1b[99;5u", "\x1b[27;5;99~", "\x1b[99;133u"},
		"ctrl+r":      {"\x12", "\x1b[114;5u", "\x1b[27;5;114~"},
		"ctrl+p":      {"\x10", "\x1b[112;5u"},
		"ctrl+n":      {"\x0e", "\x1b[110;5u"},
		"ctrl+u":      {"\x15", "\x1b[117;5u"},
		"ctrl+w":      {"\x17", "\x1b[119;5u"},
		"ctrl+d":      {"\x04", "\x1b[100;5u", "\x1b[4;5u"},
		"alt+h":       {"\x1bh", "\x1b[104;3u"},
		"alt+[":       {"\x1b["},
	} {
		text := ""
		if name == "space" {
			text = " "
		}

		for _, input := range inputs {
			requireKey(t, input, name, text)
		}
	}
}

func TestKeypadKeysTypeTheirText(t *testing.T) {
	requireKey(t, "\x1b[57413u", "+", "+")
	requireKey(t, "\x1b[57412u", "-", "-")
	requireKey(t, "\x1b[57400u", "1", "1")
	requireKey(t, "\x1b[57399;129u", "0", "0")
}

func TestUnicodeTextIsOneKeyPerRune(t *testing.T) {
	msgs := parseAll(t, "é\u6f22")
	want := []tea.Msg{newKey('é', 0, "é"), newKey('\u6f22', 0, "\u6f22")}

	if !reflect.DeepEqual(msgs, want) {
		t.Fatalf("decoded %#v, want %#v", msgs, want)
	}
}

func TestKeyReleasesAreIgnored(t *testing.T) {
	for _, input := range []string{"\x1b[104;1:3u", "\x1b[1;1:3A", "\x1b[3;1:3~"} {
		if msgs := parseAll(t, input); len(msgs) != 0 {
			t.Errorf("%q decoded to %#v, want nothing", input, msgs)
		}
	}

	key := parseKey(t, "\x1b[106;1:2u")
	if key.String() != "j" || !key.IsRepeat {
		t.Errorf("repeat decoded to %q (repeat %t)", key.String(), key.IsRepeat)
	}
}

func TestMouseReports(t *testing.T) {
	at := func(button tea.MouseButton) tea.Mouse {
		return tea.Mouse{X: 9, Y: 4, Button: button, Mod: 0}
	}

	near := func(button tea.MouseButton) tea.Mouse {
		return tea.Mouse{X: 4, Y: 5, Button: button, Mod: 0}
	}

	for input, want := range map[string]tea.Msg{
		"\x1b[<0;10;5M":  tea.MouseClickMsg(at(tea.MouseLeft)),
		"\x1b[<2;10;5M":  tea.MouseClickMsg(at(tea.MouseRight)),
		"\x1b[<32;10;5M": tea.MouseMotionMsg(at(tea.MouseLeft)),
		"\x1b[<35;10;5M": tea.MouseMotionMsg(at(tea.MouseNone)),
		"\x1b[<0;10;5m":  tea.MouseReleaseMsg(at(tea.MouseLeft)),
		"\x1b[<64;10;5M": tea.MouseWheelMsg(at(tea.MouseWheelUp)),
		"\x1b[<65;10;5M": tea.MouseWheelMsg(at(tea.MouseWheelDown)),
		"\x1b[M *%":      tea.MouseClickMsg(at(tea.MouseLeft)),
		"\x1b[M#*%":      tea.MouseReleaseMsg(at(tea.MouseNone)),
		"\x1b[<16;10;5M": tea.MouseClickMsg(tea.Mouse{
			X: 9, Y: 4, Button: tea.MouseLeft, Mod: tea.ModCtrl,
		}),
		"\x1b[<35;12;23M": tea.MouseMotionMsg(tea.Mouse{
			X: 11, Y: 22, Button: tea.MouseNone, Mod: 0,
		}),
		"\x1b[<1;5;6M":   tea.MouseClickMsg(near(tea.MouseMiddle)),
		"\x1b[<2;5;6M":   tea.MouseClickMsg(near(tea.MouseRight)),
		"\x1b[<2;5;6m":   tea.MouseReleaseMsg(near(tea.MouseRight)),
		"\x1b[<66;5;6M":  tea.MouseWheelMsg(near(tea.MouseWheelLeft)),
		"\x1b[<67;5;6M":  tea.MouseWheelMsg(near(tea.MouseWheelRight)),
		"\x1b[<128;5;6M": tea.MouseClickMsg(near(tea.MouseBackward)),
		"\x1b[<129;5;6M": tea.MouseClickMsg(near(tea.MouseForward)),
	} {
		msgs := parseAll(t, input)
		if len(msgs) != 1 || !reflect.DeepEqual(msgs[0], want) {
			t.Errorf("%q decoded to %#v, want %#v", input, msgs, want)
		}
	}
}

func TestTerminalRepliesAndPastesAreIgnored(t *testing.T) {
	for _, reply := range []string{
		"\x1b_Gi=31;OK\x1b\\",
		"\x1b_Gi=1;ENOENT:file not found\x1b\\",
		"\x1b[?62;22;52c",
		"\x1b[?1u",
		"\x1b[12;40R",
		"\x1b]11;rgb:0000/0000/0000\x07",
		"\x1b]11;rgb:0000/0000/0000\x1b\\",
		"\x1bP>|kitty(0.40)\x1b\\",
		"\x1b[I",
		"\x1b[200~dq\x1b[A\r\x1b[201~",
	} {
		msgs := parseAll(t, reply+"q")
		if len(msgs) != 1 || msgs[0] != newKey('q', 0, "q") {
			t.Errorf("%q then q decoded to %#v, want only q", reply, msgs)
		}
	}
}

func TestSplitInputWaitsForTheRest(t *testing.T) {
	var (
		parser inputParser
		msgs   []tea.Msg
	)

	emit := func(msg tea.Msg) { msgs = append(msgs, msg) }

	for _, prefix := range []string{"\x1b", "\x1b[", "\x1b[1;", "\x1b_Gi=1;OK", "\x1b_Gi=1;OK\x1b", "\xe6\xbc"} {
		if used := parser.parse([]byte(prefix), emit); used != 0 || len(msgs) != 0 {
			t.Errorf("%q used %d bytes and emitted %#v before it was complete", prefix, used, msgs)
		}
	}

	paste := "\x1b[200~qq\x1b[20"
	rest := paste[parser.parse([]byte(paste), emit):] + "1~j"

	if used := parser.parse([]byte(rest), emit); used != len(rest) {
		t.Errorf("the paste end split across reads left %q", rest[used:])
	}

	if len(msgs) != 1 || msgs[0] != newKey('j', 0, "j") {
		t.Errorf("a split paste decoded to %#v, want only j", msgs)
	}
}

func TestEscapeKeyTiming(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	cancelRead, cancelWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	run := newRunner(tui.Model{}, newTermWriter(w), 80, 24)
	done := make(chan struct{})

	go func() {
		defer close(done)

		run.readInput(int(r.Fd()), int(cancelRead.Fd()))
	}()

	t.Cleanup(func() {
		_ = cancelWrite.Close()

		<-done

		close(run.done)

		_ = cancelRead.Close()
		_ = r.Close()
		_ = w.Close()
	})

	next := func() tea.Msg {
		select {
		case msg := <-run.msgs:
			return msg
		case <-time.After(time.Second):
			t.Fatal("no key arrived")

			return nil
		}
	}

	// The reader may start its timer before a write returns, so the wait
	// counts from before the write.
	start := time.Now()

	if _, err := w.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}

	if msg, waited := next(), time.Since(start); msg != newKey(tea.KeyEscape, 0, "") ||
		waited < escTimeout {
		t.Fatalf(
			"a lone escape decoded to %#v after %v, want esc after %v",
			msg,
			waited,
			escTimeout,
		)
	}

	if _, err := w.WriteString("\x1b[27u\x1b[A"); err != nil {
		t.Fatal(err)
	}

	if msg := next(); msg != newKey(tea.KeyEscape, 0, "") {
		t.Fatalf("Kitty's escape decoded to %#v", msg)
	}

	if msg := next(); msg != newKey(tea.KeyUp, 0, "") {
		t.Fatalf("the arrow decoded to %#v", msg)
	}
}
