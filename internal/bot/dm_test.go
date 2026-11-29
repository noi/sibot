package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

const dmChannel = "D1"

var dmKey = store.ThreadKey{TeamID: team, ChannelID: dmChannel, RootTS: rootTS}

func withDM(users ...string) func(*Config) {
	return func(c *Config) { c.DM = DM{Users: users, Session: spec} }
}

// dm is a message in a DM with the bot, with no mention: a top-level one
// when threadTS is empty.
func (h *harness) dm(user, threadTS, text string) chat.Inbound {
	h.t.Helper()
	m := chat.Inbound{ChannelID: dmChannel, UserID: user, ThreadTS: threadTS, Text: text, IsDM: true}
	if threadTS == "" {
		m.TS = rootTS
	}
	return h.deliver(m)
}

// A top-level DM starts a session in its own thread, and replies there go
// on in it without a mention or a read of the thread.
func TestDMThread(t *testing.T) {
	h := newHarness(t, withDM("U1"))
	h.start()
	h.dm("U1", "", "first")
	h.idle()
	h.dm("U1", rootTS, "second")
	h.idle()

	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session != turns[1].Session {
		t.Fatalf("turns = %+v, want two in one session", turns)
	}
	if got := turns[1].Message.Text; strings.Contains(got, `context="true"`) || !strings.Contains(got, "second") {
		t.Errorf("second turn = %q", got)
	}
	for _, m := range h.messages() {
		if m.Ref.ChannelID != dmChannel || m.ThreadTS != rootTS {
			t.Errorf("posted %+v, want in the DM's thread %s", m, rootTS)
		}
	}
	if q := h.chat.ReplyQueries(); len(q) != 0 {
		t.Errorf("ListReplies calls = %+v, want none", q)
	}
	s, err := h.ag.GetSession(context.Background(), turns[0].Session)
	if err != nil || s.Metadata["slack_dm"] != "true" || s.Metadata["slack_channel"] != dmChannel {
		t.Errorf("session = %+v, %v", s, err)
	}
	if th, err := h.st.GetThread(context.Background(), dmKey); err != nil || th.SessionID != s.ID {
		t.Errorf("thread = %+v, %v", th, err)
	}
}

func TestDMNotAllowed(t *testing.T) {
	for name, opts := range map[string][]func(*Config){
		"off by default": nil,
		"empty list":     {withDM()},
		"other user":     {withDM("U2")},
		// allowed_users and allowed_channels are for channels only.
		"channel settings": {func(c *Config) {
			c.AllowedUsers = []string{"U1"}
			c.Channels[dmChannel] = Channel{Mode: ModeThread, Session: spec}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, opts...)
			h.start()
			h.dm("U1", "", "hi")
			h.dm("U1", rootTS, "hi again")
			h.idle()
			if len(h.ag.Turns()) != 0 || len(h.messages()) != 0 {
				t.Errorf("answered: turns %+v, messages %+v", h.ag.Turns(), h.messages())
			}
		})
	}
}

// dm.allowed_users doesn't open channels, and allowed_users doesn't limit DMs.
func TestDMUsersSeparate(t *testing.T) {
	h := newHarness(t, withDM("U1"), func(c *Config) { c.AllowedUsers = []string{"U2"} })
	h.start()
	h.dm("U1", "", "dm")
	h.deliver(chat.Inbound{UserID: "U1", TS: rootTS, Text: "<@UBOT> channel"})
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 1 || !strings.Contains(turns[0].Message.Text, "dm") {
		t.Errorf("turns = %+v, want only the DM answered", turns)
	}
}

// After the session is archived, the next message in the DM thread starts a
// new session that reads the thread.
func TestDMArchivedThread(t *testing.T) {
	h := newHarness(t, withDM("U1"))
	h.start()
	h.dm("U1", "", "first")
	h.idle()
	if err := h.st.MarkThreadArchived(context.Background(), dmKey); err != nil {
		t.Fatal(err)
	}
	h.dm("U1", rootTS, "back")
	h.idle()

	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session == turns[1].Session {
		t.Fatalf("turns = %+v, want a second turn in a new session", turns)
	}
	got := turns[1].Message.Text
	if strings.Count(got, `context="true"`) != 2 || strings.Count(got, `from_you="true"`) != 1 || !strings.Contains(got, "first") {
		t.Errorf("message sent = %q", got)
	}
	if q := h.chat.ReplyQueries(); len(q) != 1 || q[0].ChannelID != dmChannel || q[0].Oldest != "" {
		t.Errorf("ListReplies calls = %+v", q)
	}
}
