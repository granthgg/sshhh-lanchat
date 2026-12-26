// Package ui owns the terminal: a small raw-mode line editor and a thread-safe
// printer, plus the boss-key decoy screen.
package ui

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/granthgg/sshhh-lanchat/internal/proto"
)

// UI runs a tiny line editor in raw mode so that messages arriving
// asynchronously never land in the middle of what you are typing: incoming
// lines are printed above a fixed input line, which is then redrawn. All writes
// to the terminal go through one mutex, so the reader goroutine (key input) and
// the network goroutine (incoming messages) can never interleave their output.
//
// If stdin is not a terminal (piped input, CI, tests), it degrades to plain
// line-buffered mode with no cursor control.
type UI struct {
	mu       sync.Mutex
	out      *os.File
	in       *bufio.Reader
	fd       int
	raw      bool
	oldState *term.State
	color    bool
	logStyle bool // stealth: flat unstyled lines that read as log output
	bell     bool // ring the terminal bell when a line asks for it (mentions)
	prompt   string
	self     string // our own speaker key; our lines are set in a lighter weight

	buf     []rune // current input line; '\n' separates the lines of a paste
	cur     int    // cursor position within buf
	history [][]rune
	histPos int    // index into history while browsing; == len(history) when not
	draft   []rune // the unsent line, set aside while browsing history

	hidden        bool     // boss-mode: incoming messages are held, not shown
	hiddenBuf     []string // lines held while hidden, replayed on restore
	hiddenDropped int      // lines beyond the buffer cap, oldest first

	// lastLink is the most recent URL shown in a chat line, opened by
	// /open or Ctrl-O. Written from the format path, read from input; mu-guarded.
	lastLink string

	// Speaker colors (-color): each speaker key (sender instance id) holds
	// one palette slot for as long as they're present, so two people never
	// share a color while free slots remain — even two people using the same
	// nickname. Guarded by mu.
	colorAssign map[string]int // key → ANSI color code
	colorUse    map[int]int    // ANSI color code → current holders

	// Tab-completion session state; owned by the Run goroutine.
	compActive bool
	compCands  []string
	compIdx    int
	compStart  int // rune index where the completed word begins
	compEnd    int // rune index just past the inserted completion
	compSuffix string

	// Completer, when set, returns completion candidates for the word before
	// the cursor. lineStart reports whether the word begins the line. Set it
	// before Run.
	Completer func(word string, lineStart bool) []string

	// Lines delivers completed input lines to the main loop. Run closes it
	// when input ends.
	Lines chan string
}

// Interrupt is what Lines delivers for Ctrl-C, which nobody can type as text.
const Interrupt = "\x03"

// Options configures New.
type Options struct {
	Prompt   string
	Color    bool   // colorize nicknames
	LogStyle bool   // stealth: flat unstyled lines that read as log output
	Bell     bool   // ring the terminal bell on bell-flagged lines
	Self     string // the speaker key of our own messages
}

// New returns a UI bound to stdin/stdout. If stdin is a terminal it switches
// to raw mode; otherwise it stays in line-buffered mode.
func New(o Options) *UI {
	u := &UI{
		out:         os.Stdout,
		in:          bufio.NewReader(os.Stdin),
		fd:          int(os.Stdin.Fd()),
		color:       o.Color,
		logStyle:    o.LogStyle,
		bell:        o.Bell,
		prompt:      o.Prompt,
		self:        o.Self,
		colorAssign: make(map[string]int),
		colorUse:    make(map[int]int),
		Lines:       make(chan string, 16),
	}
	u.histPos = 0
	if term.IsTerminal(u.fd) {
		if st, err := term.MakeRaw(u.fd); err == nil {
			u.raw = true
			u.oldState = st
			fmt.Fprint(u.out, bracketedPasteOn)
		}
	}
	return u
}

// Terminal modes. With bracketed paste on, the terminal marks where pasted
// text begins and ends, so its line breaks can be told from the Enter key. The
// alternate screen is a second, blank screen without scrollback.
const (
	bracketedPasteOn  = "\x1b[?2004h"
	bracketedPasteOff = "\x1b[?2004l"
	altScreenOn       = "\x1b[?1049h"
	altScreenOff      = "\x1b[?1049l"
	clearScreen       = "\x1b[2J\x1b[H"
	clearLine         = "\r\x1b[K"
)

// Restore puts the terminal back the way we found it. Safe to call twice and
// from any goroutine.
func (u *UI) Restore() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.raw && u.oldState != nil {
		if u.hidden {
			fmt.Fprint(u.out, clearScreen, altScreenOff)
		}
		fmt.Fprint(u.out, clearLine, bracketedPasteOff)
		_ = term.Restore(u.fd, u.oldState)
		u.oldState = nil
	}
}

// ---- output ----------------------------------------------------------------

// hiddenBufCap bounds how many lines boss mode holds for replay. Beyond it the
// oldest lines are dropped (and counted), so an hours-long hide can't grow
// memory without limit. Everything stays in memory only — never on disk.
const hiddenBufCap = 500

// emit prints one finished display line above the input line. In boss mode
// nothing may appear over the decoy screen, so the line is held (bounded) and
// replayed when the user comes back. bell asks for a terminal bell with the
// line — suppressed while hidden, since a beep would give the user away.
func (u *UI) emit(line string, bell bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.hidden {
		if len(u.hiddenBuf) >= hiddenBufCap {
			u.hiddenBuf = u.hiddenBuf[1:]
			u.hiddenDropped++
		}
		u.hiddenBuf = append(u.hiddenBuf, line)
		return
	}
	if bell && u.bell && u.raw {
		line += "\a"
	}
	if !u.raw {
		fmt.Fprintln(u.out, line)
		return
	}
	fmt.Fprint(u.out, clearLine, line, "\r\n")
	u.drawLocked()
}

// drawLocked repaints the input line and positions the cursor. Caller holds mu.
//
// The input is windowed to the terminal width so it can never wrap: a wrapped
// input line would break the redraw ("\r" only returns to the start of the
// last physical row) and garble the screen on every keystroke. When the line
// outgrows the window, the view scrolls so the cursor stays visible — the
// same behavior as readline.
func (u *UI) drawLocked() {
	if !u.raw || u.hidden {
		return
	}
	avail := max(u.termWidth()-cells([]rune(u.prompt))-1, 8)

	// Walk back from the cursor, then forward, for as much as fits.
	start, used := u.cur, 0
	for start > 0 {
		prev := u.before(start)
		w := cells(u.buf[prev:start])
		if used+w > avail {
			break
		}
		start, used = prev, used+w
	}
	end := u.cur
	for end < len(u.buf) {
		n, w := nextCluster(u.buf[end:])
		if used+w > avail {
			break
		}
		end, used = end+n, used+w
	}

	line := clearLine + u.prompt + showBreaks(u.buf[start:end])
	if u.cur < end {
		// Retype the part before the cursor rather than step back over the
		// part after it: terminals disagree on how wide some emoji are, and
		// this way the cursor lands right whatever this one thinks.
		line += "\r" + u.prompt + showBreaks(u.buf[start:u.cur])
	}
	fmt.Fprint(u.out, line)
}

// showBreaks renders input text, with a mark where a pasted line break is.
func showBreaks(rs []rune) string {
	return strings.ReplaceAll(string(rs), "\n", dimOn+"↵"+dimOff)
}

// before returns where the visible character that ends at pos begins.
func (u *UI) before(pos int) int {
	i := pos - 1
	for i > 0 && continues(u.buf, i) {
		i--
	}
	for { // more than one only in a run of flags, which pair up from the left
		n, _ := nextCluster(u.buf[i:pos])
		if i+n >= pos {
			return i
		}
		i += n
	}
}

// termWidth returns the current terminal width, defaulting to 80 when it
// cannot be determined. Queried per redraw, so window resizes self-correct on
// the next keystroke or message.
func (u *UI) termWidth() int {
	// Windows only knows the size of the output. The input is for output that
	// goes through another program, such as tee.
	for _, fd := range []int{int(u.out.Fd()), u.fd} {
		if w, _, err := term.GetSize(fd); err == nil && w > 0 {
			return w
		}
	}
	return 80
}

func (u *UI) draw() {
	u.mu.Lock()
	u.drawLocked()
	u.mu.Unlock()
}

// ---- display lines ---------------------------------------------------------

// Plain prints one line verbatim, with no timestamp or name column. The
// startup banner uses it; chat traffic never does.
func (u *UI) Plain(line string) {
	u.emit(line, false)
}

// Block prints lead followed by text, wrapping text to the window beside lead.
// Like Plain, it is for the start screen, and both may be styled.
func (u *UI) Block(lead, text string) {
	if u.raw {
		indent := cells([]rune(lead))
		text = strings.Join(wrapText(text, max(u.termWidth()-indent, minTextCols)), "\r\n"+strings.Repeat(" ", indent))
	}
	u.emit(lead+text, false)
}

// Interactive reports whether the UI drives a real terminal in raw mode
// (false when input is piped, in CI, or under tests). Callers use it to skip
// ANSI styling when the output may be captured as plain text.
func (u *UI) Interactive() bool { return u.raw }

// Width returns the terminal width, or 80 when it cannot be determined.
func (u *UI) Width() int {
	if u.raw {
		return u.termWidth()
	}
	return 80
}

// Chat prints a chat line from nick. key identifies the speaker for color
// assignment — the sender's instance id, not the nick, since nicknames are
// neither unique nor stable. mention bolds the message (it names the user);
// bell asks for the terminal bell, which is what a backgrounded terminal
// surfaces as a Dock badge / bounce (macOS) or taskbar flash (Windows) — the
// "you have a message" signal when the window isn't visible.
func (u *UI) Chat(key, nick, text string, mention, bell bool) {
	u.emit(u.format(key, nick, text, false, mention), bell)
}

// Action prints an emote, e.g. "* alice waves". key, mention and bell behave
// as in Chat; the * marker takes the speaker's color.
func (u *UI) Action(key, nick, text string, mention, bell bool) {
	u.emit(u.format(key, "*", nick+" "+text, false, mention), bell)
}

// System prints a system notice.
func (u *UI) System(text string) {
	u.emit(u.format("", "", text, true, false), false)
}

const maxColored = 1000

// nickCol is the fixed display width of the name column.
const nickCol = 12

// Message text starts after the time, the name column and the gutter (which log
// style leaves out). Long messages wrap to stay right of that point. Besides
// reading better, it is a safeguard: text that ran on at the left edge could be
// padded to look like a separate message from somebody else.
const (
	textCol     = 8 + 1 + nickCol + 3
	logTextCol  = 8 + 1 + nickCol + 2
	minTextCols = 10
)

// layout splits text at its line breaks and wraps it to a column starting at
// col. Captured output is not wrapped.
func (u *UI) layout(text string, col int) []string {
	lines := strings.Split(text, "\n")
	if !u.raw {
		return lines
	}
	var wrapped []string
	for _, l := range lines {
		wrapped = append(wrapped, wrapText(l, max(u.termWidth()-col, minTextCols))...)
	}
	return wrapped
}

// format lays out one display line.
//
// Decorated mode (the default) separates metadata from content so names read
// at a glance even without -color: the timestamp is dimmed, the nick is
// right-aligned into a fixed column and emphasized (bold, or the speaker's
// assigned color with -color), and a dim │ gutter runs between names and
// messages, forming a clean vertical seam down the screen. System notices are
// dimmed whole so real chat stands out; mention-flagged messages are bolded
// so lines that name the user stand out further. Notices have neither a name nor
// the │, which every message has, so nobody can make a message look like one. Long messages wrap inside
// their column. Log style (stealth) keeps the unstyled layout that passes for
// logger output.
//
// A system notice may contain line breaks; no other text ever does, because
// proto.Sanitize removes them.
//
// Callers must not hold mu for non-system lines: color assignment locks it.
func (u *UI) format(key, nick, text string, system, mention bool) string {
	ts := time.Now().Format("15:04:05")
	name := fit(nick, nickCol)
	pad := strings.Repeat(" ", nickCol-cells([]rune(name)))
	// How much further right the text starts on a terminal that shows this name
	// wider than expected. Zero but for joined emoji and the like.
	extra := widest([]rune(name)) - cells([]rune(name))
	if u.logStyle {
		// A colon plays the part of the │: names have one, notices don't.
		colon := ":"
		if system || nick == "*" {
			colon = " "
		}
		return ts + " " + name + colon + pad + " " +
			strings.Join(u.layout(text, logTextCol+extra), lineEnd(u.raw)+strings.Repeat(" ", logTextCol))
	}

	lines := u.layout(text, textCol+extra)
	blank := strings.Repeat(" ", textCol-2)
	if system {
		for i, l := range lines {
			lead := strings.Repeat(" ", textCol)
			if i == 0 {
				lead = ts + lead[len(ts):]
			}
			lines[i] = u.sgr("2", lead+l)
		}
		return strings.Join(lines, lineEnd(u.raw))
	}

	styled := name
	if u.color {
		styled = u.sgr(strconv.Itoa(u.colorFor(key, nick)), name)
	} else if key != u.self {
		styled = u.sgr("1", name)
	}
	// Linkify only on a real terminal, so captured/piped output stays plain
	// (same contract as sgr). Runs after the body is sanitized upstream, so
	// the OSC 8 escapes are generated locally, never carried on the wire.
	if u.raw {
		if spans := findURLs(text); len(spans) > 0 {
			u.setLastLink(spans[len(spans)-1].href)
		}
		for i, l := range lines {
			lines[i] = renderLinkSpans(l, findURLs(l)) // wrapping never splits a link
		}
	}
	for i, l := range lines {
		if mention {
			l = u.sgr("1", l)
		}
		lead := u.sgr("2", blank+"│")
		if i == 0 {
			lead = u.sgr("2", ts) + " " + pad + styled + " " + u.sgr("2", "│")
		}
		lines[i] = lead + " " + l
	}
	return strings.Join(lines, lineEnd(u.raw))
}

// sgr wraps text in an ANSI SGR attribute when driving a real terminal, and
// leaves it untouched when output is piped, so captured text stays plain.
func (u *UI) sgr(code, t string) string {
	if !u.raw {
		return t
	}
	return "\x1b[" + code + "m" + t + "\x1b[0m"
}

// palette is the set of ANSI colors handed out to speakers in -color mode:
// the six standard colors and their bright variants (dim codes are reserved
// for the UI's own metadata styling).
var palette = [...]int{31, 32, 33, 34, 35, 36, 91, 92, 93, 94, 95, 96}

// colorFor returns the color for one speaker. A speaker keeps their first
// assignment for as long as they hold a slot — keyed by instance id, so a
// /nick rename keeps a person's color and two people sharing a nickname still
// look different. A new speaker prefers the hash of their nick (colors agree
// across machines when there's no contention, and match pre-registry builds),
// takes the nearest free slot after it when the preferred one is held, and
// only when every slot is occupied shares the least-crowded one.
//
// Beyond maxColored speakers, more than a real room has, new ones are not
// remembered, so that inventing speakers can't use up memory.
func (u *UI) colorFor(key, nick string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	if c, ok := u.colorAssign[key]; ok {
		return c
	}
	start := hashIdx(nick)
	if len(u.colorAssign) >= maxColored {
		return palette[start]
	}
	best, bestUse := start, int(^uint(0)>>1)
	for i := range palette {
		idx := (start + i) % len(palette)
		use := u.colorUse[palette[idx]]
		if use == 0 {
			best = idx
			break
		}
		if use < bestUse {
			best, bestUse = idx, use
		}
	}
	c := palette[best]
	u.colorAssign[key] = c
	u.colorUse[c]++
	return c
}

// ForgetColor releases the color slot held by key (the peer left), freeing it
// for the next joiner. Lines already on screen keep the color they were
// printed with; if the same peer somehow speaks again they are simply
// re-assigned.
func (u *UI) ForgetColor(key string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if c, ok := u.colorAssign[key]; ok {
		delete(u.colorAssign, key)
		if u.colorUse[c] > 1 {
			u.colorUse[c]--
		} else {
			delete(u.colorUse, c)
		}
	}
}

// ---- links -----------------------------------------------------------------

// setLastLink records href as the target for /open and Ctrl-O. Called from the
// format path (no lock held there), so it takes mu itself.
func (u *UI) setLastLink(href string) {
	u.mu.Lock()
	u.lastLink = href
	u.mu.Unlock()
}

// OpenLastLink launches the most recently shown chat link in the default
// browser, and says what happened. Only http and https links are ever opened.
func (u *UI) OpenLastLink() {
	u.mu.Lock()
	link := u.lastLink
	u.mu.Unlock()
	url, ok := openableURL(link)
	switch {
	case !ok:
		u.System("no link yet: Ctrl-O or /open opens the last one shared")
	case openBrowser(url) != nil:
		u.System("couldn't open a browser here. The link is " + url)
	default:
		u.System("opening " + url)
	}
}

// hashIdx maps a nickname to its preferred palette slot (FNV-1a — the same
// mapping colors used before the per-speaker registry existed).
func hashIdx(s string) int {
	var h uint32 = 2166136261
	for _, c := range s {
		h = (h ^ uint32(c)) * 16777619
	}
	return int(h % uint32(len(palette)))
}

// ---- boss mode -------------------------------------------------------------

// ToggleBoss hides the chat behind the decoy build output, or restores it.
// Restoring replays every line that arrived while hidden (from the bounded
// in-memory buffer), so a quick Ctrl-B no longer costs you the conversation.
//
// The decoy goes on the alternate screen, which keeps the chat out of reach of
// scrolling and brings it back as it was. Clearing before switching back covers
// the few terminals that have only one screen.
func (u *UI) ToggleBoss() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.hidden {
		u.hidden = true
		u.hiddenBuf = nil
		u.hiddenDropped = 0
		if u.raw {
			fmt.Fprint(u.out, altScreenOn)
		}
		fmt.Fprint(u.out, clearScreen)
		printDecoy(u.out, u.raw)
		return
	}
	u.hidden = false
	fmt.Fprint(u.out, clearScreen)
	if u.raw {
		fmt.Fprint(u.out, altScreenOff, clearLine)
	}
	end := lineEnd(u.raw)
	if n := len(u.hiddenBuf); n > 0 {
		note := "while you were hidden:"
		if u.hiddenDropped > 0 {
			note = fmt.Sprintf("while you were hidden (the last %d of %d lines):", n, n+u.hiddenDropped)
		}
		// System line: safe to format while holding mu (no color assignment).
		fmt.Fprint(u.out, u.format("", "", note, true, false), end)
		for _, line := range u.hiddenBuf {
			fmt.Fprint(u.out, line, end)
		}
	}
	u.hiddenBuf = nil
	u.hiddenDropped = 0
	u.drawLocked()
}

// ---- input -----------------------------------------------------------------

// Run reads input until EOF/quit and delivers completed lines on u.Lines, which
// it closes when input ends.
func (u *UI) Run() {
	defer close(u.Lines)
	if !u.raw {
		sc := bufio.NewScanner(u.in)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			u.Lines <- strings.TrimRight(sc.Text(), "\r\n")
		}
		return
	}

	u.draw()
	runes := make(chan rune, 1024)
	go u.readRunes(runes)
	keys := keyDecoder{in: runes}
	for {
		k, ok := keys.next()
		if !ok {
			return
		}
		// While hidden, a key restores the screen and does nothing else.
		// Arrows don't count: many terminals send them for the scroll wheel,
		// and brushing that must not bring the chat back.
		if u.isHidden() {
			if k.code != keyUp && k.code != keyDown {
				u.ToggleBoss()
			}
			continue
		}
		if quit := u.press(k); quit {
			if k.r == 3 {
				u.Lines <- Interrupt
			} else {
				u.Lines <- "/quit"
			}
			return
		}
	}
}

// readRunes feeds terminal input to the key decoder until input ends.
func (u *UI) readRunes(out chan<- rune) {
	defer close(out)
	for {
		r, _, err := u.in.ReadRune()
		if err != nil {
			return
		}
		out <- r
	}
}

// press acts on one key; it returns true to quit.
func (u *UI) press(k key) (quit bool) {
	// Anything but another Tab ends a completion-cycling session.
	if k.code != keyRune || k.r != '\t' {
		u.compActive = false
	}
	switch k.code {
	case keyUp:
		u.historyPrev()
	case keyDown:
		u.historyNext()
	case keyLeft:
		u.edit(func() {
			if u.cur > 0 {
				u.cur = u.before(u.cur)
			}
		})
	case keyRight:
		u.edit(func() { u.cur = u.after(u.cur) })
	case keyWordLeft:
		u.edit(func() { u.cur = u.wordStart(u.cur) })
	case keyWordRight:
		u.edit(func() { u.cur = u.wordEnd(u.cur) })
	case keyHome:
		u.edit(func() { u.cur = 0 })
	case keyEnd:
		u.edit(func() { u.cur = len(u.buf) })
	case keyDelete:
		u.edit(func() { u.cut(u.cur, u.after(u.cur)) })
	case keyPaste:
		u.paste(k.text)
	case keyRune:
		return u.pressRune(k.r)
	}
	return false
}

func (u *UI) pressRune(r rune) (quit bool) {
	switch r {
	case '\t':
		u.complete()
	case '\r', '\n':
		u.commit()
	case 3: // Ctrl-C
		return true
	case 4: // Ctrl-D quits on an empty line, and otherwise deletes forward
		if len(u.buf) == 0 {
			return true
		}
		u.edit(func() { u.cut(u.cur, u.after(u.cur)) })
	case 127, 8: // Backspace
		u.edit(u.backspace)
	case 21: // Ctrl-U — clear line
		u.edit(func() { u.cut(0, len(u.buf)) })
	case 11: // Ctrl-K — clear from the cursor to the end
		u.edit(func() { u.cut(u.cur, len(u.buf)) })
	case 23: // Ctrl-W — delete previous word
		u.edit(func() { u.cut(u.wordStart(u.cur), u.cur) })
	case 12: // Ctrl-L — clear screen
		u.ClearScreen()
	case 2: // Ctrl-B — instant boss key
		u.ToggleBoss()
	case 15: // Ctrl-O — open the most recent link
		u.OpenLastLink()
	case 1: // Ctrl-A — home
		u.edit(func() { u.cur = 0 })
	case 5: // Ctrl-E — end
		u.edit(func() { u.cur = len(u.buf) })
	default:
		if r >= 0x20 && r != 0x7f {
			u.edit(func() { u.insert([]rune{r}) })
		}
	}
	return false
}

func (u *UI) isHidden() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hidden
}

// Limits that keep a long-lived session, or a stray paste, from growing without
// bound. Input longer than one message is split when it is sent.
const (
	maxHistory    = 200
	maxInput      = 4000 // characters on the input line
	maxInputLines = 100  // lines in one paste
)

func (u *UI) commit() {
	u.mu.Lock()
	line := string(u.buf)
	if t := strings.TrimSpace(line); t != "" {
		u.history = append(u.history, append([]rune(nil), u.buf...))
		if len(u.history) > maxHistory {
			u.history = u.history[len(u.history)-maxHistory:]
		}
	}
	u.histPos = len(u.history)
	u.draft = nil
	u.buf = u.buf[:0]
	u.cur = 0
	u.drawLocked()
	u.mu.Unlock()
	u.Lines <- line
}

// edit changes the input line under the lock and repaints it.
func (u *UI) edit(change func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change()
	u.drawLocked()
}

// The helpers below change or read the input line. Callers hold mu.

// insert puts rs at the cursor, as far as it fits, and reports if all of it did.
func (u *UI) insert(rs []rune) (all bool) {
	room := max(maxInput-len(u.buf), 0)
	if all = len(rs) <= room; !all {
		rs = rs[:room]
	}
	u.buf = slices.Insert(u.buf, u.cur, rs...)
	u.cur += len(rs)
	return all
}

func (u *UI) cut(from, to int) {
	u.buf = slices.Delete(u.buf, from, to)
	u.cur = from
}

// backspace removes a whole emoji, but only the last mark of a letter built
// from several, which is how scripts such as Hindi are corrected.
func (u *UI) backspace() {
	if u.cur == 0 {
		return
	}
	from := u.before(u.cur)
	if cells(u.buf[from:u.cur]) < 2 {
		from = u.cur - 1
	}
	u.cut(from, u.cur)
}

// after returns where the visible character that starts at pos ends.
func (u *UI) after(pos int) int {
	if pos >= len(u.buf) {
		return len(u.buf)
	}
	n, _ := nextCluster(u.buf[pos:])
	return pos + n
}

func isGap(r rune) bool { return r == ' ' || r == '\n' }

func (u *UI) wordStart(pos int) int {
	for pos > 0 && isGap(u.buf[pos-1]) {
		pos--
	}
	for pos > 0 && !isGap(u.buf[pos-1]) {
		pos--
	}
	return pos
}

func (u *UI) wordEnd(pos int) int {
	for pos < len(u.buf) && isGap(u.buf[pos]) {
		pos++
	}
	for pos < len(u.buf) && !isGap(u.buf[pos]) {
		pos++
	}
	return pos
}

// paste puts pasted text on the input line. Line breaks are kept but never
// send anything: pasting into the wrong window should not be a disaster.
func (u *UI) paste(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	all := len(lines) <= maxInputLines
	if !all {
		lines = lines[:maxInputLines]
	}
	for i, l := range lines {
		lines[i] = proto.Sanitize(l)
	}
	u.edit(func() {
		if !u.insert([]rune(strings.Join(lines, "\n"))) {
			all = false
		}
	})
	if len(lines) > 1 {
		u.System(fmt.Sprintf("pasted %d lines: Enter sends them, Ctrl-U clears them", len(lines)))
	}
	if !all {
		u.System(fmt.Sprintf("that was too much to paste at once, so only the start is here (up to %d characters or %d lines)", maxInput, maxInputLines))
	}
}

// ---- tab completion ----------------------------------------------------------

// complete implements Tab: it completes the word before the cursor via the
// Completer callback, and cycles through the candidates on repeated presses.
// Commands complete with a trailing space, a nick at the start of the line
// with ": " (the IRC addressing convention); suffixes are only added when the
// cursor is at the end of the line, so completing mid-sentence stays clean.
// All completion state lives in the Run goroutine; only buf edits take the
// lock.
func (u *UI) complete() {
	if u.Completer == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.compActive && len(u.compCands) > 0 {
		u.compIdx = (u.compIdx + 1) % len(u.compCands)
		u.applyCompletionLocked()
		return
	}

	start := u.cur
	for start > 0 && !isGap(u.buf[start-1]) {
		start--
	}
	if start == u.cur {
		return // nothing before the cursor to complete
	}
	prefix := string(u.buf[start:u.cur])
	cands := u.Completer(prefix, start == 0)
	if len(cands) == 0 {
		return
	}

	suffix := ""
	if u.cur == len(u.buf) { // only pad when completing at the end of the line
		if strings.HasPrefix(prefix, "/") {
			suffix = " "
		} else if start == 0 {
			suffix = ": "
		} else {
			suffix = " "
		}
	}
	u.compActive = true
	u.compCands = cands
	u.compIdx = 0
	u.compStart = start
	u.compEnd = u.cur
	u.compSuffix = suffix
	u.applyCompletionLocked()
}

// applyCompletionLocked replaces the current completion region with the
// selected candidate (plus suffix) and repaints. Caller holds mu.
func (u *UI) applyCompletionLocked() {
	repl := []rune(u.compCands[u.compIdx] + u.compSuffix)
	tail := append([]rune(nil), u.buf[u.compEnd:]...)
	u.buf = append(u.buf[:u.compStart], repl...)
	u.buf = append(u.buf, tail...)
	u.compEnd = u.compStart + len(repl)
	u.cur = u.compEnd
	u.drawLocked()
}

// ClearScreen wipes the terminal and redraws the input line.
func (u *UI) ClearScreen() {
	u.mu.Lock()
	fmt.Fprint(u.out, clearScreen)
	u.drawLocked()
	u.mu.Unlock()
}

func (u *UI) historyPrev() {
	u.edit(func() {
		if u.histPos == 0 {
			return
		}
		if u.histPos == len(u.history) {
			u.draft = slices.Clone(u.buf) // Down brings it back
		}
		u.histPos--
		u.show(u.history[u.histPos])
	})
}

func (u *UI) historyNext() {
	u.edit(func() {
		if u.histPos == len(u.history) {
			return
		}
		if u.histPos++; u.histPos == len(u.history) {
			u.show(u.draft)
		} else {
			u.show(u.history[u.histPos])
		}
	})
}

// show replaces the input line. Caller holds mu.
func (u *UI) show(rs []rune) {
	u.buf = append(u.buf[:0], rs...)
	u.cur = len(u.buf)
}

func lineEnd(raw bool) string {
	if raw {
		return "\r\n"
	}
	return "\n"
}
