package proto

import (
	"crypto/sha256"
	"sync"
	"time"
)

// MaxSkew is how far a message's send time may be from our clock before it is
// refused. It is generous because people's clocks are often a little wrong,
// and within it ReplayGuard remembers every frame.
const MaxSkew = 5 * time.Minute

// Verdict is ReplayGuard's decision about one message.
type Verdict int

const (
	Fresh    Verdict = iota // new: show it
	Replayed                // already seen: drop it
	Stale                   // sent too long ago (or in the future): drop it
)

// FrameID stands for one encrypted frame.
type FrameID [16]byte

// IDOf identifies a frame by its exact bytes. Copies of a frame share an ID, and
// no two sealed messages do, because each has a random nonce.
func IDOf(frame []byte) FrameID {
	sum := sha256.Sum256(frame)
	return FrameID(sum[:16])
}

// ReplayGuard lets each frame through once. Copies arrive for innocent reasons:
// on a LAN every message goes out by multicast and broadcast, on each interface.
// They also arrive for bad ones: anybody who recorded a frame can send it again,
// without being able to read it, and "yes, go ahead" delivered twice can do harm.
//
// It deliberately ignores what a message says about itself, such as its sender
// and sequence number. Others in the room can write whatever they like there,
// and could have a person's next messages taken for repeats.
//
// Remembering goes back far enough that anything forgotten fails the send-time
// check in Check, which also rules out recordings from before we joined.
type ReplayGuard struct {
	mu          sync.Mutex
	seen, older map[FrameID]struct{}
	since       time.Time // when seen was started
}

const (
	// remember is how long a frame may still pass the time check: one accepted
	// at the far edge of the future stays valid for twice MaxSkew.
	remember = 2 * MaxSkew
	// maxRemembered bounds memory if someone floods the room, to a few megabytes.
	maxRemembered = 1 << 15
)

// NewReplayGuard returns an empty guard ready for use.
func NewReplayGuard() *ReplayGuard { return &ReplayGuard{} }

// Check judges a frame sent at ts (Unix milliseconds), remembering it if fresh.
func (g *ReplayGuard) Check(id FrameID, ts int64, now time.Time) Verdict {
	if age := now.Sub(time.UnixMilli(ts)); age > MaxSkew || age < -MaxSkew {
		return Stale
	}
	if !g.FirstSeen(id, now) {
		return Replayed
	}
	return Fresh
}

// FirstSeen reports whether a frame is new, remembering it if so.
func (g *ReplayGuard) FirstSeen(id FrameID, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.has(id) {
		return false
	}
	// Two generations: dropping the older one as a whole keeps every frame for
	// at least remember, without ever searching for expired ones.
	if g.seen == nil || now.Sub(g.since) > remember || len(g.seen) >= maxRemembered {
		g.older, g.seen, g.since = g.seen, make(map[FrameID]struct{}), now
	}
	g.seen[id] = struct{}{}
	return true
}

// Has reports whether a frame was seen before.
func (g *ReplayGuard) Has(id FrameID) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.has(id)
}

func (g *ReplayGuard) has(id FrameID) bool {
	_, recent := g.seen[id]
	_, before := g.older[id]
	return recent || before
}
