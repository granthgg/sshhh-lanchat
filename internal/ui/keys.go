package ui

import (
	"strconv"
	"strings"
	"time"
)

// Decoding of what a terminal sends for each key. Plain keys are one rune, but
// arrows, function keys and pastes arrive as escape sequences, and they must
// be read to their end: anything left over would be typed into the message.

type keyCode int

const (
	keyRune    keyCode = iota // a character, or a control code such as Ctrl-U
	keyIgnored                // a key lanchat has no use for (Esc, F5, Page Up)
	keyUp
	keyDown
	keyLeft
	keyRight
	keyWordLeft
	keyWordRight
	keyHome
	keyEnd
	keyDelete
	keyPaste
)

// key is one decoded key press, or one whole paste.
type key struct {
	code keyCode
	r    rune   // keyRune only
	text string // keyPaste only
}

const (
	esc = 0x1b

	// escWait tells the Esc key apart from an escape sequence, whose bytes
	// arrive together. pasteWait only matters if a paste's end mark is lost.
	escWait   = 50 * time.Millisecond
	pasteWait = time.Second

	// maxPaste bounds the memory one paste can take; the input line accepts
	// far less.
	maxPaste = 1 << 16

	pasteStart = "200"
	pasteEnd   = "\x1b[201~"
)

// keyDecoder turns the runes a terminal sends into keys.
type keyDecoder struct{ in <-chan rune }

// next blocks for one key. ok is false once input has ended.
func (d keyDecoder) next() (k key, ok bool) {
	r, ok := <-d.in
	if !ok {
		return key{}, false
	}
	if r != esc {
		return key{r: r}, true
	}
	return d.escaped(), true
}

// escaped reads the key that starts with the Esc just read.
func (d keyDecoder) escaped() key {
	r, ok := d.within(escWait)
	alt := false
	for ok && r == esc { // some terminals send Option+arrow as Esc, arrow
		alt = true
		r, ok = d.within(escWait)
	}
	if !ok {
		return key{code: keyIgnored}
	}
	switch r {
	case '[':
		return d.sequence(alt)
	case 'O':
		if r, ok = d.within(escWait); ok && r == esc {
			return d.escaped() // that was Option+O, and now another key
		} else if ok {
			return key{code: movement(r, alt)}
		}
	case 'b':
		return key{code: keyWordLeft}
	case 'f':
		return key{code: keyWordRight}
	case 127, 8: // Option+Backspace deletes a word, like Ctrl-W
		return key{r: 23}
	}
	return key{code: keyIgnored}
}

// within waits a limited time for one more rune.
func (d keyDecoder) within(limit time.Duration) (rune, bool) {
	select {
	case r, ok := <-d.in:
		return r, ok
	case <-time.After(limit):
		return 0, false
	}
}

// sequence reads the rest of "Esc [ parameters final".
func (d keyDecoder) sequence(alt bool) key {
	var params strings.Builder
	for {
		r, ok := d.within(escWait)
		switch {
		case !ok:
			return key{code: keyIgnored}
		case r == esc:
			return d.escaped() // cut short by another key
		case r == '[' && params.Len() == 0: // F1 to F5 on the Linux console: Esc [ [ A
			d.within(escWait)
			return key{code: keyIgnored}
		case r < 0x20: // not part of any sequence: a real key, such as Ctrl-C
			return key{r: r}
		case r < 0x40:
			if params.Len() < 32 {
				params.WriteRune(r)
			}
			continue
		}
		number, modifier, _ := strings.Cut(params.String(), ";")
		if r != '~' {
			return key{code: movement(r, alt || byWord(modifier))}
		}
		switch number {
		case "1", "7":
			return key{code: keyHome}
		case "4", "8":
			return key{code: keyEnd}
		case "3":
			return key{code: keyDelete}
		case pasteStart:
			return key{code: keyPaste, text: d.paste()}
		}
		return key{code: keyIgnored}
	}
}

// paste collects text up to the terminal's end-of-paste mark.
func (d keyDecoder) paste() string {
	var text []rune
	keep := func(rs ...rune) {
		if len(text) < maxPaste {
			text = append(text, rs...)
		}
	}
	end := []rune(pasteEnd)
	matched := 0 // how much of the end mark has been seen
	for {
		r, ok := d.within(pasteWait)
		if !ok {
			return string(text)
		}
		if r != end[matched] {
			keep(end[:matched]...) // it was ordinary text after all
			matched = 0
		}
		if r != end[matched] {
			keep(r)
			continue
		}
		if matched++; matched == len(end) {
			return string(text)
		}
	}
}

// movement maps the final letter of an arrow, Home or End sequence.
func movement(final rune, word bool) keyCode {
	switch final {
	case 'A':
		return keyUp
	case 'B':
		return keyDown
	case 'C':
		if word {
			return keyWordRight
		}
		return keyRight
	case 'D':
		if word {
			return keyWordLeft
		}
		return keyLeft
	case 'H':
		return keyHome
	case 'F':
		return keyEnd
	}
	return keyIgnored
}

// byWord reports whether an arrow's modifier includes Option/Alt or Ctrl. The
// terminal sends 1 plus a bit mask: 1 Shift, 2 Alt, 4 Ctrl, 8 Cmd.
func byWord(modifier string) bool {
	n, err := strconv.Atoi(modifier)
	return err == nil && (n-1)&(2|4) != 0
}
