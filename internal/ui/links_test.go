package ui

import (
	"strings"
	"testing"
)

// findURLs picks out http/https/www URLs, trims trailing sentence punctuation,
// keeps balanced parentheses in a path, promotes www. to https://, and flags
// image URLs.
func TestFindURLs(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		want    []string // expected display substrings (text[start:end]), in order
		hrefs   []string // expected hrefs, aligned with want
		isImage []bool
	}{
		{
			name:    "plain https",
			text:    "see https://example.com now",
			want:    []string{"https://example.com"},
			hrefs:   []string{"https://example.com"},
			isImage: []bool{false},
		},
		{
			name:    "trailing period dropped",
			text:    "go to https://example.com.",
			want:    []string{"https://example.com"},
			hrefs:   []string{"https://example.com"},
			isImage: []bool{false},
		},
		{
			name:    "wrapped in parens keeps inner path parens",
			text:    "(https://en.wikipedia.org/wiki/Go_(language))",
			want:    []string{"https://en.wikipedia.org/wiki/Go_(language)"},
			hrefs:   []string{"https://en.wikipedia.org/wiki/Go_(language)"},
			isImage: []bool{false},
		},
		{
			name:    "www gets a scheme",
			text:    "visit WWW.Example.com",
			want:    []string{"WWW.Example.com"},
			hrefs:   []string{"https://WWW.Example.com"},
			isImage: []bool{false},
		},
		{
			name:    "image extension flagged, query ignored",
			text:    "pic https://host/cat.PNG?w=200 nice",
			want:    []string{"https://host/cat.PNG?w=200"},
			hrefs:   []string{"https://host/cat.PNG?w=200"},
			isImage: []bool{true},
		},
		{
			name:    "two urls",
			text:    "a http://one.test b https://two.test/x.jpg",
			want:    []string{"http://one.test", "https://two.test/x.jpg"},
			hrefs:   []string{"http://one.test", "https://two.test/x.jpg"},
			isImage: []bool{false, true},
		},
		{
			name: "no false positive on plain words",
			text: "just talking about node.js versus deno here",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spans := findURLs(tc.text)
			if len(spans) != len(tc.want) {
				t.Fatalf("findURLs(%q) got %d spans, want %d (%v)", tc.text, len(spans), len(tc.want), tc.want)
			}
			for i, s := range spans {
				if got := tc.text[s.start:s.end]; got != tc.want[i] {
					t.Errorf("span %d display = %q, want %q", i, got, tc.want[i])
				}
				if s.href != tc.hrefs[i] {
					t.Errorf("span %d href = %q, want %q", i, s.href, tc.hrefs[i])
				}
				if s.isImage != tc.isImage[i] {
					t.Errorf("span %d isImage = %v, want %v", i, s.isImage, tc.isImage[i])
				}
			}
		})
	}
}

// renderLinkSpans wraps each URL in an OSC 8 hyperlink to its href, underlines
// the visible text, appends a dim [image] hint for images, and leaves the
// surrounding prose untouched.
func TestRenderLinkSpans(t *testing.T) {
	text := "look https://host/a.png ok"
	out := renderLinkSpans(text, findURLs(text))

	wantClickable := oscLinkStart + "https://host/a.png" + oscST
	if !strings.Contains(out, wantClickable) {
		t.Errorf("output missing OSC 8 start for href:\n%q", out)
	}
	if !strings.Contains(out, oscLinkEnd) {
		t.Errorf("output missing OSC 8 end:\n%q", out)
	}
	if !strings.Contains(out, underlineOn+"https://host/a.png"+underlineOff) {
		t.Errorf("visible URL text not underlined:\n%q", out)
	}
	if !strings.Contains(out, dimOn+"[image]"+dimOff) {
		t.Errorf("image URL missing [image] hint:\n%q", out)
	}
	if !strings.HasPrefix(out, "look ") || !strings.HasSuffix(out, " ok") {
		t.Errorf("surrounding text mangled:\n%q", out)
	}
}

// openableURL only green-lights http/https; anything else is refused so /open
// and Ctrl-O can never launch a file:// or javascript: target.
func TestOpenableURL(t *testing.T) {
	ok := []string{"http://x.test", "https://x.test/p", "HTTP://x.test", "Https://x.test/p"}
	for _, s := range ok {
		if _, got := openableURL(s); !got {
			t.Errorf("openableURL(%q) = false, want true", s)
		}
	}
	bad := []string{"", "ftp://x.test", "file:///etc/passwd", "javascript:alert(1)", "javascript://http://x.test", "example.com"}
	for _, s := range bad {
		if _, got := openableURL(s); got {
			t.Errorf("openableURL(%q) = true, want false", s)
		}
	}
}

// In a real terminal, a chat body's URLs become clickable and the last one is
// remembered for /open; when output is piped (not raw) the body stays plain so
// captured text is never polluted with escapes.
func TestFormatLinkifies(t *testing.T) {
	// Raw terminal: linkified, and lastLink tracks the final URL.
	u := New(Options{})
	u.raw = true
	line := u.format("id", "alice", "one http://a.test two https://b.test", false, false)
	if !strings.Contains(line, oscLinkStart+"https://b.test"+oscST) {
		t.Errorf("raw format did not linkify:\n%q", line)
	}
	if url, ok := u.OpenLastLink(); !ok || url != "https://b.test" {
		t.Errorf("lastLink = (%q,%v), want (\"https://b.test\", true)", url, ok)
	}

	// Piped/captured (not raw): no escapes at all.
	u2 := newTestUI(t)
	plain := u2.format("id", "alice", "see https://a.test", false, false)
	if strings.Contains(plain, "\x1b") {
		t.Errorf("non-raw format leaked escapes:\n%q", plain)
	}
	if _, ok := u2.OpenLastLink(); ok {
		t.Error("non-raw session should not record a link to open")
	}
}
