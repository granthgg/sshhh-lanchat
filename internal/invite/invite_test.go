package invite

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

const relayURL = "https://relay.example.dev"

func mustNew(t *testing.T, relay string) Invite {
	t.Helper()
	i, err := New(relay)
	if err != nil {
		t.Fatalf("New(%q): %v", relay, err)
	}
	return i
}

func mustKeyAndURL(t *testing.T, i Invite) ([]byte, string) {
	t.Helper()
	key, err := i.Key()
	if err != nil {
		t.Fatal(err)
	}
	u, err := i.RoomURL()
	if err != nil {
		t.Fatal(err)
	}
	return key, u
}

// Everyone holding the link must land in the same room with the same key.
func TestLinkRoundTrip(t *testing.T) {
	made := mustNew(t, relayURL)
	got, err := Parse(made.Link())
	if err != nil {
		t.Fatalf("Parse(Link()): %v", err)
	}
	k1, u1 := mustKeyAndURL(t, made)
	k2, u2 := mustKeyAndURL(t, got)
	if !bytes.Equal(k1, k2) || u1 != u2 {
		t.Fatal("a parsed link derives a different room or key than the original")
	}
	if len(k1) != 32 {
		t.Fatalf("key is %d bytes, want 32", len(k1))
	}
}

func TestRoomsAreDistinct(t *testing.T) {
	k1, u1 := mustKeyAndURL(t, mustNew(t, relayURL))
	k2, u2 := mustKeyAndURL(t, mustNew(t, relayURL))
	if bytes.Equal(k1, k2) || u1 == u2 {
		t.Fatal("two new invites share a room or key")
	}
}

// The relay sees RoomURL, so it must contain neither the secret nor the key.
func TestRoomURLDoesNotLeak(t *testing.T) {
	i := mustNew(t, relayURL)
	key, u := mustKeyAndURL(t, i)
	if strings.Contains(u, base64.RawURLEncoding.EncodeToString(i.secret)) {
		t.Fatal("room URL contains the link secret")
	}
	if strings.Contains(u, base64.RawURLEncoding.EncodeToString(key)) {
		t.Fatal("room URL contains the encryption key")
	}
	if strings.Contains(u, "#") {
		t.Fatal("room URL carries a fragment")
	}
}

// Pins the derivation: changing it would silently split old and new clients
// into different rooms, so it must only change together with the label version.
func TestDerivationIsStable(t *testing.T) {
	i, err := Parse(relayURL + "/#AAECAwQFBgcICQoLDA0ODw")
	if err != nil {
		t.Fatal(err)
	}
	key, u := mustKeyAndURL(t, i)
	const (
		wantKey = "703a240f1ef7b1c396ef94bba2f59941b3d1a50fdffd74fdff6b71027e9d6cec"
		wantURL = "https://relay.example.dev/v1/room/igpq-jXamXi7Q2tTbPq7Oa9mt1SRIqKo3ukizchY56U"
	)
	if got := hex.EncodeToString(key); got != wantKey {
		t.Errorf("key = %s, want %s", got, wantKey)
	}
	if u != wantURL {
		t.Errorf("room URL = %s, want %s", u, wantURL)
	}
}

func TestParseTolerance(t *testing.T) {
	link := mustNew(t, relayURL).Link()
	for _, in := range []string{
		"  " + link + "\n",
		`"` + link + `"`,
		"'" + link + "'",
		"<" + link + ">",
		strings.TrimPrefix(link, "https://"),
		strings.Replace(link, "relay.example.dev", "Relay.Example.DEV", 1),
		strings.Replace(link, "/#", "#", 1),
	} {
		got, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			continue
		}
		if got.Link() != link {
			t.Errorf("Parse(%q).Link() = %q, want %q", in, got.Link(), link)
		}
	}
}

func TestParseRejects(t *testing.T) {
	const good = "AAECAwQFBgcICQoLDA0ODw"
	for name, in := range map[string]string{
		"empty":            "",
		"no fragment":      relayURL + "/",
		"empty fragment":   relayURL + "/#",
		"truncated secret": relayURL + "/#" + good[:20],
		"overlong secret":  relayURL + "/#" + good + "AAAA",
		"not base64":       relayURL + "/#!!!!!!!!!!!!!!!!!!!!!!",
		"plain http":       "http://relay.example.dev/#" + good,
		"other scheme":     "ftp://relay.example.dev/#" + good,
		"credentials":      "https://user:pw@relay.example.dev/#" + good,
		"path":             relayURL + "/somewhere#" + good,
		"query":            relayURL + "/?x=1#" + good,
		"terminal code":    "https://relay\u009b31m.example.dev/#" + good,
		"reversed text":    "https://\u202erelay.example.dev/#" + good,
		"lookalike letter": "https://rel\u0430y.example.dev/#" + good,
		"zone":             "https://[fe80::1%25eth0]/#" + good,
		"no host":          "https:///#" + good,
	} {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: Parse(%q) succeeded, want an error", name, in)
		} else if strings.Contains(err.Error(), good) {
			t.Errorf("%s: error message leaks the secret: %v", name, err)
		}
	}
}

func TestLoopbackMayUseHTTP(t *testing.T) {
	for _, relay := range []string{"http://localhost:8787", "http://127.0.0.1:8787", "http://[::1]:8787"} {
		if _, err := New(relay); err != nil {
			t.Errorf("New(%q): %v", relay, err)
		}
	}
}

// The full join command should fit on one line of an 80-column terminal for a
// typical workers.dev host, or it gets mangled when people copy it.
func TestLinkIsShort(t *testing.T) {
	link := mustNew(t, "https://lanchat.someaccount.workers.dev").Link()
	if n := len(`lanchat join "` + link + `"`); n > 80 {
		t.Errorf("join command is %d columns, want at most 80", n)
	}
}
