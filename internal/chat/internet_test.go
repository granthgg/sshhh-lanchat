package chat

import (
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/granthgg/sshhh-lanchat/internal/crypto"
	"github.com/granthgg/sshhh-lanchat/internal/invite"
	"github.com/granthgg/sshhh-lanchat/internal/proto"
	"github.com/granthgg/sshhh-lanchat/internal/roster"
	"github.com/granthgg/sshhh-lanchat/internal/ui"
)

// fakeLink records what would go out, and can refuse it.
type fakeLink struct {
	sent [][]byte
	err  error
}

func (f *fakeLink) Send(frame []byte) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, frame)
	return nil
}
func (f *fakeLink) Read([]byte) (int, net.Addr, error) { return 0, nil, net.ErrClosed }
func (f *fakeLink) Close() error                       { return nil }

func internetClient(t *testing.T) (*Client, *fakeLink) {
	t.Helper()
	inv, err := invite.New("https://relay.example.dev")
	if err != nil {
		t.Fatal(err)
	}
	key, err := inv.Key()
	if err != nil {
		t.Fatal(err)
	}
	aead, err := crypto.NewAEAD(key)
	if err != nil {
		t.Fatal(err)
	}
	l := &fakeLink{}
	return &Client{
		id: "me", nick: "me", aead: aead, tr: l, invite: &inv,
		guard: proto.NewReplayGuard(), staleNoted: map[string]bool{},
		dd: proto.NewDedup(), ros: roster.New(), snz: newSnoozer(), ui: ui.New(ui.Options{}),
	}, l
}

func opened(t *testing.T, c *Client, frame []byte) proto.Msg {
	t.Helper()
	raw, err := crypto.Open(c.aead, frame)
	if err != nil {
		t.Fatal(err)
	}
	var m proto.Msg
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// What one internet client sends, another accepts exactly once.
func TestInternetMessageAcceptedOnce(t *testing.T) {
	c, l := internetClient(t)
	if err := c.send(proto.TypeMsg, "yes, go ahead"); err != nil {
		t.Fatal(err)
	}
	m := opened(t, c, l.sent[0])
	if age := time.Since(time.UnixMilli(m.TS)); age < -time.Second || age > time.Minute {
		t.Fatalf("send time is %v old, want about now", age)
	}
	if !c.admit(m) {
		t.Fatal("a fresh message was refused")
	}
	if c.admit(m) {
		t.Fatal("the same message was accepted twice")
	}
}

// A recording replayed to someone who joined later must be refused, and must
// not be able to fill the screen with notices.
func TestInternetRefusesOldMessages(t *testing.T) {
	c, _ := internetClient(t)
	old := time.Now().Add(-time.Hour).UnixMilli()
	for i := range 50 {
		m := proto.Msg{T: proto.TypeMsg, ID: string(rune('a' + i)), N: "bob", S: 1, B: "x", TS: old}
		if c.admit(m) {
			t.Fatal("an hour-old message was accepted")
		}
	}
	if n := len(c.staleNoted); n != maxStaleNotes {
		t.Errorf("reported %d senders, want at most %d", n, maxStaleNotes)
	}
	if c.admit(proto.Msg{T: proto.TypeMsg, ID: "lan", N: "bob", S: 1, B: "x"}) {
		t.Error("a message without a send time was accepted in an internet room")
	}
}

func TestSendErrorsReachTheCaller(t *testing.T) {
	c, l := internetClient(t)
	l.err = errors.New("offline")
	if err := c.send(proto.TypeMsg, "hi"); !errors.Is(err, l.err) {
		t.Fatalf("send = %v, want the link's error", err)
	}
	c.say(proto.TypeMsg, "hi") // must report it, not panic
}

// LAN rooms keep the old behavior: no send time, plain de-duplication.
func TestLANMessagesUnchanged(t *testing.T) {
	c, l := internetClient(t)
	c.guard, c.invite = nil, nil
	if err := c.send(proto.TypeMsg, "hi"); err != nil {
		t.Fatal(err)
	}
	m := opened(t, c, l.sent[0])
	if m.TS != 0 {
		t.Error("a LAN message carries a send time")
	}
	if !c.admit(m) || c.admit(m) {
		t.Error("a LAN message should be accepted exactly once")
	}
}

func TestInviteCommandCompletes(t *testing.T) {
	c := &Client{}
	if got := c.completions("/i", true); !reflect.DeepEqual(got, []string{"/invite"}) {
		t.Fatalf("completions(/i) = %v, want [/invite]", got)
	}
}
