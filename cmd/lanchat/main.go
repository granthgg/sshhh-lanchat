// Command lanchat is an ephemeral, encrypted terminal chat. On a LAN it needs
// no server: everyone who runs it with the same room and passphrase is tuned
// to the same channel, like a walkie-talkie. Messages are sent over UDP
// multicast, never stored, and only seen by sessions that are open at the time.
//
// "lanchat share" opens a room over the internet instead and prints a link for
// others to join with. Those messages pass, still encrypted, through a relay.
//
// Quick start:
//
//	lanchat                        # join the open "lobby" room
//	lanchat -r team -ask           # a private room; asks for the passphrase
//	lanchat -n alice               # set your name
//	lanchat share                  # an internet room; prints an invite link
//	lanchat join "<link>"          # join one
//
// In-session commands: /who /nick /me /snooze /open /invite /clear /boss /help /quit
// Press Ctrl-B at any time to instantly hide the screen (boss key), and Ctrl-O
// to open the most recently shared link.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/granthgg/sshhh-lanchat/internal/chat"
	"github.com/granthgg/sshhh-lanchat/internal/invite"
	"github.com/granthgg/sshhh-lanchat/internal/ui"
)

const version = "2.7.0"

// defaultRelay is where "lanchat share" opens rooms unless -relay or
// LANCHAT_RELAY says otherwise. If you build your own version, point it at a
// relay of your own (see relay/README.md): everyone who uses it shares that
// relay's daily allowance. "lanchat join" never needs it, because the link
// names its relay.
const defaultRelay = "https://lanchat.sshhh-lanchat.workers.dev"

func main() {
	ui.EnableVirtualTerminal() // Windows: turn on ANSI + UTF-8; no-op elsewhere

	o, err := parseArgs(os.Args[1:])
	switch {
	case errors.Is(err, flag.ErrHelp):
		return // usage was already printed
	case err != nil:
		fmt.Fprintln(os.Stderr, "lanchat: "+err.Error())
		fmt.Fprintln(os.Stderr, "run lanchat -h for help")
		os.Exit(2)
	}
	switch {
	case o.showVersion:
		fmt.Println("lanchat", version)
		return
	case o.command == "help":
		usage()
		return
	}

	cfg := o.cfg
	switch o.command {
	case "share":
		inv, err := invite.New(o.relay)
		if err != nil {
			fatal(err.Error())
		}
		cfg.Invite, cfg.ShowInvite = &inv, true
	case "join":
		link := o.link
		if link == "" {
			if link, err = readHidden("invite link (hidden as you paste): "); err != nil {
				fatal("could not read the link: " + err.Error())
			}
		}
		inv, err := invite.Parse(link)
		if err != nil {
			fatal(err.Error())
		}
		cfg.Invite, cfg.KeyVisible = &inv, o.link != ""
	default:
		if cfg.Passphrase, err = resolveKey(o.key, o.ask); err != nil {
			fatal(err.Error())
		}
		cfg.KeyVisible = o.key != ""
	}
	if err := chat.Run(cfg); err != nil {
		fatal(err.Error())
	}
}

// options is the parsed command line.
type options struct {
	command     string // "" (LAN room), "share", "join" or "help"
	link        string // join: the invite link, or "" to prompt for it
	relay       string // share: the relay to open the room on
	key         string
	ask         bool
	showVersion bool
	cfg         chat.Config // everything else; Invite and Passphrase come later
}

// lanOnly are the flags that mean nothing in an internet room. They are
// refused there rather than ignored: someone who passes -k expects it to
// protect the room.
var lanOnly = map[string]bool{
	"room": true, "r": true, "key": true, "k": true, "ask": true,
	"iface": true, "ttl": true, "no-broadcast": true,
}

// parseArgs reads the command line. Flags may come before or after the
// command and its link.
func parseArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("lanchat", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // main prints the error once, without the full usage
	fs.Usage = func() {}
	var (
		nick    = fs.String("nick", defaultNick(), "")
		noBcast = fs.Bool("no-broadcast", false, "")
		noBell  = fs.Bool("no-bell", false, "")
	)
	fs.StringVar(&o.cfg.Room, "room", "lobby", "")
	fs.StringVar(&o.key, "key", "", "")
	fs.BoolVar(&o.ask, "ask", false, "")
	fs.StringVar(&o.cfg.Iface, "iface", "", "")
	fs.IntVar(&o.cfg.TTL, "ttl", 1, "")
	fs.BoolVar(&o.cfg.Color, "color", false, "")
	fs.BoolVar(&o.cfg.Stealth, "stealth", false, "")
	fs.StringVar(&o.cfg.Prompt, "prompt", "", "")
	fs.BoolVar(&o.cfg.NoUpdateCheck, "no-update-check", false, "")
	fs.BoolVar(&o.showVersion, "version", false, "")
	fs.StringVar(&o.relay, "relay", "", "")
	// Short aliases.
	fs.StringVar(&o.cfg.Room, "r", o.cfg.Room, "")
	fs.StringVar(nick, "n", *nick, "")
	fs.StringVar(&o.key, "k", "", "")

	// The flag package stops at the first non-flag, so step over each one.
	var words []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				usage()
			}
			return o, err
		}
		if fs.NArg() == 0 {
			break
		}
		words = append(words, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	if len(words) > 0 {
		o.command, words = words[0], words[1:]
	}
	switch o.command {
	case "", "share", "help":
	case "version":
		o.showVersion = true
	case "join":
		if len(words) > 0 {
			o.link, words = words[0], words[1:]
		}
	default:
		if !strings.Contains(o.command, "#") {
			return o, errUnknownCommand
		}
		o.command, o.link = "join", o.command // a bare invite link
	}
	if len(words) > 0 {
		return o, errExtraWords
	}

	var misused error
	fs.Visit(func(f *flag.Flag) {
		switch {
		case (f.Name == "key" || f.Name == "k") && o.key == "":
			misused = errEmptyKey
		case o.command != "" && lanOnly[f.Name]:
			misused = fmt.Errorf("-%s only applies to LAN rooms: in an internet room the link itself is the key", f.Name)
		case o.command != "share" && f.Name == "relay":
			misused = errors.New("-relay only applies to: lanchat share")
		}
	})
	if misused != nil {
		return o, misused
	}

	if o.command == "share" {
		for _, fallback := range []string{os.Getenv("LANCHAT_RELAY"), defaultRelay} {
			if o.relay == "" {
				o.relay = fallback
			}
		}
		if o.relay == "" {
			return o, errors.New("no relay is set up yet: pass -relay https://your-relay or set LANCHAT_RELAY (see relay/README.md)")
		}
	}

	o.cfg.Nick = chat.CleanNick(*nick)
	if o.cfg.Nick == "" {
		o.cfg.Nick = "anon"
	}
	if o.cfg.Prompt == "" {
		o.cfg.Prompt = "» "
		if o.cfg.Stealth {
			o.cfg.Prompt = "$ "
		}
	}
	o.cfg.Broadcast = !*noBcast
	o.cfg.Bell = !*noBell
	o.cfg.Version = version
	return o, nil
}

// Neither of these repeats what was typed. It may be an invite link or a piece of
// one, and that is a secret: errors get pasted into bug reports.
var (
	errUnknownCommand = errors.New("unknown command: the commands are share, join, help and version")
	errExtraWords     = errors.New("unexpected argument. Put quotes around an invite link, or a name with spaces")
)

// errEmptyKey refuses a blank passphrase. Asking for one means wanting a private
// room, and a blank one (often an unset variable) would open it to everybody.
var errEmptyKey = errors.New("the passphrase is empty, which would leave the room open to anyone. For an open room, leave out -k and -ask")

// resolveKey picks the passphrase from, in order: -key flag, CHAT_KEY env, or an
// interactive no-echo prompt when -ask was given. Passing secrets on the command
// line is discouraged (they linger in shell history and process lists) so
// CHAT_KEY or -ask are preferred.
//
// A failed -ask is an error, never a fallback: the user asked for a private
// room, and silently opening an unencrypted one instead would betray that.
func resolveKey(flagKey string, ask bool) (string, error) {
	if flagKey != "" {
		return flagKey, nil
	}
	if env := os.Getenv("CHAT_KEY"); env != "" {
		return env, nil
	}
	if ask {
		key, err := readHidden("room passphrase: ")
		if err != nil {
			return "", fmt.Errorf("could not read the passphrase (-ask needs an interactive terminal): %w", err)
		}
		if key == "" {
			return "", errEmptyKey
		}
		return key, nil
	}
	return "", nil // open room
}

// readHidden prompts on the terminal and reads a line without echoing it.
func readHidden(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return strings.TrimSpace(string(b)), err
}

func defaultNick() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" { // Windows
		return u
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		if i := strings.IndexByte(h, '.'); i > 0 {
			return h[:i]
		}
		return h
	}
	return "anon"
}

func usage() {
	fmt.Printf(`lanchat %s — ephemeral encrypted terminal chat

usage: lanchat [flags]                 chat on this LAN, no server
       lanchat share [flags]           open an internet room and print its link
       lanchat join "<link>" [flags]   join an internet room; leave the link out
                                       to paste it hidden

flags:
  -n, -nick <name>   your display name (default: your username)
      -color         colorize nicknames
      -stealth       disguise the prompt as a shell "$ "
      -prompt <str>  custom input prompt
      -no-bell       don't ring the terminal bell on new messages
      -no-update-check
                     don't check GitHub for a newer release
      -version       print version

LAN rooms only:
  -r, -room <name>   channel to join (default "lobby")
  -k, -key  <phrase> room passphrase (prefer -ask, or CHAT_KEY in scripts)
      -ask           prompt for the passphrase without echoing it
      -iface <name>  pin a network interface (default: auto-detect)
      -ttl <n>       multicast TTL; raise above 1 only on LANs that route
                     multicast between subnets (default 1)
      -no-broadcast  disable the broadcast fallback

lanchat share only:
      -relay <url>   use your own relay (or set LANCHAT_RELAY)

examples:
  lanchat                             join the open "lobby"
  lanchat -r team -ask                private room, prompt for passphrase
  lanchat -n alice -color             named, with colored nicks
  lanchat share -n alice              internet room; send the link to friends

in session: type a message and press Enter to send
            /who  /nick <name>  /me <action>  /snooze [time|off]  /open  /invite
            /clear  /boss  /quit
            Tab completes names & commands; Ctrl-B hides the screen (boss key)
            URLs are clickable; Ctrl-O (or /open) opens the last link shared
`, version)
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "lanchat: "+msg)
	os.Exit(1)
}
