package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/granthgg/sshhh-lanchat/internal/invite"
)

// fakeRelay is an in-process stand-in for the Cloudflare relay: it forwards
// each binary frame to everyone else, and can be told to misbehave.
type fakeRelay struct {
	*httptest.Server
	mu     sync.Mutex
	conns  map[*websocket.Conn]bool
	refuse int // when non-zero, answer connections with this status
	lose   int // drop the sender instead of passing on this many frames
}

func newFakeRelay(t *testing.T) *fakeRelay {
	t.Helper()
	r := &fakeRelay{conns: map[*websocket.Conn]bool{}}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(func() { r.dropAll(); r.Close() })
	return r
}

func (r *fakeRelay) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	refuse := r.refuse
	r.mu.Unlock()
	if refuse != 0 {
		http.Error(w, "no", refuse)
		return
	}
	conn, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	r.mu.Lock()
	r.conns[conn] = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.conns, conn)
		r.mu.Unlock()
		_ = conn.CloseNow()
	}()
	for {
		kind, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.lose > 0 {
			r.lose--
			r.mu.Unlock()
			return
		}
		for peer := range r.conns {
			if peer != conn {
				_ = peer.Write(context.Background(), kind, data)
			}
		}
		r.mu.Unlock()
	}
}

func (r *fakeRelay) setRefuse(status int) {
	r.mu.Lock()
	r.refuse = status
	r.mu.Unlock()
}

// waitPeers blocks until exactly n people are in the room. A client's Dial can
// return before the handler above has registered it (the real relay registers
// first), and a frame sent in that gap would not reach it.
func (r *fakeRelay) waitPeers(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		r.mu.Lock()
		got := len(r.conns)
		r.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d people in the room, want %d", got, n)
		}
	}
}

func (r *fakeRelay) dropAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for c := range r.conns {
		_ = c.CloseNow()
	}
}

// connect starts a client with fast retries, reporting state changes.
func connect(t *testing.T, url string) (*Client, <-chan bool) {
	t.Helper()
	c, err := Dial(url)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	c.timing.backoffMin, c.timing.backoffMax = 5*time.Millisecond, 20*time.Millisecond
	states := make(chan bool, 64)
	c.Start(func(online bool) { states <- online })
	t.Cleanup(func() { _ = c.Close() })
	return c, states
}

func read(t *testing.T, c *Client) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64*1024)
		if n, _, err := c.Read(buf); err == nil {
			got <- string(buf[:n])
		}
	}()
	select {
	case s := <-got:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a frame")
		return ""
	}
}

func waitState(t *testing.T, states <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-states:
		if got != want {
			t.Fatalf("connection state = %v, want %v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for connection state %v", want)
	}
}

func TestFramesReachPeers(t *testing.T) {
	r := newFakeRelay(t)
	a, _ := connect(t, r.URL)
	b, _ := connect(t, r.URL)
	r.waitPeers(t, 2)
	if err := a.Send([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, b); got != "hello" {
		t.Fatalf("got %q", got)
	}
}

// After a drop, the client must report it, refuse sends honestly, come back
// by itself, and carry frames again.
func TestReconnects(t *testing.T) {
	r := newFakeRelay(t)
	a, states := connect(t, r.URL)
	b, bStates := connect(t, r.URL)
	r.waitPeers(t, 2)

	r.setRefuse(http.StatusServiceUnavailable)
	r.dropAll()
	waitState(t, states, false)
	waitState(t, bStates, false)
	if err := a.Send([]byte("lost")); !errors.Is(err, ErrOffline) {
		t.Fatalf("Send while offline = %v, want ErrOffline", err)
	}

	r.waitPeers(t, 0)
	r.setRefuse(0)
	waitState(t, states, true)
	waitState(t, bStates, true)
	r.waitPeers(t, 2)
	if err := a.Send([]byte("back")); err != nil {
		t.Fatalf("Send after reconnect: %v", err)
	}
	if got := read(t, b); got != "back" {
		t.Fatalf("got %q", got)
	}
}

// A relay that vanishes without closing the connection (Wi-Fi off, laptop
// asleep) is only detectable by an unanswered ping.
func TestSilentDeathIsDetected(t *testing.T) {
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		<-hang // never reads, so never answers pings
	}))
	defer srv.Close()
	defer close(hang)

	c, err := Dial(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.timing.pingEvery, c.timing.pingTimeout = 20*time.Millisecond, 50*time.Millisecond
	states := make(chan bool, 64)
	c.Start(func(online bool) { states <- online })
	defer c.Close()
	waitState(t, states, false)
}

// The goodbye is queued immediately before Close, so Close must flush it.
func TestCloseFlushesQueue(t *testing.T) {
	r := newFakeRelay(t)
	a, _ := connect(t, r.URL)
	b, _ := connect(t, r.URL)
	r.waitPeers(t, 2)
	if err := a.Send([]byte("bye")); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()
	if got := read(t, b); got != "bye" {
		t.Fatalf("got %q", got)
	}
	if _, _, err := a.Read(make([]byte, 16)); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Read after Close = %v, want net.ErrClosed", err)
	}
}

// A message whose connection breaks before it is passed on must still arrive,
// once the sender is back. This happens in silence: nobody sees an error.
func TestLostFrameIsSentAgain(t *testing.T) {
	r := newFakeRelay(t)
	a, states := connect(t, r.URL)
	b, _ := connect(t, r.URL)
	r.waitPeers(t, 2)
	r.mu.Lock()
	r.lose = 3 // the first attempt and two more
	r.mu.Unlock()
	if err := a.Send([]byte("important")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		waitState(t, states, false)
		waitState(t, states, true)
	}
	if got := read(t, b); got != "important" {
		t.Fatalf("got %q", got)
	}
}

// Once the relay has answered a ping, what came before it is not sent again.
func TestConfirmedFramesAreForgotten(t *testing.T) {
	c := &Client{}
	first, second, third := newSent([]byte("1")), newSent([]byte("2")), newSent([]byte("3"))
	for _, f := range []*sent{first, second, third} {
		c.track(f)
	}
	c.wrote(first)
	time.Sleep(2 * time.Millisecond)
	pinged := time.Now()
	time.Sleep(2 * time.Millisecond)
	c.wrote(second)
	c.confirm(pinged)
	if got := c.resend(); len(got) != 2 || got[0] != second || got[1] != third {
		t.Fatalf("%d frames left, want the second and third", len(got))
	}
	second.queued = second.queued.Add(-resendAge - time.Second) // too old to be accepted
	if got := c.resend(); len(got) != 1 || got[0] != third {
		t.Fatalf("%d frames left, want only the third", len(got))
	}
	for range 3 * resendMax {
		c.track(newSent(nil))
	}
	if n := len(c.resend()); n != resendMax {
		t.Fatalf("%d frames kept, want at most %d", n, resendMax)
	}
}

// While a laptop sleeps, Go's monotonic clock can stand still. Ages must come
// from the clock on the wall, or old frames would go out on waking.
func TestAgeCountsSleep(t *testing.T) {
	if f := newSent(nil); f.queued != f.queued.Round(0) {
		t.Error("the time still has its monotonic reading")
	}
	r := newFakeRelay(t)
	a, _ := connect(t, r.URL)
	b, _ := connect(t, r.URL)
	r.waitPeers(t, 2)
	old := newSent([]byte("from before the nap"))
	old.queued = old.queued.Add(-8 * time.Hour)
	a.out <- old
	if err := a.Send([]byte("awake")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, b); got != "awake" {
		t.Errorf("got %q, want only what was sent after waking", got)
	}
}

func TestDiscard(t *testing.T) {
	r := newFakeRelay(t)
	a, _ := connect(t, r.URL)
	for range int(sendBurst) + 40 {
		if err := a.Send([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(300 * time.Millisecond) // the burst goes out, the rest waits
	if n := a.Discard(); n < 30 || n > 40 {
		t.Errorf("discarded %d frames, want most of the 40 waiting", n)
	}
	if n := a.Pending(); n != 0 {
		t.Errorf("%d frames are still waiting", n)
	}
}

// Everything a long paste queued must go out, though pacing makes that slow.
func TestCloseSendsLongPaste(t *testing.T) {
	r := newFakeRelay(t)
	a, _ := connect(t, r.URL)
	b, _ := connect(t, r.URL)
	r.waitPeers(t, 2)
	const lines = sendBurst + 8
	for i := range int(lines) {
		if err := a.Send([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	_ = a.Close()
	buf := make([]byte, 16)
	for i := range int(lines) {
		if n, _, err := b.Read(buf); err != nil || n != 1 || buf[0] != byte(i) {
			t.Fatalf("frame %d: got %v, %v", i, buf[:n], err)
		}
	}
}

func TestCloseIsPromptWhileOffline(t *testing.T) {
	r := newFakeRelay(t)
	c, states := connect(t, r.URL)
	r.waitPeers(t, 1)
	r.setRefuse(http.StatusServiceUnavailable)
	r.dropAll()
	waitState(t, states, false)
	start := time.Now()
	_ = c.Close()
	if d := time.Since(start); d > flushTimeout+500*time.Millisecond {
		t.Fatalf("Close took %v while offline", d)
	}
}

func TestDialErrors(t *testing.T) {
	r := newFakeRelay(t)
	for status, want := range map[int]error{
		http.StatusConflict:            errRoomFull,
		http.StatusTooManyRequests:     errBusy,
		http.StatusInternalServerError: errBusy,
		http.StatusNotFound:            errNotRelay,
		http.StatusFound:               errNotRelay, // redirects are not followed
	} {
		r.setRefuse(status)
		if _, err := Dial(r.URL); !errors.Is(err, want) {
			t.Errorf("status %d: error = %v, want %v", status, err, want)
		}
	}
	dead := httptest.NewServer(nil)
	url := dead.URL + "/v1/room/secret-looking-id"
	dead.Close()
	if _, err := Dial(url); err == nil || strings.Contains(err.Error(), "secret-looking-id") {
		t.Errorf("unreachable relay: error = %v, want one without the room URL", err)
	}
}

// Whatever the user pastes, the relay must never see more than its limit:
// a burst of 100 refilled at 10 per second.
func TestPacerStaysUnderRelayLimit(t *testing.T) {
	now := time.Unix(0, 0)
	p := pacer{tokens: sendBurst, at: now}
	relayTokens, relayAt := 100.0, now
	for i := range 2000 {
		now = now.Add(p.next(now))
		relayTokens = min(100, relayTokens+now.Sub(relayAt).Seconds()*10) - 1
		relayAt = now
		if relayTokens < 0 {
			t.Fatalf("frame %d would exceed the relay's limit", i)
		}
	}
}

func TestBackoffIsBounded(t *testing.T) {
	c := &Client{timing: defaultTiming}
	for attempt := range 100 {
		d := c.backoff(attempt)
		if d < defaultTiming.backoffMin/2 || d > defaultTiming.backoffMax {
			t.Fatalf("backoff(%d) = %v, out of range", attempt, d)
		}
	}
}

// TestRealRelay runs this client against the actual relay program. It needs one
// running: `cd relay && npm run dev`, then
//
//	LANCHAT_TEST_RELAY=http://localhost:8787 go test ./internal/relay
func TestRealRelay(t *testing.T) {
	addr := os.Getenv("LANCHAT_TEST_RELAY")
	if addr == "" {
		t.Skip("LANCHAT_TEST_RELAY not set")
	}
	inv, err := invite.New(addr)
	if err != nil {
		t.Fatal(err)
	}
	url, err := inv.RoomURL()
	if err != nil {
		t.Fatal(err)
	}
	a, aStates := connect(t, url)
	b, _ := connect(t, url)

	// A full-size frame and a burst past the relay's allowance both survive.
	big := bytes.Repeat([]byte{0xA5}, 1232)
	if err := a.Send(big); err != nil {
		t.Fatal(err)
	}
	if got := read(t, b); got != string(big) {
		t.Fatalf("full-size frame arrived damaged (%d bytes)", len(got))
	}
	const n = 110
	for i := range n {
		if err := a.Send(fmt.Appendf(nil, "%d", i)); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	for i := range n {
		if got, want := read(t, b), fmt.Sprint(i); got != want {
			t.Fatalf("frame %d arrived as %q", i, got)
		}
	}
	select {
	case s := <-aStates:
		t.Fatalf("connection state changed to %v during the burst", s)
	default:
	}
}
