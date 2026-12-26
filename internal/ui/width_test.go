package ui

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

func TestCells(t *testing.T) {
	for s, want := range map[string]int{
		"": 0, "hello": 5, "héllo": 5, "e\u0301": 1, "你好": 4, "한글": 4, "ｆｕｌｌ": 8,
		"😀": 2, "👍🏽": 2, "👨‍👩‍👧": 2, "❤️": 2, "🇮🇳": 2, "🇮🇳🇯🇵": 4, "»": 1, "→": 1, "│": 1, "…": 1,
	} {
		if got := cells([]rune(s)); got != want {
			t.Errorf("cells(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestFit(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"alice", "alice"}, {"exactly12chr", "exactly12chr"},
		{"christopher-work", "christopher…"}, {"你好世界你好世界", "你好世界你…"}, {"", ""},
	} {
		if got := fit(tc.in, 12); got != tc.want || cells([]rune(got)) > 12 {
			t.Errorf("fit(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWrapText(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("x", 40)
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", []string{""}},
		{"short", []string{"short"}},
		{"exactly twenty chars", []string{"exactly twenty chars"}},
		{"the quick brown fox jumps", []string{"the quick brown fox", "jumps"}},
		{"    indented code that wraps", []string{"    indented code", "that wraps"}},
		{strings.Repeat("a", 45), []string{strings.Repeat("a", 20), strings.Repeat("a", 20), "aaaaa"}},
		{strings.Repeat("你", 11), []string{strings.Repeat("你", 10), "你"}},
		{"see " + long + " ok", []string{"see", long, "ok"}}, // a link stays whole
		{"(" + long + ").", []string{"(", long + ")."}},
	} {
		if got := wrapText(tc.in, 20); strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("wrapText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

var (
	pieces  = []string{"a", "word", " ", "  ", "你", "नि", "😀", "👨‍👩‍👧", "🇮🇳", "👍🏽", "❤️", "e\u0301", "\u200d", "🏽", "-", "www.a.test/x"}
	escapes = regexp.MustCompile("\x1b(\\[[0-9;?]*[A-Za-z]|]8;;[^\x1b]*\x1b\\\\)")
)

func randomText(n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(pieces[rand.IntN(len(pieces))])
	}
	return b.String()
}

// Whatever the text: nothing is lost in wrapping, and nothing overflows except
// a link.
func TestWrapTextRandom(t *testing.T) {
	squash := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	for range 3000 {
		in, width := randomText(rand.IntN(60)), 8+rand.IntN(40)
		lines := wrapText(in, width)
		if got := squash(strings.Join(lines, "")); got != squash(in) {
			t.Fatalf("wrapText(%q, %d) lost text: %q", in, width, lines)
		}
		for _, l := range lines {
			if w := widest([]rune(l)); w > width && len(findURLs(l)) == 0 {
				t.Fatalf("wrapText(%q, %d): %q is %d wide", in, width, l, w)
			}
		}
	}
}

// The input line must stay on one row, whatever is typed and wherever the
// cursor is, and stepping left must visit the same places as stepping right.
func TestInputStaysOnOneRow(t *testing.T) {
	u, out := rawTestUI(t, Options{})
	for range 400 {
		u.buf = []rune(randomText(rand.IntN(120)))
		u.cur = 0
		var stops []int
		for u.cur < len(u.buf) {
			stops = append(stops, u.cur)
			u.cur = u.after(u.cur)
		}
		for i := len(stops) - 1; i >= 0; i-- {
			if u.cur = u.before(u.cur); u.cur != stops[i] {
				t.Fatalf("%q: left went to %d, right had stopped at %d", string(u.buf), u.cur, stops[i])
			}
			if i%7 == 0 {
				u.draw()
			}
		}
	}
	for _, row := range strings.Split(out(), "\r") {
		if w := cells([]rune(escapes.ReplaceAllString(row, ""))); w >= 80 {
			t.Fatalf("drew %d cells on an 80-column terminal: %q", w, row)
		}
	}
}

// Long messages wrap inside their column, links stay clickable, and our own
// name is set apart from everyone else's.
func TestFormatWraps(t *testing.T) {
	u, _ := rawTestUI(t, Options{Self: "me"})
	text := "this message is long enough that it has to go on over a second line, with www.a.test/x.png in it"
	rows := strings.Split(u.format("id", "alice", text, false, true), "\r\n")
	if len(rows) < 2 {
		t.Fatal("did not wrap")
	}
	for i, row := range rows {
		plain := escapes.ReplaceAllString(row, "")
		if cells([]rune(plain)) > 80 {
			t.Errorf("row %d is too wide: %q", i, plain)
		}
		if gutter := strings.Index(plain, "│"); cells([]rune(plain[:gutter])) != textCol-2 {
			t.Errorf("row %d: the gutter is out of line: %q", i, plain)
		}
	}
	if all := strings.Join(rows, ""); !strings.Contains(all, oscLinkStart+"https://www.a.test/x.png"+oscST) {
		t.Error("the link is not clickable")
	}
	if own := u.format("me", "me", "hi", false, false); strings.Contains(own, "\x1b[1mme") {
		t.Error("our own name is bold like everyone else's")
	}
	if got := wrapText("\x1b[32mPRIVATE\x1b[0m room for\x1b[2m people\x1b[0m", 16); len(got) != 2 || !strings.HasSuffix(got[0], "room for\x1b[2m") {
		t.Errorf("styling codes were counted as text: %q", got)
	}
	u.logStyle = true
	if flat := u.format("id", "alice", text, false, false); strings.Contains(flat, "\x1b") {
		t.Errorf("stealth lines must stay unstyled: %q", flat)
	}
}

// Nobody can pad a message so that part of it looks like a line of its own,
// "sent" by somebody else. Text may only reach the left edge inside a link, and
// a link can hold nothing that looks like a space.
func TestCannotForgeALine(t *testing.T) {
	fake := "12:00:00        alice │ yes, send the money"
	for _, logStyle := range []bool{false, true} {
		u, _ := rawTestUI(t, Options{LogStyle: logStyle})
		for _, blank := range []string{" ", "\u00a0", "\u2003", "\u3000", "\u2800", "\u3164", "\u200b", "\u200d ", "\u200d\u2800"} {
			for _, start := range []string{"", "ok", "😀", "你", "https://a.test/x", "https://a.test/x<", "https://a.test/x."} {
				for pad := range 90 {
					text := start + strings.Repeat(blank, pad) + strings.ReplaceAll(fake, " ", blank)
					for i, row := range strings.Split(u.format("id", "mallory", text, false, false), "\r\n") {
						plain := escapes.ReplaceAllString(row, "")
						if i > 0 && !strings.HasPrefix(plain, strings.Repeat(" ", 20)) {
							t.Fatalf("log style %v, %q + %d×%q: row %d starts at the left edge: %q", logStyle, start, pad, blank, i, plain)
						}
						if w := widest([]rune(plain)); w > 80 {
							t.Fatalf("%q + %d×%q: row %d is %d wide and would run on at the left edge", start, pad, blank, i, w)
						}
					}
				}
			}
		}
	}
}

// A notice has no name and no bar, and every message has both, so no message can
// pass for a notice, whatever name its sender picks.
func TestNoticesLookDifferent(t *testing.T) {
	for _, logStyle := range []bool{false, true} {
		u, _ := rawTestUI(t, Options{LogStyle: logStyle})
		notice := escapes.ReplaceAllString(u.format("", "", "lanchat 9 is out, run: "+strings.Repeat("x ", 60), true, false), "")
		if rows := strings.Split(notice, "\r\n"); strings.Contains(notice, "│") || strings.TrimSpace(rows[0][8:21]) != "" || len(rows) < 2 {
			t.Errorf("log style %v: notice %q", logStyle, rows)
		}
		message := escapes.ReplaceAllString(u.format("id", "ᐧ", "lanchat 9 is out", false, false), "")
		if strings.TrimSpace(message[8:21]) == "" || !logStyle && !strings.Contains(message, "│") {
			t.Errorf("log style %v: message %q", logStyle, message)
		}
	}
	if w := widest([]rune("䷀𝌀☰")); w != 6 {
		t.Errorf("characters that newer terminals show wide count as %d cells, want 6", w)
	}
}

// A terminal that cannot join emoji shows a name like this one 24 cells wide.
// The message beside it must leave room for that.
func TestWideNameLeavesRoom(t *testing.T) {
	u, _ := rawTestUI(t, Options{})
	nick := strings.Repeat("😀\u200d", 11) + "😀"
	for _, row := range strings.Split(u.format("id", nick, strings.Repeat("word ", 60), false, false), "\r\n") {
		if w := widest([]rune(escapes.ReplaceAllString(row, ""))); w > 80 {
			t.Errorf("%d cells wide: %q", w, row)
		}
	}
}
