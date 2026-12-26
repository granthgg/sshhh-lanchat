package chat

import (
	"strings"
	"unicode"

	"github.com/granthgg/sshhh-lanchat/internal/proto"
)

// Names are chosen by whoever joins, and nothing proves who that is. What can be
// done is to make sure a name shows what it is, and to notice two that look alike.

// notInNames are characters that show as blank space, and those that look like
// the bar between names and messages.
const notInNames = "\u115f\u1160\u2800\u3164\uffa0\U00013441\U00013442\U0001d159" +
	"|\u01c0\u2223\u2758\uff5c\uffe8"

// CleanNick makes a nickname safe to print and no longer than allowed. The
// result is empty unless it holds a letter, a digit or a symbol such as an
// emoji, so that something is always there to see.
func CleanNick(n string) string {
	n = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Z, r):
			return ' '
		case r == '\u200c' || r == '\u200d': // needed in Persian, Hindi and emoji
			return r
		case r == '\ufe0e' || r == '\ufe0f': // choose the look of some emoji
			return r
		case invisible(r), unicode.Is(unicode.Co, r), strings.ContainsRune(notInNames, r),
			r >= 0x2500 && r <= 0x259f: // lines and blocks
			return -1
		}
		return r
	}, proto.Sanitize(n))
	n = strings.Join(strings.Fields(n), " ")
	n = strings.TrimSpace(proto.ClampRunes(n, proto.MaxNickRunes))
	if !strings.ContainsFunc(n, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.So, r)
	}) {
		return ""
	}
	return n
}

// invisible reports whether r normally doesn't show at all.
func invisible(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// displayNick is CleanNick for a name off the wire, which must show something.
func displayNick(n string) string {
	if n = CleanNick(n); n == "" {
		return "?"
	}
	return n
}

// lookAlike reports whether two names are the same or easily taken for it.
func lookAlike(a, b string) bool {
	return strings.EqualFold(a, b) || skeleton(a) == skeleton(b)
}

// skeleton replaces letters by the Latin one they look like. It covers what a
// person would reach for to copy a name, not every script.
func skeleton(n string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 0xff01 && r <= 0xff5e: // full-width forms
			r -= 0xfee0
		case r >= 0x1d400 && r <= 0x1d6a3: // mathematical bold, sans-serif, …
			if r = (r - 0x1d400) % 52; r < 26 {
				r += 'A'
			} else {
				r += 'a' - 26
			}
		case invisible(r):
			return -1
		}
		if l, ok := latinTwin[r]; ok {
			return l
		}
		return unicode.ToLower(r)
	}, n)
}

// Each character of lookalikes resembles the one in the same place in latin.
const (
	lookalikes = "01I" + "АВЕЅІЈКМНОРСТУХ" + "аеорсухѕіјһԁԛԝк" + "ΑΒΕΖΗΙΚΜΝΟΡΤΥΧ" + "αικνορυ" + "ıɑɡℓ"
	latin      = "oll" + "abesljkmhopctyx" + "aeopcyxsijhdqwk" + "abezhlkmnoptyx" + "aikvopu" + "iagl"
)

var latinTwin = func() map[rune]rune {
	twins := make(map[rune]rune)
	for i, r := range []rune(lookalikes) {
		twins[r] = rune(latin[i])
	}
	return twins
}()
