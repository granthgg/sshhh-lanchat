<div align="center">

<pre>
███████ ███████ ██   ██ ██   ██ ██   ██       ██       █████  ███    ██  ██████ ██   ██  █████  ████████
██      ██      ██   ██ ██   ██ ██   ██       ██      ██   ██ ████   ██ ██      ██   ██ ██   ██    ██
███████ ███████ ███████ ███████ ███████ █████ ██      ███████ ██ ██  ██ ██      ███████ ███████    ██
     ██      ██ ██   ██ ██   ██ ██   ██       ██      ██   ██ ██  ██ ██ ██      ██   ██ ██   ██    ██
███████ ███████ ██   ██ ██   ██ ██   ██       ███████ ██   ██ ██   ████  ██████ ██   ██ ██   ██    ██

<i># sshhh · that's an instruction: keep it quiet.</i>
</pre>

**Ephemeral, encrypted terminal chat for your LAN.**

No server · no accounts · nothing on disk — close the window and it never happened.<br>
Friends somewhere else? [Share a link](#chat-over-the-internet) and chat over the internet.

[![CI](https://github.com/granthgg/sshhh-lanchat/actions/workflows/ci.yml/badge.svg)](https://github.com/granthgg/sshhh-lanchat/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/granthgg/sshhh-lanchat?sort=semver)](https://github.com/granthgg/sshhh-lanchat/releases/latest)
[![Go Report Card](https://goreportcard.com/badge/github.com/granthgg/sshhh-lanchat)](https://goreportcard.com/report/github.com/granthgg/sshhh-lanchat)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

🌐 **[sshhh-lanchat.tech](https://sshhh-lanchat.tech/)** · [Install](#install) · [Commands & keys](#commands--keys) · [How it works](#how-it-works) · [Security](#security-model)

</div>

Talk to people on the **same Wi-Fi** straight from a terminal. **sshhh-lanchat**
is a single ~6 MB binary — the `lanchat` command — with no runtime
dependencies. Everyone who runs it with the same
**room** and **passphrase** is in the same conversation, like tuning a
walkie-talkie to a channel. Messages are encrypted on the wire and exist only
while your window is open; the UI reads like log output, and one keystroke
swaps it for a fake build if someone walks by.

```
  lanchat 2.8.0 — ephemeral encrypted LAN chat
  ────────────────────────────────────────────────────────────────
  room   "lobby" · OPEN — anyone on this Wi-Fi can read it
  you    "granth" · rename with /nick <name>
  send   type a message and press Enter — the room sees it live
  keys   /help · /quit · Tab = complete · Ctrl-B = instant hide
  saved  nothing — messages exist only while the window is open
  ────────────────────────────────────────────────────────────────
  tip: add -ask to go private — then share the room name and passphrase
  waiting for messages…

14:22:03       granth │ hello, anyone around?
14:22:04        naman │ hey! yes
» ▏
```

## Quick start

```sh
lanchat                 # join the open room "lobby"
lanchat -r team -ask    # private room: asks for a passphrase, which everyone in it needs
```

Type a message and press Enter; `/help` lists the commands, and `/quit` (or
Ctrl-C) leaves. Add `-color` to
give every person their own stable color — no two people in the room share
one, even with the same name. Pick a long passphrase, such as four random words:
short ones can be guessed from recorded traffic.

## Chat over the internet

For people who aren't on your Wi-Fi, open a room with a link:

```sh
lanchat share            # opens a room and prints the command to join it
```

```sh
lanchat join "https://lanchat.sshhh-lanchat.workers.dev/#<secret>"
```

Send the join command to whoever you want there. Everything else works as it
does on a LAN, and `/invite` shows the command again. Opening the link in a
browser shows how to install lanchat and join; joining takes a computer, not a
phone.

These rooms go through a **relay**: a small program that passes messages between
people whose networks can't reach each other directly. lanchat comes with one
set up, so there is nothing to configure. It runs on a free plan with a daily
limit that everyone shares. To run your own, see
[relay/README.md](relay/README.md), then use `-relay <address>` or the
`LANCHAT_RELAY` environment variable. People who join don't need either, because
the link names the relay.

- **The relay can't read anything.** Messages are encrypted on your computer. The key is the part of the link after the `#`, which is never sent to the relay.
- **The link is the key.** Anyone who has it can read the room and join it, so share it privately. To shut someone out, start a new room.
- **Keep it out of your shell history** by running `lanchat join` on its own and pasting the link when asked.
- **Dropped connections come back by themselves.** Anything you type while offline is marked "not sent".

## Install

**One command (recommended)** — fetches the latest release binary for your
machine, **verifies its SHA-256 checksum**, and puts `lanchat` on your PATH.
No Go, no git, no SmartScreen/Gatekeeper popups:

```sh
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.sh | sh
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.ps1 | iex
```

Sharing with friends? Send them the one-liner for their OS — one paste in a
terminal installs it, checksum-verified.

<details>
<summary><b>Manual download</b> — grab a binary from the latest release</summary>

Download the file for your system from the **[latest release »](https://github.com/granthgg/sshhh-lanchat/releases/latest)**:

| Your system | File to download |
|---|---|
| Windows (most PCs) | `lanchat-windows-amd64.exe` |
| Windows (ARM) | `lanchat-windows-arm64.exe` |
| Mac (Apple Silicon · M1–M4) | `lanchat-macos-arm64` |
| Mac (Intel) | `lanchat-macos-amd64` |
| Linux (x86-64) | `lanchat-linux-amd64` |
| Linux (ARM) | `lanchat-linux-arm64` |

**Windows** — rename it to `lanchat.exe` and run it. When SmartScreen warns,
click **More info → Run anyway**.

**macOS / Linux** — in your downloads folder:

```sh
chmod +x lanchat-*                                     # make it runnable
xattr -d com.apple.quarantine lanchat-* 2>/dev/null    # macOS only: clear the "unverified developer" block
mv lanchat-macos-arm64 ~/.local/bin/lanchat            # optional: put it on your PATH (use your file's name)
```

> **Why does the OS warn "unknown publisher"?** The binaries aren't
> code-signed (that requires paid identity verification). Unsigned ≠ unsafe:
> every release is built by GitHub CI from the public, tagged source, and
> `checksums.txt` on the release page lets you verify your download
> byte-for-byte — `Get-FileHash <file>` on Windows, `shasum -a 256 <file>` on
> macOS/Linux. The one-line installer above skips the popup entirely (it only
> screens browser downloads) and checks the checksum for you.
</details>

<details>
<summary><b>Go install / build from source</b> — needs Go 1.21+, which fetches the exact version by itself</summary>

**`go install`** (drops `lanchat` into `$(go env GOPATH)/bin` — make sure it's on your PATH):

```sh
go install github.com/granthgg/sshhh-lanchat/cmd/lanchat@latest
```

**Build from source with the installer** (puts `lanchat` on your PATH for you):

```sh
git clone https://github.com/granthgg/sshhh-lanchat.git
cd sshhh-lanchat && ./scripts/install.sh
# Windows: powershell -ExecutionPolicy Bypass -File scripts\install.ps1
```

If the *same* terminal you installed from still says `command not found`, it
cached the old PATH — open a new terminal (or run `hash -r`).
</details>

## Uninstall

`lanchat` stores nothing on disk — no config, no history, no data — so removing
it is just deleting the binary and undoing the PATH entry the installer added.
One command does both, and reverses every install method above:

```sh
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/uninstall.sh | sh
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/uninstall.ps1 | iex
```

Already have the repo cloned? Run it locally instead:

```sh
./scripts/uninstall.sh                                          # macOS / Linux
powershell -ExecutionPolicy Bypass -File scripts\uninstall.ps1  # Windows
```

Afterward, open a new terminal (or run `hash -r`) so the PATH change takes
effect. Installed with `go install`? That copy lives in `$(go env GOPATH)/bin`,
and the uninstaller removes it too.

## Commands & keys

| Command | Action |
|---------|--------|
| *(just type)* | send a message |
| `/who` | list who's here right now |
| `/nick <name>` | change your display name, spaces allowed (keeps your color) |
| `/me <action>` | send an action, e.g. `* alice waves` |
| `/snooze [time\|off]` | pause the message bell — `/snooze` = 15 min, `/snooze 1h`, `/snooze off` |
| `/open` | open the most recently shared link in your browser |
| `/invite` | show the join command again (internet rooms) |
| `/clear` | clear the screen |
| `/boss` | hide behind fake build output |
| `/quit` | leave |
| `/help` | list all of this in the chat |
| **Tab** | complete nicknames (also after `@`) and commands — press again to cycle matches |
| **Ctrl-B** | **instant boss key** — hide immediately, any key but Up and Down restores |
| **Ctrl-O** | open the most recently shared link |

Lines mentioning **your name** are shown in bold, and every arriving message
rings the **terminal bell** — in a background window that badges the Dock icon
(macOS), marks the tab (iTerm2, tmux), or flashes the taskbar (Windows
Terminal). `/snooze` quiets it for a while; `-no-bell` for the whole session.
The usual editing keys work: arrows (move / history), Ctrl- or Option-arrows
(by word), Home/End, Ctrl-A/E, Ctrl-U, Ctrl-K, Ctrl-W, Ctrl-L.

**Pasting** doesn't send anything by itself. Pasted lines wait on the input line,
with `↵` between them, until you press Enter; each then goes out as its own
message. (A few old terminals, such as the Linux text console, can't mark a paste.
There each line break still counts as Enter.) A message too long for one packet is sent as several.

In an internet room, a long paste goes out over some seconds. `/quit` finishes it
first; Ctrl-C stops it.

**Links.** URLs in a message are underlined and **clickable** (click or
⌘/Ctrl-click, depending on your terminal) in iTerm2, WezTerm, kitty, GNOME
Terminal, Konsole and Windows Terminal; `/open` — or **Ctrl-O** — opens the
last one shared without reaching for the mouse. Terminals that don't do
hyperlinks simply show the plain URL, so nothing breaks. **Sending a picture?**
Paste its link: image URLs are tagged `[image]` so they read at a glance. In
`-stealth` the decoration is dropped and links stay flat log text.

## Flags

`-r`, `-k`, `-ask`, `-iface`, `-ttl` and `-no-broadcast` are for LAN rooms only.

| Flag | Meaning | Default |
|------|---------|---------|
| `-r`, `-room <name>` | Channel to join | `lobby` |
| `-n`, `-nick <name>` | Your display name | your username |
| `-k`, `-key <phrase>` | Room passphrase (see note) | none (open room) |
| `-ask` | Prompt for the passphrase without echoing it | off |
| `-iface <name>` | Pin a network interface | auto-detect |
| `-ttl <n>` | Multicast TTL; raise above 1 only on LANs that route multicast between subnets | `1` |
| `-color` | Colorize nicknames | off |
| `-stealth` | Disguise the prompt as a shell `$ ` | off |
| `-prompt <str>` | Custom input prompt | `» ` |
| `-no-broadcast` | Disable the broadcast fallback | off |
| `-no-bell` | Don't ring the terminal bell on new messages | off |
| `-no-update-check` | Don't check GitHub for a newer release on start | off |
| `-relay <url>` | Use your own relay for `lanchat share` (or set `LANCHAT_RELAY`) | built in |
| `-version` | Print version | |

> **Passphrases:** prefer `-ask` or the `CHAT_KEY` environment variable over
> `-k` — anything on the command line is visible in shell history and the
> process list.

## The boss key

Press **Ctrl-B** (or type `/boss`) and the screen is instantly replaced with
plausible build output ending at a shell prompt. While hidden, nothing pops up
and nothing beeps — incoming messages are held in memory (never on disk) and
**replayed the moment you come back** (last 500 lines). Any key but Up and
Down restores the chat as you left it, and scrolling up while hidden doesn't show it
in terminals with an alternate screen (nearly all of them). Run with `-stealth` to disguise the normal prompt as a shell too —
chat lines then render as flat, logger-style output and the bell stays off.

## How it works

This describes LAN rooms, the default. [Internet rooms](#chat-over-the-internet)
send the same encrypted messages through a relay instead.

There is **no host and no server**. Every instance sends and receives on a UDP
**multicast** group derived from the room name — so there's nothing to keep
running, nothing sent before you joined is visible, nothing is ever stored,
and the idle footprint is ~0 CPU and a few MB. Every datagram is encrypted
with **AES-256-GCM** using a key derived from room + passphrase (PBKDF2), and
traffic uses TTL 1 by default so it never leaves the local segment.

Delivery is layered to survive messy real-world LANs:

- Multicast goes out on **every usable interface**, so a machine on Ethernet and Wi-Fi reaches peers on either segment.
- A **directed-broadcast** copy per subnet is the fallback for networks that filter multicast; duplicates are de-duplicated automatically.
- Interfaces are **re-scanned every 20 s** — roaming between access points, waking from sleep, or switching networks needs no restart.
- **VPN tunnels are skipped** during auto-detection so chat stays on the LAN (`-iface` overrides).
- Messages are size-bounded so a frame **never fragments** — fragments are the first thing unreliable Wi-Fi drops.

**Update notices.** On start, `lanchat` makes one HTTPS GET to the GitHub
Releases API and, if a newer stable release is out, prints a dim system notice
with the one-line installer for your platform. In a LAN room it's the only
internet traffic the program makes — chat itself never leaves the LAN — and it
carries no identifying data, times out in a few seconds, and fails silently when offline.
Stealth mode skips it, and `-no-update-check` disables it permanently.

Wire format, package layout, and threading model: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Security model

**Protects against:**

- **Reading along.** Without the passphrase or invite link, the packets of a **private** or internet room are unreadable (AES-256-GCM). They come in a few fixed sizes, so length says little either.
- **Tampering and replays.** In those rooms a changed packet is refused, and so is a recorded one sent again, or anything more than 5 minutes old. Someone who has just joined can still be shown a younger one; a message that took over a minute says when it was sent.
- **Forged screens.** A message can't inject terminal codes, reverse its text direction, or run on into something that looks like a separate line from someone else. lanchat's own notices have no name, which every message has, so none can pass for one.
- **Disruption from inside.** Someone in the room can't silence others by forging their messages, or use up their computer's memory by inventing people. They can still be a nuisance: anyone in a room can post as much as they like.
- **Shoulder-surfing**, a little: the boss key and the log-like format.

**Does *not* provide:**

- **Privacy in open rooms.** With no passphrase, the key derives from the room name alone — treat an open room as a public channel on that LAN. The startup banner tells you which mode you're in.
- **Identity.** Anyone in the room can use any nickname; there is no proof that "alice" is Alice. lanchat warns when two people go by the same name or one that looks the same, and warns you when someone sends messages under your identity.
- **Strength beyond your passphrase.** Someone who recorded a private LAN room can try passphrases against the recording for as long as they like. Use four or more random words; lanchat warns about short ones. Internet rooms always use a random 128-bit secret.
- **Protection from people you invited.** Everyone in a room holds the same key, so anyone who has it can read, write and pass it on. To shut someone out, start a new room.
- **Forward secrecy or message signing.** It's a lightweight LAN toy, not Signal — don't send anything you wouldn't say out loud in the office.

**Internet rooms.** The relay never gets the key, so it can't read or forge
messages. It can see IP addresses, when messages are sent and roughly how big they
are, and it can delay or drop them. One caution: the page that an invite link shows
in a browser comes from the relay, so opening it there trusts whoever runs the
relay. Joining with `lanchat join` doesn't.

**Older versions.** Up to 2.7.0, messages in a private LAN room carried no send
time. They are still accepted, so replay protection there is only complete once
everyone has updated. Those versions also lack the protections against people
inside the room: someone there can make a 2.7.0 user miss another's messages.

The only terminal codes ever written are the ones lanchat generates itself, after
cleaning the text: the styling and the clickable-link wrapper. `/open` refuses to
launch anything that isn't an `http`/`https` URL.

**Checking a download.** The installers refuse any file that doesn't match the
release's published checksum. Releases after 2.7.0 also carry a signed public
record of the commit and workflow that built them, which you can check with the
[GitHub CLI](https://cli.github.com):

```sh
gh attestation verify <file> --repo granthgg/sshhh-lanchat
```

## Troubleshooting

**`command not found: lanchat`** right after installing — the terminal cached
its old PATH. Open a new terminal (or run `hash -r`).

**Same Wi-Fi but can't see each other?**

1. **Same room *and* passphrase?** A different passphrase is a different key — open and private rooms of the same name don't mix.
2. **Firewall.** Say yes when macOS/Windows asks on first run (Private networks on Windows).
3. **AP isolation / guest Wi-Fi** blocks clients from talking to each other — nothing on the device can fix that; use a trusted network.
4. **Multicast-filtering office Wi-Fi** is detected ("couldn't join multicast" in the banner) and sshhh-lanchat falls back to directed broadcast automatically. If both are blocked, that's AP isolation — see 3.
5. **Different subnets.** TTL 1 keeps traffic on one segment by design; if your network routes multicast between subnets, `-ttl 4` lets frames cross.
6. **VPN.** Auto-detection skips tunnels; to chat over a multicast-capable tunnel, pin it with `-iface utun3` (names via `ifconfig` / `ip addr` / `ipconfig`).
7. **Debug:** run with `CHAT_DEBUG=1` to print received-packet diagnostics to stderr.

**Trouble in an internet room?**

- **"can't reach the relay"** — check your connection. Some office networks block `workers.dev` addresses; lanchat follows the `HTTPS_PROXY` environment variable if your network needs a proxy.
- **"ignoring a message from …"** — one of your computers has the wrong time. Turn on automatic date and time on both.
- **`lanchat join` opens the "lobby" instead** — that copy of lanchat is too old to know the command. Update it.

## Limitations (by design)

- **Best-effort delivery.** UDP can drop a packet on a congested network; a missed line is simply missed — it matches the ephemeral, no-storage model, and the multicast + broadcast layering makes loss rare.
- **Single LAN segment by default.** TTL 1 won't cross routers — it's a *local* chat (see `-ttl`, or [share a link](#chat-over-the-internet) to go further).
- **Text only.** A message is one small, never-fragmented datagram, so file and image *bytes* never cross the wire — share a link instead (image URLs are tagged `[image]`). That bound is exactly what keeps delivery reliable on flaky Wi-Fi.
- **Multiple instances on one macOS machine** share a socket, so which window receives a looped-back packet can be unreliable. One instance per machine — normal use — is unaffected.

## Development

```sh
make build      # build ./lanchat for this machine
make test       # unit tests (crypto round-trip, room isolation, replays, sanitizer)
make vet        # go vet ./...
make cross      # binaries for all desktop targets into dist/
```

Standard Go layout: `cmd/lanchat/` is the CLI entry point, and
`internal/{chat,crypto,proto,roster,transport,ui}` hold the session loop,
key derivation + AES-GCM sealing, message records/replay guard, presence tracking,
UDP multicast/broadcast, and the raw-mode terminal UI.
`internal/{invite,relay}` add invite links and the internet connection, and
`relay/` is the Cloudflare program. Zero third-party crypto — encryption is
Go's standard library; `golang.org/x/{net,term,sys}` and
`github.com/coder/websocket` are the only dependencies. Deeper tour in
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md); the release process (push a
version tag, CI builds + checksums + publishes) in
[docs/RELEASING.md](docs/RELEASING.md).

## License

[MIT](LICENSE) © Granth Gaurav
