package proto

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func sentAt(id string, seq uint64, at time.Time) Msg {
	return Msg{T: TypeMsg, ID: id, S: seq, TS: at.UnixMilli()}
}

func TestReplayGuardRejectsRepeats(t *testing.T) {
	g := NewReplayGuard()
	m := sentAt("a", 1, t0)
	if v := g.Check(m, t0); v != Fresh {
		t.Fatalf("first sighting = %v, want Fresh", v)
	}
	for _, later := range []time.Duration{0, time.Second, MaxSkew} {
		if v := g.Check(m, t0.Add(later)); v != Replayed {
			t.Errorf("repeat after %v = %v, want Replayed", later, v)
		}
	}
	if v := g.Check(m, t0.Add(MaxSkew+time.Second)); v != Stale {
		t.Errorf("repeat after the window = %v, want Stale", v)
	}
	if v := g.Check(sentAt("b", 1, t0), t0); v != Fresh {
		t.Errorf("another sender's first message = %v, want Fresh", v)
	}
}

// Someone who joins later has never seen the sender, so only the send time
// can expose a recording of an earlier conversation.
func TestReplayGuardRejectsOldForNewcomers(t *testing.T) {
	for name, m := range map[string]Msg{
		"an hour old":     sentAt("a", 7, t0.Add(-time.Hour)),
		"from the future": sentAt("a", 7, t0.Add(time.Hour)),
		"no send time":    {T: TypeMsg, ID: "a", S: 7},
	} {
		if v := NewReplayGuard().Check(m, t0); v != Stale {
			t.Errorf("%s = %v, want Stale", name, v)
		}
	}
}

func TestReplayGuardOutOfOrder(t *testing.T) {
	g := NewReplayGuard()
	for _, step := range []struct {
		seq  uint64
		want Verdict
	}{
		{10, Fresh}, {12, Fresh}, {11, Fresh}, {11, Replayed}, {12, Replayed}, {10, Replayed},
		{75, Fresh},    // slides the window: 12 is now 63 behind
		{12, Replayed}, // still remembered
		{13, Fresh},    // skipped earlier, so still new
		{11, Replayed}, // 64 behind: too old to tell, so refused
		{1000, Fresh},  // a jump past the whole window
		{999, Fresh}, {1000, Replayed}, {75, Replayed},
	} {
		if v := g.Check(sentAt("a", step.seq, t0), t0); v != step.want {
			t.Errorf("seq %d = %v, want %v", step.seq, v, step.want)
		}
	}
}

// Memory must stay bounded, but a sender may only be forgotten once none of
// their messages could be accepted again.
func TestReplayGuardForgetsSafely(t *testing.T) {
	g := NewReplayGuard()
	m := sentAt("a", 1, t0.Add(MaxSkew)) // from a clock as fast as allowed
	if v := g.Check(m, t0); v != Fresh {
		t.Fatalf("first sighting = %v, want Fresh", v)
	}
	for at := time.Duration(0); at < time.Hour; at += 10 * time.Second {
		now := t0.Add(at)
		if v := g.Check(m, now); v == Fresh {
			t.Fatalf("replay accepted after %v", at)
		}
		g.Check(sentAt("other", uint64(at)+1, now), now) // traffic drives pruning
	}
	if _, ok := g.senders["a"]; ok {
		t.Error("an idle sender was never forgotten")
	}
}

// LAN rooms don't use send times, and their wire format must not change.
func TestSendTimeIsOmittedOnLAN(t *testing.T) {
	raw, err := Msg{T: TypeMsg, ID: "a", N: "n", S: 1, B: "hi"}.EncodeBounded(MaxRawBytes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ts") {
		t.Errorf("LAN message carries a send time: %s", raw)
	}
}
