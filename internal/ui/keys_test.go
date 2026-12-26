package ui

import (
	"os"
	"strings"
	"testing"
)

func decode(input string) []key {
	in := make(chan rune, len(input)+1)
	for _, r := range input {
		in <- r
	}
	close(in)
	d := keyDecoder{in: in}
	var out []key
	for {
		k, ok := d.next()
		if !ok {
			return out
		}
		out = append(out, k)
	}
}

// Every sequence must be read to its end and no further: a leftover would be
// typed into the message, and reading on would swallow what comes next, which
// once froze the program on Ctrl+arrow.
func TestDecodeSequences(t *testing.T) {
	for seq, want := range map[string]keyCode{
		"\x1b[A": keyUp, "\x1b[B": keyDown, "\x1b[C": keyRight, "\x1b[D": keyLeft,
		"\x1bOA": keyUp, "\x1bOH": keyHome, "\x1b[H": keyHome, "\x1b[F": keyEnd,
		"\x1b[1~": keyHome, "\x1b[4~": keyEnd, "\x1b[3~": keyDelete,
		"\x1b[1;5D": keyWordLeft, "\x1b[1;5C": keyWordRight, // Ctrl
		"\x1b[1;3D": keyWordLeft, "\x1b[1;3C": keyWordRight, // Option
		"\x1b\x1b[D": keyWordLeft, "\x1bb": keyWordLeft, "\x1bf": keyWordRight,
		"\x1b[1;2D": keyLeft, "\x1b[1;2A": keyUp, // Shift
		"\x1b[5~": keyIgnored, "\x1b[6~": keyIgnored, "\x1b[15~": keyIgnored, // Page Up/Down, F5
		"\x1bOP": keyIgnored, "\x1b[Z": keyIgnored, "\x1b[I": keyIgnored, "\x1bx": keyIgnored,
		"\x1b[[A": keyIgnored, "\x1b[\x1b[A": keyUp, "\x1bO\x1b[D": keyLeft, // Linux console F1; cut short
	} {
		got := decode(seq + "x")
		if len(got) != 2 || got[0].code != want || got[1] != (key{r: 'x'}) {
			t.Errorf("%q then x = %+v, want code %d then x", seq, got, want)
		}
	}
	if got := decode("\x1b[1;\x03"); len(got) != 1 || got[0].r != 3 {
		t.Errorf("Ctrl-C inside a broken sequence = %+v, want Ctrl-C", got)
	}
}

// Esc on its own must not eat the letter typed after it.
func TestDecodeLoneEscape(t *testing.T) {
	in := make(chan rune, 1)
	d := keyDecoder{in: in}
	in <- esc
	if k, ok := d.next(); !ok || k.code != keyIgnored {
		t.Fatalf("Esc = %+v, %v", k, ok)
	}
	in <- 'h'
	if k, _ := d.next(); k != (key{r: 'h'}) {
		t.Fatalf("after Esc = %+v, want h", k)
	}
}

func TestDecodePaste(t *testing.T) {
	for _, text := range []string{"", "one\ntwo", "a\x1b[31mb", "tricky \x1b[201 end", "\x1b\x1b[20", strings.Repeat("x", 500)} {
		got := decode("\x1b[200~" + text + pasteEnd + "x")
		if len(got) != 2 || got[0] != (key{code: keyPaste, text: text}) || got[1].r != 'x' {
			t.Errorf("paste %q = %+v", text, got)
		}
	}
	if got := decode("\x1b[200~" + strings.Repeat("y", maxPaste+99) + pasteEnd + "x"); len(got) != 2 || len(got[0].text) > maxPaste+len(pasteEnd) {
		t.Errorf("an oversized paste was not bounded")
	}
}

// rawTestUI draws like a real 80-column terminal, into a file.
func rawTestUI(t *testing.T, o Options) (*UI, func() string) {
	t.Helper()
	u := newTestUI(t)
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	u.raw, u.out, u.self, u.color, u.logStyle = true, f, o.Self, o.Color, o.LogStyle
	return u, func() string {
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func typeKeys(u *UI, input string) {
	for _, k := range decode(input) {
		u.press(k)
	}
}

func TestEditing(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"hello world\x1b[1;5DXY", "hello XYworld"},
		{"one two\x1bb\x1bb1", "1one two"},
		{"one two\x01\x1bf!", "one! two"},
		{"one two\x1b\x7fx", "one x"},
		{"abc\x1b[D\x1b[D\x0b", "a"},
		{"abc\x01\x04", "bc"},
		{"abc\x01\x1b[3~", "bc"},
		{"hi 👍🏽\x7f!", "hi !"},                    // an emoji goes in one press
		{"👨‍👩‍👧 🇮🇳🇯🇵\x7f\x1b[D\x1b[D\x7f", " 🇮🇳"}, // joined emoji, flags in pairs
		{"नि\x7f", "न"},                           // but only the last mark of a letter
		{"draft\x1b[A\x1b[B!", "draft!"},          // no history yet
	} {
		u, _ := rawTestUI(t, Options{})
		typeKeys(u, tc.input)
		if got := string(u.buf); got != tc.want {
			t.Errorf("typing %q = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestHistoryKeepsDraft(t *testing.T) {
	u, _ := rawTestUI(t, Options{})
	typeKeys(u, "sent\rhalf written\x1b[A")
	if got := string(u.buf); got != "sent" {
		t.Fatalf("Up = %q, want the sent line", got)
	}
	typeKeys(u, "\x1b[B")
	if got := string(u.buf); got != "half written" {
		t.Fatalf("Down = %q, want the unsent line back", got)
	}
}

// Pasting never sends. Enter sends the lines in one go, for the caller to split.
func TestPasteWaitsForEnter(t *testing.T) {
	u, _ := rawTestUI(t, Options{})
	typeKeys(u, "\x1b[200~\tone\r\ntwo\rthree\n\n"+pasteEnd)
	if len(u.Lines) != 0 {
		t.Fatal("a paste was sent without Enter")
	}
	typeKeys(u, "\r")
	if got, want := <-u.Lines, "    one\ntwo\nthree"; got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}

	typeKeys(u, "\x1b[200~"+strings.Repeat("a\n", maxInputLines*2)+pasteEnd)
	if got := strings.Count(string(u.buf), "\n") + 1; got != maxInputLines {
		t.Errorf("kept %d lines, want %d", got, maxInputLines)
	}
	typeKeys(u, "\x15\x1b[200~"+strings.Repeat("a", maxInput*2)+pasteEnd+"b")
	if len(u.buf) != maxInput {
		t.Errorf("kept %d characters, want %d", len(u.buf), maxInput)
	}
}

// The boss key: any key but the scroll wheel's arrows restores, and the whole
// key is used up.
func TestBossKeys(t *testing.T) {
	u, out := rawTestUI(t, Options{})
	u.ToggleBoss()
	if !strings.Contains(out(), altScreenOn) {
		t.Error("the decoy is not on the alternate screen, so scrolling up would show the chat")
	}
	before := len(out())
	u.draw()
	if len(out()) != before {
		t.Error("the input line was drawn over the decoy")
	}
	u.Restore() // not our terminal: must be harmless
	u.ToggleBoss()
	if !strings.Contains(out(), altScreenOff) {
		t.Error("the chat screen was not brought back")
	}
}
