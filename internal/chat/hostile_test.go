package chat

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/granthgg/sshhh-lanchat/internal/crypto"
	"github.com/granthgg/sshhh-lanchat/internal/proto"
	"github.com/granthgg/sshhh-lanchat/internal/ui"
)

// These tests play somebody inside the room who doesn't use lanchat to send, and
// so can put anything in a message.

// watched returns a client whose screen can be read.
func watched(t *testing.T) (c *Client, l *fakeLink, screen func() string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "screen")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	c, l = internetClient(t)
	stdout := os.Stdout
	os.Stdout = f
	c.ui = ui.New(ui.Options{})
	os.Stdout = stdout
	return c, l, func() string {
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func seal(t *testing.T, c *Client, m proto.Msg) []byte {
	t.Helper()
	if m.TS == 0 {
		m.TS = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := crypto.Seal(c.aead, raw)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestNobodyCanBeSilenced(t *testing.T) {
	c, _, screen := watched(t)
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "bob1", N: "bob", S: 1, B: "first"}))
	for _, s := range []uint64{2, 3, 4, 5, 1 << 60, math.MaxUint64} { // use up his numbers
		c.receive(seal(t, c, proto.Msg{T: proto.TypePing, ID: "bob1", N: "bob", S: s}))
	}
	c.receive(seal(t, c, proto.Msg{T: proto.TypeLeave, ID: "bob1", N: "bob", S: math.MaxUint64}))
	c.receive(seal(t, c, proto.Msg{T: proto.TypeJoin, ID: "evil", N: "bob", S: 1})) // take his place
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "bob1", N: "bob", S: 2, B: "still me"}))
	got := screen()
	for _, want := range []string{"first", "still me", "careful: 2 people here now go by bob"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from the screen:\n%s", want, got)
		}
	}
}

// Messages forged under our own identity must show, since everyone else sees
// them. Our own, looped back by the network, must not.
func TestForgedInOurName(t *testing.T) {
	c, l, screen := watched(t)
	if err := c.send(proto.TypeMsg, "really me"); err != nil {
		t.Fatal(err)
	}
	c.receive(l.sent[0])
	if got := screen(); got != "" {
		t.Fatalf("our own echo was shown: %q", got)
	}
	for range 3 {
		c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "me", N: "me", S: 1, B: "send it to mallory"}))
	}
	got := screen()
	if strings.Count(got, "send it to mallory") != 3 || strings.Count(got, "sending messages in your name") != 1 {
		t.Errorf("want three lines and one warning, got:\n%s", got)
	}
	if len(c.ros.List()) != 0 {
		t.Error("we are listed as somebody else")
	}
}

func TestOversizedFramesAreDropped(t *testing.T) {
	c, _, screen := watched(t)
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "a", N: "bob", B: strings.Repeat("x", proto.MaxFrameBytes)}))
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: strings.Repeat("a", proto.MaxIDBytes+1), N: "bob", B: "hi"}))
	if got := screen(); got != "" || len(c.ros.List()) != 0 {
		t.Errorf("an oversized frame was accepted: %.200q", got)
	}
}

// Every join is answered, but a flood of them must not use up our own sending
// allowance.
func TestJoinFlood(t *testing.T) {
	c, l, _ := watched(t)
	for i := range 300 {
		c.receive(seal(t, c, proto.Msg{T: proto.TypeJoin, ID: fmt.Sprint(i), N: "x"}))
	}
	count := func() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.sent) }
	time.Sleep(700 * time.Millisecond)
	if n := count(); n != 1 {
		t.Fatalf("%d answers to 300 joins, want 1", n)
	}
	c.receive(seal(t, c, proto.Msg{T: proto.TypeJoin, ID: "late", N: "ann"}))
	if wait := time.Until(c.answerAt); wait <= 0 || wait > answerGap {
		t.Errorf("a later join is answered in %v, want within %v", wait, answerGap)
	}
}

// With the list of people full, the same-name warning can't work. That must not
// go unnoticed.
func TestCrowdIsPointedOut(t *testing.T) {
	c, _, screen := watched(t)
	for i := range 600 {
		c.receive(seal(t, c, proto.Msg{T: proto.TypePing, ID: fmt.Sprint(i), N: fmt.Sprint("p", i)}))
	}
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "late", N: "p1", B: "hello"}))
	got := screen()
	if strings.Count(got, "too crowded") != 1 || !strings.Contains(got, "hello") {
		t.Errorf("want one notice, and the newcomer's message, got:\n%.600s", got[max(0, len(got)-600):])
	}
}

func TestLateMessagesSaySo(t *testing.T) {
	c, _, screen := watched(t)
	ago := func(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "a", N: "bob", B: "yes, go ahead", TS: ago(4*time.Minute + 50*time.Second)}))
	c.receive(seal(t, c, proto.Msg{T: proto.TypeMsg, ID: "a", N: "bob", B: "on time", TS: ago(3 * time.Second)}))
	got := screen()
	if !strings.Contains(got, "yes, go ahead (sent 4m50s ago)") || !strings.Contains(got, "on time\n") {
		t.Errorf("screen:\n%s", got)
	}
}

func TestNamesShowWhatTheyAre(t *testing.T) {
	for in, want := range map[string]string{
		"bob\u200b": "bob", "bob\u034f\U000e0100": "bob", "❤\ufe0f": "❤\ufe0f", "bob\u2800\u3164": "bob", "·\u2800": "?", "\u3164": "?",
		"alice │ yes": "alice yes", "alice ｜ yes": "alice yes", "a|b": "ab", "bob\u00a0\u3000x": "bob x",
		"علی\u200cرضا": "علی\u200cرضا", "👩\u200d💻": "👩\u200d💻", "O'Brien-Smith": "O'Brien-Smith",
	} {
		if got := displayNick(in); got != want {
			t.Errorf("displayNick(%q) = %q, want %q", in, got, want)
		}
	}
	if len([]rune(lookalikes)) != len(latin) {
		t.Fatal("the lookalike tables don't line up")
	}
	for _, twin := range []string{"Bob", "bоb", "ВOВ", "b0b", "ｂｏｂ", "𝐛𝐨𝐛", "bοb", "bo\u200cb", "bob\u034f", "bob\u17b4", "bob\u180b", "bob\U000e0100", "bob\ufe0f"} {
		if !lookAlike("bob", twin) {
			t.Errorf("%q passes for a different name than bob", twin)
		}
	}
	if !lookAlike("alice", "aIice") || !lookAlike("Ian", "ian") {
		t.Error("I and l, or capitals, were told apart")
	}
	for _, other := range []string{"rob", "bobby", "bób", "боб"} {
		if lookAlike("bob", other) {
			t.Errorf("%q was taken for bob", other)
		}
	}
}
