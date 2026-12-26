package proto

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Sanitize strips control characters, including the ESC that would let a peer
// inject terminal escape sequences.
func TestSanitizeStripsControl(t *testing.T) {
	in := "hi\x1b[31mred\x1b[0m\x07\r\nthere\ttab"
	got := Sanitize(in)
	want := "hi[31mred[0mthere tab"
	if got != want {
		t.Fatalf("Sanitize = %q, want %q", got, want)
	}
}

// The one-character form of "ESC [" and direction overrides are as harmful as
// ESC itself; the joiners that emoji and Indic scripts need must survive.
func TestSanitizeUnicodeControls(t *testing.T) {
	if got, want := Sanitize("a\u009b31mb\u0085c\u202egnp.exe\u2066d\u2028e"), "a31mbcgnp.exed e"; got != want {
		t.Errorf("Sanitize = %q, want %q", got, want)
	}
	for _, s := range []string{"👨‍👩‍👧 ❤️", "क्‍ष", "שלום\u200f!"} {
		if got := Sanitize(s); got != s {
			t.Errorf("Sanitize(%q) = %q, want it unchanged", s, got)
		}
	}
}

// Long text must arrive whole, in pieces that each fit one message.
func TestSplitBody(t *testing.T) {
	m := Msg{T: TypeMsg, ID: NewInstanceID(), N: strings.Repeat("😀", MaxNickRunes), TS: 1766700000000}
	for name, text := range map[string]string{
		"short": "hi", "empty": "", "words": strings.Repeat("lorem ipsum ", 300),
		"hindi": strings.Repeat("नमस्ते ", 200), "no spaces": strings.Repeat("你", 2000),
		"quotes": strings.Repeat(`"\`, 1500), "emoji": strings.Repeat("😀", 1000),
	} {
		parts := m.SplitBody(text)
		if strings.Join(parts, "") != text {
			t.Errorf("%s: text was lost or changed", name)
		}
		for i, p := range parts {
			m.B, m.S = p, 1<<63
			raw, err := m.EncodeBounded(MaxRawBytes)
			var back Msg
			if err != nil || json.Unmarshal(raw, &back) != nil || back.B != p || len(raw) > MaxRawBytes {
				t.Errorf("%s: piece %d would be cut when sent", name, i)
			}
			if utf8.RuneCountInString(p) > MaxBodyRunes || len(p) > MaxBodyBytes {
				t.Errorf("%s: piece %d is over the limits", name, i)
			}
			if name == "words" && i < len(parts)-1 && !strings.HasSuffix(p, " ") {
				t.Errorf("%s: piece %d ends inside a word", name, i)
			}
		}
	}
}

// A link that fits in one message is never cut in two.
func TestSplitBodyKeepsLinks(t *testing.T) {
	m := Msg{T: TypeMsg, ID: NewInstanceID(), N: "ann", TS: 1766700000000}
	link := "https://a.test/" + strings.Repeat("x", 500)
	for before := range 900 {
		parts := m.SplitBody(strings.Repeat("a", before) + " " + link + " after")
		if !slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(p, link) }) {
			t.Fatalf("with %d characters before it, the link was cut", before)
		}
	}
}

// ClampBytes must cut at a rune boundary, never mid-encoding.
func TestClampBytes(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"hello", 10, "hello"}, // under the cap: untouched
		{"hello", 3, "hel"},    // ASCII cut
		{"héllo", 2, "h"},      // é is 2 bytes; cutting mid-rune backs up
		{"héllo", 3, "hé"},     // exact rune boundary is kept
		{"🙂🙂", 5, "🙂"},         // emoji are 4 bytes each
		{"🙂🙂", 4, "🙂"},         // exact boundary
		{"🙂", 3, ""},           // can't fit even one rune
		{"", 5, ""},            // empty in, empty out
		{"abc", 0, ""},         // zero budget
		{"abc", -1, ""},        // negative treated as zero
	}
	for _, tc := range cases {
		if got := ClampBytes(tc.in, tc.max); got != tc.want {
			t.Errorf("ClampBytes(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

// Mentions matches whole words only, case-insensitively, with optional '@'.
func TestMentions(t *testing.T) {
	cases := []struct {
		text, nick string
		want       bool
	}{
		{"hey granth, ping", "granth", true},
		{"hey Granth!", "granth", true},            // case-insensitive
		{"@granth are you there", "granth", true},  // @-mention
		{"granth", "granth", true},                 // whole message is the nick
		{"granth: hi", "granth", true},             // addressing via completion
		{"granthology is a word", "granth", false}, // inside a longer word
		{"malice", "alice", false},                 // suffix of a longer word
		{"is al-ice here", "al-ice", true},         // hyphen is a word rune
		{"héllo wörld", "wörld", true},             // multibyte nicks
		{"no mention here", "granth", false},
		{"", "granth", false},
		{"anything", "", false},                    // empty nick never matches
		{"ping john.doe please", "john.doe", true}, // user names often have dots
		{"thanks John Smith!", "john smith", true}, // and names have spaces
		{"xjohn.doe", "john.doe", false},
		{"alicealice alice", "alice", true}, // a later match counts
	}
	for _, tc := range cases {
		if got := Mentions(tc.text, tc.nick); got != tc.want {
			t.Errorf("Mentions(%q, %q) = %v, want %v", tc.text, tc.nick, got, tc.want)
		}
	}
}

// A pathological body (every byte needs JSON escaping) must still encode
// within budget, stay valid JSON, and keep a usable prefix of the message.
func TestEncodeBoundedFitsBudget(t *testing.T) {
	m := Msg{T: TypeMsg, ID: "abcdef123456", N: "alice", S: 42, B: strings.Repeat(`"`, 3*MaxBodyBytes)}
	raw, err := m.EncodeBounded(MaxRawBytes)
	if err != nil {
		t.Fatalf("EncodeBounded: %v", err)
	}
	if len(raw) > MaxRawBytes {
		t.Fatalf("encoded %d bytes, budget is %d", len(raw), MaxRawBytes)
	}
	var out Msg
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("result is not valid JSON: %v", err)
	}
	if out.B == "" || !strings.HasPrefix(m.B, out.B) {
		t.Fatalf("body should be a non-empty prefix of the original, got %d bytes", len(out.B))
	}
	if out.ID != m.ID || out.N != m.N || out.S != m.S || out.T != m.T {
		t.Fatal("only the body may be trimmed")
	}
}

// A normal-size message passes through unmodified.
func TestEncodeBoundedRoundTrip(t *testing.T) {
	m := Msg{T: TypeMsg, ID: "abc123", N: "alice", S: 7, B: "hello, world — ça va? 🙂"}
	raw, err := m.EncodeBounded(MaxRawBytes)
	if err != nil {
		t.Fatalf("EncodeBounded: %v", err)
	}
	var out Msg
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out != m {
		t.Fatalf("round-trip mismatch: got %+v want %+v", out, m)
	}
}

// HTML escaping must be off: '<' as 1 byte, not the 6-byte <, so common
// punctuation can't inflate a frame past the MTU.
func TestEncodeBoundedNoHTMLEscape(t *testing.T) {
	m := Msg{T: TypeMsg, ID: "x", N: "n", S: 1, B: "a <b> & c"}
	raw, err := m.EncodeBounded(MaxRawBytes)
	if err != nil {
		t.Fatalf("EncodeBounded: %v", err)
	}
	if !bytes.Contains(raw, []byte("a <b> & c")) {
		t.Fatalf("body was HTML-escaped: %s", raw)
	}
}
