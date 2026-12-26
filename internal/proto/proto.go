// Package proto defines the message record exchanged between peers, along with
// the small helpers that guard the wire: refusing duplicates and
// replays, text sanitizing, and size-bounded encoding.
package proto

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// Message types carried inside the encrypted payload.
const (
	TypeMsg   = "m" // a chat line
	TypeMe    = "a" // an action / emote (/me)
	TypeJoin  = "j" // announce arrival
	TypeLeave = "l" // announce departure
	TypePing  = "p" // periodic presence heartbeat
)

// Msg is the decrypted, on-wire record. Kept short: it is JSON-encoded, then
// encrypted, then sent as a single UDP datagram, so it must fit comfortably
// inside one packet (see EncodeBounded).
type Msg struct {
	T  string `json:"t"`           // type (see constants above)
	ID string `json:"id"`          // sender instance id (random per run)
	N  string `json:"n"`           // sender nickname
	S  uint64 `json:"s"`           // per-sender sequence number
	B  string `json:"b,omitempty"` // body text

	// TS is the send time in Unix milliseconds. Private and internet rooms set
	// it (see ReplayGuard); open LAN rooms leave it out.
	TS int64 `json:"ts,omitempty"`
}

// Sizing. A standard Ethernet MTU leaves 1472 bytes of UDP payload
// (1500 − 20 IP − 8 UDP); the encryption framing adds 32 bytes (magic, nonce,
// GCM tag). Staying under these numbers means a message is never IP-fragmented
// — fragments are the first thing flaky Wi-Fi gear and office networks drop.
const (
	// MaxNickRunes caps a nickname.
	MaxNickRunes = 24
	// MaxBodyRunes caps one message by character count. Longer text is sent
	// as several (see SplitBody).
	MaxBodyRunes = 900
	// MaxBodyBytes caps the UTF-8 encoding of a body. A rune can be up to 4
	// bytes, so a rune cap alone is not enough: 900 runes of emoji is 3.6 KB.
	MaxBodyBytes = 1000
	// MaxRawBytes bounds the JSON payload handed to the cipher, with margin
	// for tunnels/VLANs with a smaller-than-1500 MTU.
	MaxRawBytes = 1200

	// MaxFrameBytes and MaxIDBytes bound what is accepted. lanchat itself never
	// comes near either, but not everything that arrives was sent by lanchat.
	MaxFrameBytes = 2048
	MaxIDBytes    = 64
)

// NewInstanceID returns a short random id identifying one running process. It
// lets peers ignore their own multicast echoes and track presence even if two
// people pick the same nickname.
func NewInstanceID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// EncodeBounded JSON-encodes m, trimming the body as needed so the result is
// at most max bytes. HTML escaping is disabled ('<' stays 1 byte instead of
// the 6-byte "<"), which keeps common punctuation from inflating a frame
// past the MTU. If the message is over budget even with an empty body (huge
// nick — cannot happen with upstream clamps), the encoding is returned as-is.
func (m Msg) EncodeBounded(max int) ([]byte, error) {
	for {
		raw, err := marshalCompact(m)
		if err != nil {
			return nil, err
		}
		if len(raw) <= max || m.B == "" {
			return raw, nil
		}
		// Each body byte accounts for 1–2 encoded bytes (quotes and
		// backslashes escape to two), so cutting half the overshoot in body
		// bytes converges in a few passes without overshooting to empty.
		cut := (len(raw) - max + 1) / 2
		if cut < 1 {
			cut = 1
		}
		keep := len(m.B) - cut
		if keep < 0 {
			keep = 0
		}
		m.B = ClampBytes(m.B, keep)
	}
}

// SplitBody cuts text into pieces that each fit into one message like m, so
// that long text goes out whole instead of losing its end. The limits are in
// bytes, and most scripts take two or three per letter, so for them the cut
// comes well before MaxBodyRunes. It cuts at spaces where it can, and before a
// link rather than inside one, since half a link leads nowhere or elsewhere.
func (m Msg) SplitBody(text string) []string {
	m.S, m.B = math.MaxUint64, ""
	empty, err := marshalCompact(m)
	if err != nil {
		return []string{text}
	}
	encodedMax := MaxRawBytes - len(empty) - len(`,"b":""`)

	var parts []string
	for text != "" {
		size, runes, encoded := 0, 0, 0
		space := 0 // where the last space in this piece ends
		for _, r := range text {
			n := utf8.RuneLen(r)
			e := n
			if r == '"' || r == '\\' {
				e = 2 // escaped in JSON
			}
			if runes == MaxBodyRunes || size+n > MaxBodyBytes || encoded+e > encodedMax {
				break
			}
			size, runes, encoded = size+n, runes+1, encoded+e
			if r == ' ' {
				space = size
			}
		}
		switch {
		case size == len(text):
		case size == 0: // no room at all: not reachable with a clamped nick
			return append(parts, text)
		case space > size/2, space > 0 && hasLink(text[space:size]):
			size = space
		}
		parts = append(parts, text[:size])
		text = text[size:]
	}
	return parts
}

func hasLink(s string) bool {
	return strings.Contains(s, "://") || strings.Contains(s, "www.")
}

// padTo is the step message sizes are rounded up to.
const padTo = 256

// Pad adds trailing spaces, which JSON ignores, so that an encrypted frame does
// not give away how long a message is, or whether it is a message at all rather
// than a heartbeat.
func Pad(raw []byte) []byte {
	size := min((len(raw)+padTo-1)/padTo*padTo, MaxRawBytes)
	if len(raw) >= size {
		return raw
	}
	return append(raw, bytes.Repeat([]byte{' '}, size-len(raw))...)
}

func marshalCompact(m Msg) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// SeqGen hands out monotonically increasing sequence numbers for one sender.
type SeqGen struct{ n atomic.Uint64 }

// Next returns the next sequence number. It is safe for concurrent use.
func (s *SeqGen) Next() uint64 { return s.n.Add(1) }

// Sanitize strips control characters from text arriving off the network (and
// from our own input) so a peer cannot inject ANSI escape sequences to spoof
// lines, move the cursor, or otherwise scramble another person's terminal.
// Tabs and exotic line breaks become spaces. Dropped are the control codes,
// including ESC and the C1 range (0x80-0x9f, where some terminals accept a
// one-character form of "ESC ["), and the marks that reverse text direction,
// which can make a message or a link read as something it is not.
func Sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t', r == 0x2028, r == 0x2029:
			b.WriteByte(' ')
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Mentions reports whether text mentions nick as a whole word, ignoring case
// and a leading '@'. "hey granth!" and "@Granth ping" mention "granth";
// "granthology" does not. Word characters are letters, digits, '_' and '-'.
// The nick itself may contain others, as "john.doe" and "John Smith" do.
func Mentions(text, nick string) bool {
	t, n := foldRunes(text), foldRunes(nick)
	if len(n) == 0 {
		return false
	}
	for i := 0; i+len(n) <= len(t); i++ {
		end := i + len(n)
		if slices.Equal(t[i:end], n) &&
			(i == 0 || !isWordRune(t[i-1])) && (end == len(t) || !isWordRune(t[end])) {
			return true
		}
	}
	return false
}

// foldRunes lowercases rune by rune, for comparing without regard to case.
func foldRunes(s string) []rune {
	rs := []rune(s)
	for i, r := range rs {
		rs[i] = unicode.ToLower(unicode.ToUpper(r))
	}
	return rs
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// ClampRunes truncates s to at most n runes.
func ClampRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ClampBytes truncates s to at most max bytes without splitting a UTF-8 rune.
func ClampBytes(s string, max int) string {
	if max < 0 {
		max = 0
	}
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
