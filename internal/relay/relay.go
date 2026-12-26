// Package relay carries sealed frames over the internet, through a small relay
// server that everyone in the room connects out to (see the relay/ directory
// for the server). It is the internet counterpart of package transport.
//
// The relay only ever handles ciphertext. This package adds what a long-lived
// internet connection needs on top of that: it notices a dead connection,
// reconnects with backoff, and paces outgoing frames below the relay's limit
// so that pasting a wall of text never gets anyone disconnected.
package relay

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

var (
	// ErrOffline is returned by Send while the connection is down.
	ErrOffline = errors.New("you're offline, reconnecting")
	// ErrTooFast is returned by Send when too many frames are still waiting.
	ErrTooFast = errors.New("sending too fast, wait a moment")

	errRoomFull = errors.New("that room is full")
	errBusy     = errors.New("the relay is busy or has used up its daily limit, try again later")
	errNotRelay = errors.New("that address answered, but it is not a lanchat relay")
)

const (
	dialTimeout  = 15 * time.Second
	writeTimeout = 10 * time.Second
	flushTimeout = time.Second // how long Close waits beyond what pacing needs

	// maxFrame is the largest frame accepted, matching the relay's own cap.
	maxFrame = 2048

	// Frames sent just before a connection breaks may never have arrived, so
	// they are sent again on the next one. Peers drop the ones they already
	// have, and the limits stay well inside what their replay guard accepts.
	resendMax = 50
	resendAge = 2 * time.Minute

	// queueLen bounds how many frames can wait for the pacer.
	queueLen = 256

	// The relay disconnects anyone above 10 frames/s with a burst of 100.
	// Staying at half of that leaves room for clocks and network jitter.
	sendRate  = 5.0
	sendBurst = 50.0
)

// timing holds the intervals that tests need to shorten.
type timing struct {
	pingEvery   time.Duration // how often to check that the connection is alive
	pingTimeout time.Duration
	backoffMin  time.Duration
	backoffMax  time.Duration
	stableAfter time.Duration // a connection this old resets the backoff
}

var defaultTiming = timing{
	pingEvery:   25 * time.Second,
	pingTimeout: 10 * time.Second,
	backoffMin:  time.Second,
	backoffMax:  30 * time.Second,
	stableAfter: time.Minute,
}

// Client is one person's connection to an internet room.
type Client struct {
	url    string
	first  *websocket.Conn
	timing timing

	in     chan []byte // frames from the room, for Read
	out    chan *sent  // frames waiting to be sent
	online atomic.Bool

	mu          sync.Mutex
	unconfirmed []*sent // oldest first

	ctx       context.Context
	cancel    context.CancelFunc
	closing   chan struct{} // closed by Close: flush, say goodbye, stop
	finished  chan struct{} // closed when run returns
	closeOnce sync.Once
}

// sent is a frame the relay may not have received.
type sent struct {
	frame   []byte
	queued  time.Time // by the clock on the wall
	written time.Time // when it was written to the current connection, or zero
}

// newSent leaves out Go's monotonic clock reading (what Round(0) does): that
// clock can stop while a laptop sleeps, and would make hours-old frames look
// fresh when it wakes.
func newSent(frame []byte) *sent { return &sent{frame: frame, queued: time.Now().Round(0)} }

// expired reports whether a frame is too old to be worth sending: others would
// refuse it, and take our clock for wrong.
func (f *sent) expired() bool { return time.Since(f.queued) > resendAge }

// track adds a frame about to be written.
func (c *Client) track(f *sent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unconfirmed = append(c.unconfirmed, f)
	if n := len(c.unconfirmed); n > resendMax {
		c.unconfirmed = c.unconfirmed[n-resendMax:]
	}
}

func (c *Client) wrote(f *sent) {
	c.mu.Lock()
	f.written = time.Now()
	c.mu.Unlock()
}

// confirm forgets what was written before a ping that was answered: a connection
// delivers in order, so those frames arrived too.
func (c *Client) confirm(pinged time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unconfirmed = slices.DeleteFunc(c.unconfirmed, func(f *sent) bool {
		return !f.written.IsZero() && f.written.Before(pinged)
	})
}

// resend returns what a new connection has to send again.
func (c *Client) resend() []*sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unconfirmed = slices.DeleteFunc(c.unconfirmed, (*sent).expired)
	for _, f := range c.unconfirmed {
		f.written = time.Time{}
	}
	return slices.Clone(c.unconfirmed)
}

// Dial connects to a room. It fails right away if the relay can't be reached,
// so the caller can report that before taking over the screen. Call Start next.
func Dial(roomURL string) (*Client, error) {
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := dial(ctx, roomURL)
	if err != nil {
		cancel()
		return nil, err
	}
	c := &Client{
		url:      roomURL,
		first:    conn,
		timing:   defaultTiming,
		in:       make(chan []byte, queueLen),
		out:      make(chan *sent, queueLen),
		ctx:      ctx,
		cancel:   cancel,
		closing:  make(chan struct{}),
		finished: make(chan struct{}),
	}
	c.online.Store(true)
	return c, nil
}

// Start begins carrying frames and keeps the connection alive until Close.
// onState is called, from a single goroutine, with false each time the
// connection is lost and true each time it is restored.
func (c *Client) Start(onState func(online bool)) { go c.run(onState) }

// Send queues one frame for the room. A nil error means it was accepted for
// sending, not that anyone received it.
func (c *Client) Send(frame []byte) error {
	if !c.online.Load() {
		return ErrOffline
	}
	select {
	case c.out <- newSent(frame):
		return nil
	default:
		return ErrTooFast
	}
}

// Read blocks for the next frame from the room, copying it into buf. The
// address is always nil: the relay does not say who a frame came from.
func (c *Client) Read(buf []byte) (int, net.Addr, error) {
	select {
	case f := <-c.in:
		return copy(buf, f), nil, nil
	case <-c.ctx.Done():
		return 0, nil, net.ErrClosed
	}
}

// Pending is how many frames are still waiting to be sent.
func (c *Client) Pending() int { return len(c.out) }

// Discard drops what is still waiting to be sent, and returns how many frames
// that was.
func (c *Client) Discard() (n int) {
	for {
		select {
		case <-c.out:
			n++
		default:
			return n
		}
	}
}

// Close sends whatever is still queued and disconnects. Normally that is only
// the "leave" message, but after a long paste it can take a while.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		wait := flushTimeout + time.Duration(float64(c.Pending()+1)/sendRate*float64(time.Second))
		close(c.closing)
		select {
		case <-c.finished:
		case <-time.After(wait):
		}
		c.cancel()
	})
	return nil
}

// run owns the connection for the life of the client: serve until it breaks,
// then reconnect.
func (c *Client) run(onState func(bool)) {
	defer close(c.finished)
	conn, attempt := c.first, 0
	for {
		began := time.Now()
		c.serve(conn)
		c.online.Store(false)
		if c.stopped() {
			return
		}
		onState(false)
		// Only a connection that lasted counts as a recovery. Otherwise a relay
		// that accepts and then drops us would be retried at full speed.
		if time.Since(began) >= c.timing.stableAfter {
			attempt = 0
		}
		for conn = nil; conn == nil; attempt++ {
			select {
			case <-time.After(c.backoff(attempt)):
			case <-c.closing:
				return
			}
			conn, _ = dial(c.ctx, c.url) // any failure is worth retrying
		}
		c.online.Store(true)
		onState(true)
	}
}

// serve pumps frames both ways and returns once the connection is unusable.
func (c *Client) serve(conn *websocket.Conn) {
	ctx, cancel := context.WithCancel(c.ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		_ = conn.CloseNow()
		wg.Wait()
	}()
	conn.SetReadLimit(maxFrame)

	wg.Add(2)
	go func() { defer wg.Done(); c.keepalive(ctx, conn) }()
	go func() { defer wg.Done(); c.write(ctx, conn) }()

	for {
		kind, frame, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageBinary {
			continue
		}
		select {
		case c.in <- frame:
		case <-ctx.Done():
			return
		}
	}
}

// write sends queued frames at a pace the relay accepts. On failure it drops
// the connection, which ends serve's read loop and triggers a reconnect.
func (c *Client) write(ctx context.Context, conn *websocket.Conn) {
	pace := pacer{tokens: sendBurst, at: time.Now()}
	send := func(f *sent) bool {
		if f.expired() {
			return true
		}
		select {
		case <-time.After(pace.next(time.Now())):
		case <-ctx.Done():
			return false
		}
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		if err := conn.Write(wctx, websocket.MessageBinary, f.frame); err != nil {
			_ = conn.CloseNow()
			return false
		}
		c.wrote(f)
		return true
	}
	for _, f := range c.resend() {
		if !send(f) {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-c.out:
			c.track(f)
			if !send(f) {
				return
			}
		case <-c.closing:
			for {
				select {
				case f := <-c.out:
					c.track(f)
					if !send(f) {
						return
					}
				default:
					_ = conn.Close(websocket.StatusNormalClosure, "")
					return
				}
			}
		}
	}
}

// keepalive pings the relay so a dead connection (Wi-Fi gone, laptop asleep) is
// noticed within seconds rather than whenever TCP gives up. These are
// protocol-level pings: the relay answers them without waking the room, and
// they don't count toward its usage limits.
func (c *Client) keepalive(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(c.timing.pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			began := time.Now()
			pctx, cancel := context.WithTimeout(ctx, c.timing.pingTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				_ = conn.CloseNow()
				return
			}
			c.confirm(began)
		}
	}
}

func (c *Client) stopped() bool {
	select {
	case <-c.closing:
		return true
	default:
		return c.ctx.Err() != nil
	}
}

// backoff doubles from backoffMin to backoffMax. The random half keeps a full
// room from reconnecting in the same instant after a relay restart.
func (c *Client) backoff(attempt int) time.Duration {
	d := c.timing.backoffMax
	if attempt < 16 {
		d = min(d, c.timing.backoffMin<<attempt)
	}
	return d/2 + rand.N(d/2+1)
}

// pacer is a token bucket: sendBurst frames at once, then sendRate a second.
type pacer struct {
	tokens float64
	at     time.Time
}

// next spends one token and returns how long to wait before using it.
func (p *pacer) next(now time.Time) time.Duration {
	p.tokens = min(sendBurst, p.tokens+now.Sub(p.at).Seconds()*sendRate) - 1
	p.at = now
	if p.tokens >= 0 {
		return 0
	}
	return time.Duration(-p.tokens / sendRate * float64(time.Second))
}

// httpClient honors HTTPS_PROXY and friends, for office networks. It refuses
// redirects so a relay can't send people somewhere the link doesn't name.
var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func dial(ctx context.Context, roomURL string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, roomURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: http.Header{"User-Agent": {"lanchat"}},
	})
	if err == nil {
		return conn, nil
	}
	if resp != nil {
		switch {
		case resp.StatusCode == http.StatusConflict:
			return nil, errRoomFull
		case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
			return nil, errBusy
		default:
			return nil, errNotRelay
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, errors.New("the relay did not answer in time, check your internet connection")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // drop the long room URL from the message
	}
	return nil, fmt.Errorf("can't reach the relay: %w", err)
}
