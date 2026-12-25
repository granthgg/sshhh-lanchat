package proto

import (
	"sync"
	"time"
)

// MaxSkew is how far a message's send time may be from our clock before it is
// refused. It is generous because people's clocks are often a little wrong,
// and within it ReplayGuard's per-sender memory does the exact work.
const MaxSkew = 5 * time.Minute

// Verdict is ReplayGuard's decision about one message.
type Verdict int

const (
	Fresh    Verdict = iota // new: show it
	Replayed                // already seen, or too far behind to tell: drop it
	Stale                   // sent too long ago (or in the future): drop it
)

// ReplayGuard rejects old messages in internet rooms. On a LAN, duplicates are
// innocent copies and Dedup is enough. Over the internet every frame passes
// through a relay, and one that kept copies could send them again later: it
// can't read or forge a message, but "yes, go ahead" delivered a second time
// is harmful without either.
//
// Two checks cover each other's gaps. The send time sealed inside the message
// rules out anything old, including from before we joined. The per-sender
// window rules out repeats of anything recent.
type ReplayGuard struct {
	mu        sync.Mutex
	senders   map[string]*window
	lastPrune time.Time
}

// window remembers which of a sender's last 64 sequence numbers have been seen.
type window struct {
	top  uint64 // highest sequence number seen
	seen uint64 // bit n set: top-n has been seen
	last time.Time
}

// NewReplayGuard returns an empty guard ready for use.
func NewReplayGuard() *ReplayGuard { return &ReplayGuard{senders: make(map[string]*window)} }

// Check judges m as of now, remembering it if it is fresh.
func (g *ReplayGuard) Check(m Msg, now time.Time) Verdict {
	if age := now.Sub(time.UnixMilli(m.TS)); age > MaxSkew || age < -MaxSkew {
		return Stale
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(now)

	w := g.senders[m.ID]
	if w == nil {
		g.senders[m.ID] = &window{top: m.S, seen: 1, last: now}
		return Fresh
	}
	if m.S > w.top {
		w.seen = w.seen<<(m.S-w.top) | 1 // shifting by 64 or more clears it
		w.top = m.S
	} else {
		bit := uint64(1) << (w.top - m.S) // zero when 64 or more behind
		if bit == 0 || w.seen&bit != 0 {
			return Replayed
		}
		w.seen |= bit
	}
	w.last = now
	return Fresh
}

// prune forgets senders once nothing they sent could still pass the time check:
// a message accepted at the far edge of the future stays valid for 2×MaxSkew.
func (g *ReplayGuard) prune(now time.Time) {
	if now.Sub(g.lastPrune) < time.Minute {
		return
	}
	g.lastPrune = now
	for id, w := range g.senders {
		if now.Sub(w.last) > 2*MaxSkew {
			delete(g.senders, id)
		}
	}
}
