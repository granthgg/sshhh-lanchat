# Architecture

This document is for people working on `lanchat`. For usage, see the
[README](../README.md).

## Design philosophy

On a LAN, `lanchat` has **no server and no state**. Every instance is a peer that
sends to and listens on a UDP multicast group derived from the room name. That
single decision drives everything else (internet rooms are the one exception,
covered in [their own section](#internet-rooms)):

- **Nothing to run or keep up.** Peers join and leave freely; the conversation
  can't "go down" because nobody is hosting it.
- **Truly ephemeral.** UDP is stateless — you only receive datagrams while you
  are listening, and nothing is ever written to disk.
- **Isolated by encryption, not by address.** Every datagram is encrypted with a
  key derived from `(room, passphrase)`. A wrong key simply fails to decrypt, so
  rooms cannot read each other even though they share one port.

## Package layout

```
cmd/lanchat/          CLI entry point — flags, usage, key resolution, wiring
internal/
  chat/               composition root: builds a session and runs the loops
  crypto/             key derivation + AES-256-GCM wire framing
  proto/              Msg record, replay guard, splitting, mentions
  roster/             presence tracking (who is here right now)
  transport/          UDP multicast + directed broadcast, interface tracking
  invite/             internet rooms: link format, room id + key derivation
  relay/              internet rooms: WebSocket client, reconnect, pacing
  ui/                 raw-mode line editor with Tab completion, thread-safe
                      printer, attention bell, boss-key decoy + replay buffer,
                      OSC 8 link rendering, key decoding, cell-width wrapping
relay/                the relay server, a Cloudflare Worker (JavaScript)
```

The dependency direction is strictly one-way — nothing in `internal/` imports
`chat`, and only `ui` and `chat` depend on `proto`:

```mermaid
graph TD
    main["cmd/lanchat"] --> chat
    chat --> crypto
    chat --> transport
    chat --> relay
    chat --> invite
    main --> invite
    chat --> roster
    chat --> proto
    chat --> ui
    ui --> proto
```

## Data flow

**Sending** a line typed by the user:

```
UI.commit → chat.handleLine → chat.post (one message per pasted line)
          → proto.Sanitize → Msg.SplitBody (pieces that fit JSON ≤ 1200 B)
          → Msg.EncodeBounded
          → crypto.Seal (AES-256-GCM)
          → transport.Send (multicast on every interface
                            + directed broadcast per subnet)
```

**Receiving** a datagram off the wire (64 KB read buffer, so an oversized frame
can never be truncated into a silent decrypt failure):

```
transport.Read → crypto.Open ─(wrong key)─▶ dropped
              → json.Unmarshal → drop own echo (a frame we remember sending)
              → proto.ReplayGuard ─(duplicate or too old)─▶ dropped
              → roster.Seen (presence, rename detection)
              → proto.Sanitize + clamp → UI.Chat / UI.Action
```

Duplicates are expected and normal: each message is sent over multicast on
every usable interface **and** as a directed-broadcast copy per subnet, and a
host may receive on several interfaces. `proto.ReplayGuard` recognizes a copy by
a hash of the encrypted frame, so each message is shown exactly once. It doesn't
go by the sender and sequence number written inside: anyone in the room could put
somebody else's there, and have that person's next messages dropped as copies.
(The sequence number is still sent, because versions up to 2.7.0 rely on it.)

## Wire format

Each datagram is a self-describing frame:

```
magic (4 bytes) │ nonce (12 bytes) │ AES-256-GCM ciphertext + tag
    "TC02"      │  random per-msg  │  encrypts the JSON-encoded proto.Msg
```

- The **key** is `PBKDF2-HMAC-SHA256(passphrase, salt="tchat-v2|room|"+room,
  210_000 iters, 32 bytes)`. Folding the room name into the salt means the same
  passphrase in two rooms yields two different keys.
- The **magic** tag lets `crypto.Open` reject foreign/corrupt packets cheaply
  before attempting decryption; bump it on any incompatible wire change.
- The **multicast group** is `239.255.<a>.<b>` where `(a, b)` is the first pair
  of `SHA-256("tchat-v2|group|"+room)` that doesn't collide with a well-known
  address in the scope (SSDP `239.255.255.250`, SLPv2 `239.255.255.253`) — a
  deterministic address that never shares a group with discovery chatter.
  Multicast TTL defaults to **1**, so datagrams never leave the local segment
  (raisable with `-ttl` for LANs that route multicast).
- **Frames never fragment.** `Msg.EncodeBounded` caps the JSON payload at
  1200 bytes (trimming only the body, at a UTF-8 rune boundary, with JSON's
  HTML escaping disabled so `<` can't 6×-inflate a frame); with the 32-byte
  frame overhead that is comfortably inside the 1472-byte UDP payload of a
  1500-MTU network. Fragmented UDP is the first casualty on real-world Wi-Fi,
  so this bound is what keeps long messages deliverable.

- **Length says little.** `proto.Pad` rounds the JSON up to a multiple of 256
  bytes with trailing spaces, which JSON parsers ignore, so older versions read
  padded frames too. A heartbeat and a short message have the same size.

## Untrusted text

Everything in a frame was written by somebody else, and holding the room key
doesn't make them honest. These keep a message from posing as something else:

- `proto.Sanitize` drops control codes (C0, C1) and direction overrides.
- `chat.CleanNick` removes characters that show as blank or as a bar, and requires
  something visible. `lookAlike` finds names that differ only in letters that look
  the same.
- Notices have neither a name nor the `│` (in stealth mode `:`) that every message
  has.
- `ui.wrapText` keeps text right of the name column. It counts the most cells a
  terminal is likely to use (`widest`), because padding a message until it wraps at the
  left edge could otherwise fake a whole line from someone else. Only a link may
  run past the edge, and `urlRe` ends a link at anything that looks blank. (Not
  covered: terminals set to show ambiguous-width characters as double.)
- `chat.showForged` warns when a message arrives under our own identity that we
  didn't send.

And these bound what a flood can cost: frames over 2 KB are ignored, the roster,
the replay memory and the color table have fixed limits, and joins are answered at
most once every 2 seconds, however many arrive.

## Network resilience

Naive multicast fails on real networks; `transport` layers its way around the
common failure modes:

| Scenario | Countermeasure |
| -------- | -------------- |
| Machine on Ethernet **and** Wi-Fi (two segments) | multicast is sent on *every* usable interface |
| Office Wi-Fi filters multicast (IGMP snooping, no querier) | a directed-broadcast copy (`x.y.z.255`) per subnet |
| Active VPN owns the default route | auto-detection skips point-to-point tunnels; directed broadcast never follows the default route |
| AP roam / sleep-wake / DHCP change | interfaces re-scanned every 20 s; group re-joined on new ones |
| Multi-subnet campus that routes multicast | `-ttl n` raises the TTL (default stays 1 for privacy) |
| Burst loss at the socket | 1 MB kernel receive buffer |
| Room hash colliding with SSDP/SLP groups | reserved 239.255.x.y pairs are skipped |

## Internet rooms

Multicast can't leave the LAN, and home routers block incoming connections, so
`lanchat share` and `lanchat join` meet at a relay that everyone connects *out*
to. `chat` sees both kinds of room through one small interface (`link`: Send,
Read, Close), implemented by `transport.Transport` and `relay.Client`. Frames
are sealed exactly as on a LAN before they reach either one.

```
link:  https://<relay>/#<secret>          secret = 16 random bytes, base64url

room id = HKDF-SHA256(secret, info "lanchat-net-v1|room")   → sent to the relay
key     = HKDF-SHA256(secret, info "lanchat-net-v1|key")    → never leaves the client
```

- **Why a fragment.** Browsers and HTTP clients don't send the part after `#`,
  so opening the link in a browser doesn't send the secret to the relay, and the
  page shown there has a Content-Security-Policy that blocks all requests. That
  protects against mistakes, not against a relay that was taken over: it could
  serve another page, which reads the fragment. `lanchat join` never loads a page.
- **No open rooms.** A LAN room without a passphrase has a key derived from its
  name, which is fine on trusted Wi-Fi and not on the internet. Here the secret
  is always random, and LAN flags such as `-k` are refused rather than ignored.
- **Replay protection.** A relay can't forge messages but could resend old ones.
  Internet messages carry their send time (`ts`, inside the encryption).
  `proto.ReplayGuard` refuses anything over 5 minutes from the local clock and
  remembers every frame for at least 10. Someone who just joined can still be shown
  a recording less than 5 minutes old, which is why a late message says when it was
  sent. Private LAN rooms do the same,
  but still accept frames without a `ts`, which is what versions up to 2.7.0 send
  there. Open LAN rooms have no `ts`: anyone can write to them anyway.
- **Reconnect.** `relay.Client` pings every 25 s, and after a drop retries with
  backoff from 1 to 30 s. `chat` then sends a `join`, which refills everyone's
  roster. Sends fail while offline, and the UI says so. Frames sent since the last
  answered ping may have been lost in the drop, so they are sent again (up to 50,
  at most 2 minutes old by the wall clock, which unlike the
  monotonic one counts sleep). Peers that did get them drop them as replays.
- **Pacing.** The relay disconnects anyone above 10 frames/s (burst 100). The
  client holds itself to half that, so pasting a lot of text is slow, not fatal.
  `/quit` waits for what is still queued; Ctrl-C and closing the window drop it.
- **Slower presence.** Heartbeats are 30 s with a 75 s timeout, and stop while
  the room is empty, because each one counts toward the relay's daily allowance.
  The WebSocket pings above don't count.

The relay (`relay/src/index.js`) maps each room id to one Durable Object that
copies every frame to the room's other connections. It uses the hibernation API,
so an idle room costs nothing while people stay connected. It never writes to
storage. Deployment and limits: [relay/README.md](../relay/README.md).

## Concurrency model

A running session has five long-lived goroutines plus the main loop:

| Goroutine        | Responsibility                                    |
| ---------------- | ------------------------------------------------- |
| `ui.Run`         | reads keystrokes, delivers finished lines         |
| `chat.recvLoop`  | decrypts and dispatches incoming datagrams        |
| `chat.presenceLoop` | sends a heartbeat ping every 4s (internet: 30s) |
| `chat.expireLoop`   | drops peers unheard-from past the TTL (13s; internet: 75s) |
| `transport.rescanLoop` | refreshes interfaces / multicast membership (LAN) |
| `relay.Client.run`  | keeps the relay connection up, with a reader, a writer and a pinger (internet) |
| main loop        | ranges over `ui.Lines`, handles input & commands  |

(plus at most one short-lived goroutine that answers joins — see Presence).

The `ui` package funnels **every** terminal write through a single mutex, so the
input editor and asynchronous incoming messages never interleave on screen. A
small goroutine reads runes from stdin so that `keyDecoder` can tell a lone Esc
from an escape sequence by time, and always reads a sequence to its end. Text is
measured in terminal cells, not runes (`width.go`), so wide characters don't
break the input line or the columns. `widetable.go` holds the Unicode data.
`transport` guards its interface lists with a mutex, since sends and re-scans
race. Cleanup (`chat.shutdown`) is guarded by a `sync.Once` and is safe to
trigger from a signal (SIGINT/SIGTERM/SIGHUP), an EOF, or `/quit`; it never
exits the process itself, so `Run` returns normally.

## Presence

Presence is soft state. A peer is considered present when heard from, and
dropped after `presenceTTL` (13s) with no traffic — which also cleanly handles
ungraceful exits (closed laptop, dropped Wi-Fi) where no `leave` was ever sent.
Heartbeat pings every 4s keep otherwise-quiet peers alive.

Two refinements keep the roster feeling instant:

- **Join pong.** On receiving a `join`, every peer answers with one ping after
  a random 100–400 ms delay, so a newcomer's `/who` is accurate within ~½ s
  instead of one heartbeat interval. The jitter prevents a reply storm in a
  full room. Answers keep 2 s apart, and one serves everyone who joined meanwhile.
- **Rename detection.** `roster.Seen` returns the previously known nickname;
  when it differs, the client announces "alice is now alicia" — so `/nick` is
  visible to everyone, not just the person renaming.

## Testing

Unit tests live beside the code they cover:

- `internal/crypto` — seal/open round-trip, and the critical property that a
  frame for one room/passphrase cannot be opened under another.
- `internal/proto` — the replay guard (repeats, age, bounded memory), the control-character sanitizer,
  rune-boundary-safe byte clamping, lossless splitting of long text that keeps
  links whole, the
  size-bounded encoder (budget, validity, no HTML escaping), and whole-word
  mention matching.
- `internal/roster` — join/rename/leave/expire semantics and stable ordering.
- `internal/transport` — deterministic room→group mapping, reserved-group
  avoidance, and directed-broadcast address math.
- `internal/ui` — key decoding (nothing left over, nothing swallowed), editing,
  pasting, wrapping and the one-row input line on random text, Tab-completion
  mechanics (suffixes, cycling, mid-line tails), the boss-mode replay buffer (held lines, silence, cap),
  speaker-color assignment (distinct while slots last, stable across renames,
  released on leave), and link handling (URL detection and punctuation
  trimming, OSC 8 rendering, the http(s)-only open gate, and the raw-mode-only
  rule that keeps piped output plain).
- `internal/invite` — link round-trips, tolerance for messy pastes, rejection of
  damaged links, fixed derivation vectors, and that the room URL leaks nothing.
- `internal/relay` — delivery, reconnect, dead-connection detection, flushing the
  queue, error messages, and staying under the relay's rate limit. Set
  `LANCHAT_TEST_RELAY` to also run against a real relay.
- `relay/test` — the relay itself in Cloudflare's local runtime: fan-out, room
  isolation, limits, and the invite page's security headers (`npm test`).
- `internal/chat` — replay refusal, a hostile person in the room (`hostile_test.go`:
  forged senders, floods, oversized frames, deceptive names), completion filtering, command-candidate rules, /snooze
  duration parsing/formatting, and the bell-snooze replace-and-expire
  semantics.

```sh
go test -race ./...
```
