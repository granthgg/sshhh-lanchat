// Package invite defines the shareable link that opens an internet room.
//
// A link looks like
//
//	https://relay.example.workers.dev/#q83vEjRWeJCrze8SNFZ4kA
//
// The part before the # says which relay to meet at. The part after it is a
// random secret, and everything about the room is derived from it: the room id
// the relay uses to match people up, and the encryption key the relay never
// sees. Fragments are not sent in HTTP requests, so opening the link in a browser
// doesn't send the secret either. But the page it shows comes from the relay, and
// a relay that was taken over could serve one that reads the fragment. Joining
// from lanchat never loads a page, and so doesn't depend on that.
//
// Both values come out of HKDF with different labels, so knowing the room id
// (as the relay does) reveals nothing about the key.
package invite

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

const (
	// secretLen is 128 bits: far beyond guessing, while keeping the whole
	// link short enough to fit on one line of an 80-column terminal.
	secretLen = 16

	// HKDF labels. Bump the version on any incompatible change, so old and
	// new clients land in different rooms instead of failing to decrypt.
	roomLabel = "lanchat-net-v1|room"
	keyLabel  = "lanchat-net-v1|key"
)

// Invite is one internet room: where to meet, and the secret that opens it.
type Invite struct {
	relay  string // normalized origin, e.g. "https://relay.example.dev"
	secret []byte
}

// New creates an invite to a brand-new room on the given relay.
func New(relay string) (Invite, error) {
	u, err := parseRelay(relay)
	if err != nil {
		return Invite{}, err
	}
	secret := make([]byte, secretLen)
	if _, err := rand.Read(secret); err != nil {
		return Invite{}, fmt.Errorf("generate room secret: %w", err)
	}
	return Invite{relay: origin(u), secret: secret}, nil
}

// Parse reads a link somebody shared. It tolerates what chat apps and shells
// commonly leave around a pasted link (spaces, quotes, angle brackets).
func Parse(link string) (Invite, error) {
	link = strings.Trim(strings.TrimSpace(link), "\"'`<>“”‘’ ")
	if link == "" {
		return Invite{}, errors.New("the invite link is empty")
	}
	base, fragment, ok := strings.Cut(link, "#")
	if !ok || fragment == "" {
		return Invite{}, errors.New("that link has no secret in it: copy the whole thing, including everything after the #")
	}
	u, err := parseRelay(base)
	if err != nil {
		return Invite{}, err
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(fragment)
	if err != nil || len(secret) != secretLen {
		return Invite{}, errors.New("the secret after the # is incomplete or damaged: copy the whole link again")
	}
	return Invite{relay: origin(u), secret: secret}, nil
}

// Link returns the shareable form. Anyone who has it can read the room.
func (i Invite) Link() string {
	return i.relay + "/#" + base64.RawURLEncoding.EncodeToString(i.secret)
}

// Host is the relay's host name, for display.
func (i Invite) Host() string {
	return strings.TrimPrefix(strings.TrimPrefix(i.relay, "https://"), "http://")
}

// RoomURL is the address the client connects to. It contains the room id but
// nothing that helps decrypt the room.
func (i Invite) RoomURL() (string, error) {
	id, err := hkdf.Key(sha256.New, i.secret, nil, roomLabel, 32)
	if err != nil {
		return "", err
	}
	return i.relay + "/v1/room/" + base64.RawURLEncoding.EncodeToString(id), nil
}

// Key derives the room's 32-byte AES key.
func (i Invite) Key() ([]byte, error) {
	return hkdf.Key(sha256.New, i.secret, nil, keyLabel, 32)
}

func origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// parseRelay validates a relay address. HTTPS is required everywhere except
// this machine: messages are encrypted regardless, but plain HTTP would expose
// the room id to the network, and with it the ability to sit in the room.
func parseRelay(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("no relay address given")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		// url.Parse errors quote their input, which may hold a secret.
		return nil, errors.New("that is not a valid relay address")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	switch {
	case u.Hostname() == "":
		return nil, errors.New("the relay address has no host name")
	case !plainHost(u.Hostname()):
		return nil, errors.New("the relay address contains characters that no address has")
	case u.User != nil:
		return nil, errors.New("the relay address must not contain a user name or password")
	case u.Path != "" && u.Path != "/", u.RawQuery != "":
		return nil, errors.New("the relay address must be just a host, like https://relay.example.dev")
	case u.Scheme == "https":
		return u, nil
	case u.Scheme == "http" && isLoopback(u.Hostname()):
		return u, nil // local development relay
	case u.Scheme == "http":
		return nil, errors.New("the relay address must start with https://")
	}
	return nil, fmt.Errorf("unsupported relay address scheme %q", u.Scheme)
}

// plainHost allows ASCII host names and IP addresses. A link is somebody else's
// text, and its host gets printed: anything more could hold terminal codes, or
// letters that imitate another address.
func plainHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return !strings.Contains(host, "%")
	}
	return !strings.ContainsFunc(host, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.')
	})
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
