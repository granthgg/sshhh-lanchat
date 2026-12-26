package ui

// Link handling: detect URLs in a chat body and render them as OSC 8 terminal
// hyperlinks (clickable in iTerm2, WezTerm, kitty, GNOME Terminal, Konsole,
// Windows Terminal, foot, …). Terminals that don't understand OSC 8 simply show
// the underlined URL text, so nothing breaks.
//
// Everything here runs at *display* time, on text that proto.Sanitize has
// already stripped of control characters. The escape sequences are generated
// locally and never travel on the wire — a peer cannot smuggle in a link or an
// escape; we only decorate URL substrings we recognize in already-clean text.
// This mirrors the sgr() contract: the caller applies it only when driving a
// real terminal (u.raw), so piped/captured output stays plain.

import (
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

// OSC 8 hyperlink framing and the SGR toggles used to style a link. The
// underline uses 4/24 (on/off) rather than a full 0 reset so that wrapping a
// linkified body in an outer attribute — e.g. the mention bold — is preserved
// across the link.
const (
	oscLinkStart = "\x1b]8;;" // + href + oscST
	oscST        = "\x1b\\"   // string terminator (ST)
	oscLinkEnd   = "\x1b]8;;\x1b\\"
	underlineOn  = "\x1b[4m"
	underlineOff = "\x1b[24m"
	dimOn        = "\x1b[2m"
	dimOff       = "\x1b[22m"
)

// urlRe matches http/https URLs and bare www. hosts. It is deliberately
// permissive on the tail and relies on trimURLEnd to shed trailing punctuation,
// which is where real-world URLs and sentence punctuation collide. Characters
// that show as blank space, or not at all, end a URL (\p{Z}, \p{C} and the
// listed ones): a link is the one thing that may run past the window's edge, and
// with blanks in it the part that wraps could be made to look like a separate
// message.
var urlRe = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s\p{Z}\p{C}<>` +
	`\x{115f}\x{1160}\x{2800}\x{3164}\x{ffa0}\x{13441}\x{13442}\x{1d159}]+`)

// imageHint follows a link to an image.
const imageHint = "[image]"

// imageExts marks a URL as pointing at an image so the UI can hint "[image]".
var imageExts = []string{
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp",
	".svg", ".avif", ".heic", ".ico", ".tif", ".tiff",
}

// urlSpan is one detected URL: its byte range within the source text, the
// absolute href to open, and whether it looks like an image.
type urlSpan struct {
	start, end int    // byte offsets into the scanned text
	href       string // absolute URL (www. hosts get an https:// scheme)
	isImage    bool
}

// findURLs returns the URLs in text, left to right, with trailing sentence
// punctuation trimmed off. It never splits a UTF-8 rune: every trimmed byte is
// ASCII punctuation.
func findURLs(text string) []urlSpan {
	locs := urlRe.FindAllStringIndex(text, -1)
	if locs == nil {
		return nil
	}
	out := make([]urlSpan, 0, len(locs))
	for _, loc := range locs {
		trimmed := trimURLEnd(text[loc[0]:loc[1]])
		if trimmed == "" {
			continue
		}
		end := loc[0] + len(trimmed)
		display := text[loc[0]:end]
		href := display
		if len(display) >= 4 && strings.EqualFold(display[:4], "www.") {
			href = "https://" + display
		}
		out = append(out, urlSpan{start: loc[0], end: end, href: href, isImage: isImageURL(href)})
	}
	return out
}

// trimURLEnd strips trailing characters that are almost always sentence
// punctuation rather than part of a URL. A closing bracket is only dropped when
// it is unbalanced within the match, so wiki-style links whose path contains
// parentheses — https://en.wikipedia.org/wiki/Go_(language) — stay intact.
func trimURLEnd(s string) string {
	for s != "" {
		switch s[len(s)-1] {
		case '.', ',', ';', ':', '!', '?', '"', '\'':
			s = s[:len(s)-1]
			continue
		case ')':
			if strings.Count(s, "(") < strings.Count(s, ")") {
				s = s[:len(s)-1]
				continue
			}
		case ']':
			if strings.Count(s, "[") < strings.Count(s, "]") {
				s = s[:len(s)-1]
				continue
			}
		case '}':
			if strings.Count(s, "{") < strings.Count(s, "}") {
				s = s[:len(s)-1]
				continue
			}
		}
		return s
	}
	return s
}

// isImageURL reports whether href's path ends in a known image extension,
// ignoring any query string or fragment.
func isImageURL(href string) bool {
	p := href
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.ToLower(p)
	for _, ext := range imageExts {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

// renderLinkSpans rewrites text so each span is an underlined OSC 8 hyperlink,
// with a dim "[image]" hint appended for image URLs. spans must be the result
// of findURLs(text) — ascending, non-overlapping byte ranges into text.
func renderLinkSpans(text string, spans []urlSpan) string {
	var b strings.Builder
	last := 0
	for _, s := range spans {
		b.WriteString(text[last:s.start])
		b.WriteString(oscLinkStart)
		b.WriteString(s.href)
		b.WriteString(oscST)
		b.WriteString(underlineOn)
		b.WriteString(text[s.start:s.end])
		b.WriteString(underlineOff)
		b.WriteString(oscLinkEnd)
		if s.isImage {
			b.WriteString(" " + dimOn + imageHint + dimOff)
		}
		last = s.end
	}
	b.WriteString(text[last:])
	return b.String()
}

// openableURL returns s and true when s is a safe thing to hand to the OS
// browser opener: an http/https URL. Nothing else (file://, javascript:, a
// bare word) is ever opened. Detection already yields only http(s)/www URLs;
// this is the belt-and-suspenders gate on the actual launch.
func openableURL(s string) (string, bool) {
	scheme, _, ok := strings.Cut(s, "://")
	if ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")) {
		return s, true
	}
	return "", false
}

// openBrowser launches the platform's default handler for url, detached, so it
// never touches the raw-mode terminal. exec.Command passes url as a single argv
// entry with no shell, so URL contents cannot be interpreted as a command. It
// fails when there is nothing to open it with, as on a server reached over SSH.
func openBrowser(url string) error {
	url = strings.ReplaceAll(url, `"`, "%22") // rundll32 parses its own command line
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap it, so no zombie process is left behind
	return nil
}
