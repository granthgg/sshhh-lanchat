package proto

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func frameID(s string) FrameID { return IDOf([]byte(s)) }

func TestReplayGuardRejectsRepeats(t *testing.T) {
	g, sent := NewReplayGuard(), t0.UnixMilli()
	if v := g.Check(frameID("a"), sent, t0); v != Fresh {
		t.Fatalf("first sighting = %v, want Fresh", v)
	}
	for _, later := range []time.Duration{0, time.Second, MaxSkew} {
		if v := g.Check(frameID("a"), sent, t0.Add(later)); v != Replayed {
			t.Errorf("repeat after %v = %v, want Replayed", later, v)
		}
	}
	if v := g.Check(frameID("a"), sent, t0.Add(MaxSkew+time.Second)); v != Stale {
		t.Errorf("repeat after the window = %v, want Stale", v)
	}
	if v := g.Check(frameID("b"), sent, t0); v != Fresh {
		t.Errorf("another frame = %v, want Fresh", v)
	}
}

// Someone who just joined has no memory of earlier messages, so only the send
// time can expose a recording of an earlier conversation.
func TestReplayGuardRejectsOldForNewcomers(t *testing.T) {
	for name, ts := range map[string]int64{
		"an hour old":     t0.Add(-time.Hour).UnixMilli(),
		"from the future": t0.Add(time.Hour).UnixMilli(),
		"no send time":    0,
	} {
		if v := NewReplayGuard().Check(frameID("a"), ts, t0); v != Stale {
			t.Errorf("%s = %v, want Stale", name, v)
		}
	}
}

// A frame may only be forgotten once it could no longer be accepted again.
func TestReplayGuardForgetsSafely(t *testing.T) {
	g := NewReplayGuard()
	sent := t0.Add(MaxSkew).UnixMilli() // from a clock as fast as allowed
	if v := g.Check(frameID("a"), sent, t0); v != Fresh {
		t.Fatalf("first sighting = %v, want Fresh", v)
	}
	for at := time.Duration(0); at < time.Hour; at += 10 * time.Second {
		if v := g.Check(frameID("a"), sent, t0.Add(at)); v == Fresh {
			t.Fatalf("replay accepted after %v", at)
		}
		g.FirstSeen(frameID(at.String()), t0.Add(at))
	}
	if g.Has(frameID("a")) {
		t.Error("the frame was never forgotten")
	}
}

func TestReplayGuardIsBounded(t *testing.T) {
	g := NewReplayGuard()
	for i := range 3 * maxRemembered {
		g.FirstSeen(frameID(strconv.Itoa(i)), t0)
	}
	if n := len(g.seen) + len(g.older); n > 2*maxRemembered {
		t.Errorf("a flood left %d frames in memory", n)
	}
	if last := frameID(strconv.Itoa(3*maxRemembered - 1)); !g.Has(last) {
		t.Error("the latest frame was forgotten")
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
