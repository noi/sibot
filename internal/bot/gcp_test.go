package bot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

type fakeGCP struct {
	mu      sync.Mutex
	before  int
	revoked time.Time
	// onBefore runs in BeforeTurn.
	onBefore func()
}

func (f *fakeGCP) BeforeTurn(context.Context) {
	f.mu.Lock()
	f.before++
	fn := f.onBefore
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fakeGCP) RevokedSince(_ context.Context, t time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revoked.After(t)
}

func (f *fakeGCP) revoke() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = time.Now()
}

// The token is renewed before every turn, before the message is sent, and a
// new session gets the bot's vault.
func TestGCPBeforeEachTurn(t *testing.T) {
	g := &fakeGCP{}
	withVault := spec
	withVault.VaultIDs = []string{"vlt_1"}
	var h *harness
	g.onBefore = func() {
		if n := len(h.ag.Turns()); n != g.count()-1 {
			t.Errorf("token renewed after the turn's message was sent (%d turns)", n)
		}
	}
	h = newHarness(t, func(c *Config) {
		c.GCP = g
		c.Channels = map[string]Channel{channel: {Session: withVault}}
	})
	h.start()
	h.mention("first")
	h.idle()
	h.reply("second")
	h.idle()
	if n := g.count(); n != 2 {
		t.Errorf("BeforeTurn called %d times, want 2", n)
	}
	turns := h.ag.Turns()
	if in := h.ag.SessionInput(turns[0].Session); len(in.VaultIDs) != 1 || in.VaultIDs[0] != "vlt_1" {
		t.Errorf("session created with vaults %v", in.VaultIDs)
	}
	if m := h.lastMessage(); strings.Contains(m.Content.Markdown, "Google Cloud") {
		t.Errorf("a turn nobody revoked says %q", m.Content.Markdown)
	}
}

func (f *fakeGCP) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.before
}

// Access turned off during a turn: the interrupted turn's partial answer is
// posted with a note saying why it stopped.
func TestGCPRevokedDuringTurn(t *testing.T) {
	g := &fakeGCP{}
	h := newHarness(t, func(c *Config) { c.GCP = g })
	h.ag.Respond = func(agent.SessionID, agent.UserMessage) []agent.Event {
		g.revoke() // as manage does, before it interrupts the session
		return []agent.Event{
			agent.MessageDone{MessageID: "m", Text: "Found 3 errors so far."},
			agent.TurnEnded{Reason: agent.EndTurn},
		}
	}
	h.start()
	h.mention("investigate")
	h.idle()
	got := h.lastMessage().Content.Markdown
	if !strings.HasPrefix(got, "Found 3 errors so far.") || !strings.HasSuffix(got, msgGCPRevoked) {
		t.Errorf("reply = %q", got)
	}

	// The next turn started after it: no note.
	h.ag.Respond = nil
	h.reply("thanks")
	h.idle()
	if got := h.lastMessage().Content.Markdown; strings.Contains(got, msgGCPRevoked) {
		t.Errorf("a later turn: %q", got)
	}
}
