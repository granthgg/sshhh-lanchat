package chat

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/granthgg/sshhh-lanchat/internal/proto"
)

func sentBodies(t *testing.T, c *Client, l *fakeLink) (out []string) {
	for _, f := range l.sent {
		if m := opened(t, c, f); m.T == proto.TypeMsg || m.T == proto.TypeMe {
			out = append(out, m.T+" "+m.B)
		}
	}
	return out
}

func TestHandleLine(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{"hello", []string{"m hello"}},
		{"/usr/bin/env is a path", []string{"m /usr/bin/env is a path"}},
		{"/ME waves", []string{"a waves"}},
		{"/nope", nil},
		{"/", nil},
		// Pasted lines are text, even one that would otherwise be a command.
		{"  one\n\n/quit\nthree", []string{"m   one", "m /quit", "m three"}},
	} {
		c, l := internetClient(t)
		if c.handleLine(tc.line) {
			t.Errorf("%q quit the chat", tc.line)
		}
		if got := sentBodies(t, c, l); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q sent %q, want %q", tc.line, got, tc.want)
		}
	}
	c, _ := internetClient(t)
	if !c.handleLine("/QUIT") {
		t.Error("/QUIT did not quit")
	}
}

func TestLongMessageArrivesWhole(t *testing.T) {
	c, l := internetClient(t)
	text := strings.TrimSpace(strings.Repeat("नमस्ते ", 200))
	c.handleLine(text)
	var got strings.Builder
	for _, b := range sentBodies(t, c, l) {
		got.WriteString(strings.TrimPrefix(b, "m "))
	}
	if len(l.sent) < 2 || got.String() != text {
		t.Errorf("sent %d messages, %d of %d bytes", len(l.sent), got.Len(), len(text))
	}
}

// Once one line fails, later ones must not slip through and leave a gap.
func TestPostStopsAtFirstFailure(t *testing.T) {
	c, l := internetClient(t)
	flaky := &failsAfter{fakeLink: l, ok: 1}
	c.tr = flaky
	c.post(proto.TypeMsg, "one\ntwo\nthree")
	if got := sentBodies(t, c, l); !reflect.DeepEqual(got, []string{"m one"}) || flaky.calls != 2 {
		t.Errorf("sent %q in %d attempts, want only the first line and one failure", got, flaky.calls)
	}
}

type failsAfter struct {
	*fakeLink
	ok, calls int
}

func (f *failsAfter) Send(frame []byte) error {
	if f.calls++; f.calls > f.ok {
		return errors.New("offline")
	}
	return f.fakeLink.Send(frame)
}

func TestNick(t *testing.T) {
	c, _ := internetClient(t)
	c.ros.Seen("x", "john smith")
	c.handleLine("/nick John   Smith")
	if got := c.currentNick(); got != "John Smith" {
		t.Errorf("nick = %q, want the whole name", got)
	}
	if !strings.Contains(c.sameNameNote("JOHN SMITH"), "not the only") || c.sameNameNote("john") != "" {
		t.Error("sharing our name was not pointed out, or a different name was")
	}
	c.ros.Seen("y", "ann")
	if note := c.sameNameNote("ann"); note != "" {
		t.Errorf("one ann is not worth a warning: %q", note)
	}
	c.ros.Seen("z", "Ann") // perhaps somebody posing as her
	if !strings.Contains(c.sameNameNote("Ann"), "careful: 2 people") {
		t.Error("two people with one name were not pointed out")
	}
	if got := c.completions("@jo", false); !reflect.DeepEqual(got, []string{"@john smith"}) {
		t.Errorf("completions(@jo) = %q", got)
	}
	for in, want := range map[string]string{"": "?", "\u200b\u202e": "?", "·": "?", " * ": "?", "→": "?", "😀": "😀", "你": "你", "\x1b[31mbob": "[31mbob", strings.Repeat("a", 99): strings.Repeat("a", proto.MaxNickRunes)} {
		if got := displayNick(in); got != want {
			t.Errorf("displayNick(%q) = %q, want %q", in, got, want)
		}
	}
}
