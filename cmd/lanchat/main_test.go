package main

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

const testLink = "https://relay.example.dev/#AAECAwQFBgcICQoLDA0ODw"

func parse(t *testing.T, line ...string) options {
	t.Helper()
	o, err := parseArgs(line)
	if err != nil {
		t.Fatalf("parseArgs(%q): %v", line, err)
	}
	return o
}

func TestParseLANDefaults(t *testing.T) {
	o := parse(t)
	if o.command != "" || o.cfg.Room != "lobby" || o.cfg.TTL != 1 ||
		!o.cfg.Broadcast || !o.cfg.Bell || o.cfg.Prompt != "» " || o.cfg.Nick == "" {
		t.Errorf("unexpected defaults: %+v", o)
	}
	o = parse(t, "-r", "team", "-k", "pw", "-n", "alice", "-stealth", "-no-broadcast", "-no-bell")
	if o.cfg.Room != "team" || o.key != "pw" || o.cfg.Nick != "alice" ||
		o.cfg.Prompt != "$ " || o.cfg.Broadcast || o.cfg.Bell {
		t.Errorf("flags not applied: %+v", o)
	}
}

// Flags work on either side of the command and the link.
func TestParseFlagPositions(t *testing.T) {
	for _, line := range [][]string{
		{"join", testLink, "-n", "bob", "-color"},
		{"join", "-n", "bob", "-color", testLink},
		{"-n", "bob", "join", "-color", testLink},
		{"-color", "-n", "bob", "join", testLink},
	} {
		o := parse(t, line...)
		if o.command != "join" || o.link != testLink || o.cfg.Nick != "bob" || !o.cfg.Color {
			t.Errorf("parseArgs(%q) = %+v", line, o)
		}
	}
	if o := parse(t, "join"); o.command != "join" || o.link != "" {
		t.Errorf("join without a link should prompt for it, got %+v", o)
	}
}

func TestParseRelayPrecedence(t *testing.T) {
	t.Setenv("LANCHAT_RELAY", "https://env.example.dev")
	if o := parse(t, "share"); o.relay != "https://env.example.dev" {
		t.Errorf("relay = %q, want the environment's", o.relay)
	}
	if o := parse(t, "share", "-relay", "https://flag.example.dev"); o.relay != "https://flag.example.dev" {
		t.Errorf("relay = %q, want the flag's", o.relay)
	}
}

func TestParseRejects(t *testing.T) {
	t.Setenv("LANCHAT_RELAY", "https://env.example.dev")
	for name, tc := range map[string]struct {
		line []string
		want string
	}{
		// A typo must never drop someone into the open LAN lobby.
		"unknown command":     {[]string{"sahre"}, "unknown command"},
		"passphrase on share": {[]string{"share", "-k", "pw"}, "-k only applies to LAN rooms"},
		"-ask on join":        {[]string{"join", testLink, "-ask"}, "-ask only applies to LAN rooms"},
		"room before share":   {[]string{"-r", "team", "share"}, "-r only applies to LAN rooms"},
		"relay on join":       {[]string{"join", testLink, "-relay", "x"}, "-relay only applies"},
		"relay on LAN":        {[]string{"-relay", "x"}, "-relay only applies"},
		"link to share":       {[]string{"share", testLink}, "unexpected argument"},
		"encoded link":        {[]string{strings.Replace(testLink, "#", "%23", 1)}, "unknown command"},
		"link broken in two":  {[]string{testLink[:len(testLink)-6], testLink[len(testLink)-6:]}, "unexpected argument"},
		"extra argument":      {[]string{"join", testLink, "again"}, "unexpected argument"},
		"unknown flag":        {[]string{"-nope"}, "not defined"},
		// Often an unset variable; it must not open the room to everyone.
		"blank passphrase": {[]string{"-r", "team", "-k", ""}, "passphrase is empty"},
	} {
		if _, err := parseArgs(tc.line); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want one containing %q", name, err, tc.want)
		}
	}
	if _, err := parseArgs([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: error = %v, want flag.ErrHelp", err)
	}
}

// Things people reasonably type.
func TestParseFriendlyForms(t *testing.T) {
	if o, err := parseArgs([]string{testLink, "-n", "bob"}); err != nil || o.command != "join" || o.link != testLink || o.cfg.Nick != "bob" {
		t.Errorf("a bare link = %+v, %v, want it joined", o, err)
	}
	if o, err := parseArgs([]string{"help"}); err != nil || o.command != "help" {
		t.Errorf("help = %+v, %v", o, err)
	}
	if o, err := parseArgs([]string{"version"}); err != nil || !o.showVersion {
		t.Errorf("version = %+v, %v", o, err)
	}
	for in, want := range map[string]string{"  Ann  Lee ": "Ann Lee", "\u200b": "anon", "": "anon"} {
		if o, _ := parseArgs([]string{"-n", in}); o.cfg.Nick != want {
			t.Errorf("-n %q = %q, want %q", in, o.cfg.Nick, want)
		}
	}
}

func TestShareNeedsARelay(t *testing.T) {
	if defaultRelay != "" {
		t.Skip("a default relay is built in")
	}
	t.Setenv("LANCHAT_RELAY", "")
	if _, err := parseArgs([]string{"share"}); err == nil || !strings.Contains(err.Error(), "no relay") {
		t.Errorf("error = %v, want one explaining that no relay is set up", err)
	}
}
