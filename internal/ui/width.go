package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text measurement. A terminal is a grid of cells, and characters are not all
// one cell: Chinese, Japanese, Korean and emoji take two, accents and joiners
// take none. Counting runes instead makes the input line wrap and garble.

const (
	zeroWidthJoiner   = '\u200d'
	emojiPresentation = '\ufe0f' // asks for the two-cell emoji form of the character before it
)

func runeWidth(r rune) int {
	switch {
	case r < 0x300:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case unicode.Is(wideRunes, r):
		return 2
	}
	return 1
}

// nextCluster measures the first visible character of rs, which must not be
// empty: how many runes it is made of, and how many cells it takes. A family
// emoji or a flag is several runes but one character on screen. Styling codes
// ("Esc [ … m"), found only in lanchat's own text, count as one empty character.
func nextCluster(rs []rune) (n, width int) {
	if rs[0] == esc {
		if m := slices.Index(rs, 'm'); m > 0 {
			return m + 1, 0
		}
	}
	n, width = 1, runeWidth(rs[0])
	if isRegional(rs[0]) {
		if len(rs) > 1 && isRegional(rs[1]) {
			n = 2
		}
		return n, 2
	}
	for n < len(rs) {
		r := rs[n]
		switch {
		case r == zeroWidthJoiner && n+1 < len(rs) && isPicture(rs[0]) && isPicture(rs[n+1]):
			n += 2 // joined emoji; in Indic scripts a joiner doesn't merge letters
		case r == emojiPresentation:
			width = 2
			n++
		case runeWidth(r) == 0, isSkinTone(r) && width == 2:
			n++
		default:
			return n, width
		}
	}
	return n, width
}

// continues reports whether rs[i] could belong to the character before it.
func continues(rs []rune, i int) bool {
	r := rs[i]
	return runeWidth(r) == 0 || isSkinTone(r) || isRegional(r) || rs[i-1] == zeroWidthJoiner
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
func isSkinTone(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }

// isPicture reports whether r may be part of a joined emoji.
func isPicture(r rune) bool { return unicode.In(r, unicode.So, unicode.Sm) }

// cells is how many terminal cells rs takes up.
func cells(rs []rune) int {
	total := 0
	for len(rs) > 0 {
		n, w := nextCluster(rs)
		total += w
		rs = rs[n:]
	}
	return total
}

// widest is the most cells that any terminal is likely to use for rs. Terminals
// disagree about newer characters: one that cannot join a family emoji shows
// each member, for example. Whoever writes a message chooses what is in it, so
// where text must not run past the edge, count on the worst.
func widest(rs []rune) int {
	total := 0
	for len(rs) > 0 {
		n, w := nextCluster(rs)
		sum := 0
		for _, r := range rs[:n] {
			switch {
			case rs[0] == esc: // styling
			case unicode.In(r, unicode.Mn, unicode.Me):
			case unicode.Is(unicode.Cf, r):
				sum++ // usually invisible, but some terminals show a blank
			case isRegional(r), !unicode.IsGraphic(r), unicode.Is(newlyWide, r):
				sum += 2 // half a flag, or wide only in terminals of some age
			default:
				sum += runeWidth(r)
			}
		}
		total += max(w, sum)
		rs = rs[n:]
	}
	return total
}

// newlyWide are the characters that Unicode 16 made two cells wide.
var newlyWide = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x2630, Hi: 0x2637, Stride: 1}, {Lo: 0x268a, Hi: 0x268f, Stride: 1}, {Lo: 0x4dc0, Hi: 0x4dff, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x1d300, Hi: 0x1d356, Stride: 1}, {Lo: 0x1d360, Hi: 0x1d376, Stride: 1}},
}

// fit shortens s to at most width cells, marking a cut with "…" so that two
// long names sharing a beginning don't silently look the same.
func fit(s string, width int) string {
	rs := []rune(s)
	if widest(rs) <= width {
		return s
	}
	end, used := 0, 0
	for end < len(rs) {
		n, _ := nextCluster(rs[end:])
		w := widest(rs[end : end+n])
		if used+w > width-1 {
			break
		}
		end += n
		used += w
	}
	return string(rs[:end]) + "…"
}

// wrapText splits text into lines at most width cells wide in any terminal, at
// spaces where it can. A link is never split, even when it is wider than the
// window: broken across lines it could not be clicked or copied.
func wrapText(text string, width int) []string {
	rs := []rune(text)
	links := make(map[int]urlUnit)
	for _, s := range findURLs(text) {
		start := utf8.RuneCountInString(text[:s.start])
		end := start + utf8.RuneCountInString(text[s.start:s.end])
		for end < len(rs) && strings.ContainsRune(`.,;:!?"')]}`, rs[end]) { // keep trailing punctuation with it
			end++
		}
		u := urlUnit{end: end, width: widest(rs[start:end])}
		if s.isImage {
			u.width += 1 + len(imageHint)
		}
		links[start] = u
	}

	var lines []string
	start, col, brk := 0, 0, 0 // brk is just past the last space on this line
	for i := 0; i < len(rs); {
		if rs[i] == ' ' { // spaces may hang over the edge, where they don't show
			i++
			col++
			brk = i
			continue
		}
		n, _ := nextCluster(rs[i:])
		w := widest(rs[i : i+n])
		if u, ok := links[i]; ok {
			n, w = u.end-i, u.width
		} else if w > width { // buried in invisible characters: take it apart
			n, w = 1, widest(rs[i:i+1])
		}
		if col+w > width && i > start {
			next := i
			if strings.Trim(string(rs[start:max(brk, start)]), " ") != "" {
				next = brk
			}
			if line := strings.TrimRight(string(rs[start:next]), " "); line != "" {
				lines = append(lines, line) // else only leading spaces: drop them
			}
			start, brk = next, next
			col = widest(rs[start:i])
			continue
		}
		col += w
		i += n
	}
	return append(lines, strings.TrimRight(string(rs[start:]), " "))
}

// urlUnit is a stretch of text wrapText must keep in one piece.
type urlUnit struct{ end, width int }
