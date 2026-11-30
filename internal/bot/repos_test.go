package bot

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

type fakeRepos struct {
	mu        sync.Mutex
	made      int
	refreshed []agent.SessionID
	fail      error
}

func (f *fakeRepos) SessionResources(context.Context) ([]agent.RepoResource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	f.made++
	return []agent.RepoResource{{URL: "https://github.com/acme/web", Token: "ghs_new"}}, nil
}

func (f *fakeRepos) Refresh(_ context.Context, id agent.SessionID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed = append(f.refreshed, id)
	return nil
}

func (f *fakeRepos) refreshes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.refreshed)
}

// A new session gets the bot's repositories; a session that goes on gets
// fresh tokens before its turn.
func TestRepositories(t *testing.T) {
	repos := &fakeRepos{}
	h := newHarness(t, func(c *Config) { c.Repos = repos })
	h.start()
	h.mention("first")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 1 {
		t.Fatalf("turns = %+v", turns)
	}
	if in := h.ag.SessionInput(turns[0].Session); len(in.Repositories) != 1 || in.Repositories[0].Token != "ghs_new" {
		t.Errorf("session created with %+v", in.Repositories)
	}
	if n := repos.refreshes(); n != 0 {
		t.Errorf("a new session's tokens renewed %d times", n)
	}

	h.reply("second")
	h.idle()
	if n := repos.refreshes(); n != 1 {
		t.Errorf("refreshes before the second turn = %d, want 1", n)
	}
}

func TestRepositoriesUnavailable(t *testing.T) {
	repos := &fakeRepos{fail: errors.New("GitHub is down")}
	h := newHarness(t, func(c *Config) { c.Repos = repos })
	h.start()
	h.mention("hi")
	h.idle()
	if n := len(h.ag.Turns()); n != 0 {
		t.Errorf("a session started without its repositories: %d turns", n)
	}
	if m := h.lastMessage(); !strings.Contains(m.Content.Markdown, "Couldn't start a session") {
		t.Errorf("reply = %q", m.Content.Markdown)
	}
}

// A turn that outlasts the tokens renews them while it runs.
func TestRepositoriesLongTurn(t *testing.T) {
	repos := &fakeRepos{}
	release := make(chan struct{})
	h := newHarness(t, func(c *Config) {
		c.Repos = repos
		c.RepoRefresh = 5 * time.Millisecond
	})
	h.ag.Respond = func(id agent.SessionID, msg agent.UserMessage) []agent.Event {
		<-release
		return []agent.Event{agent.MessageDone{MessageID: "m", Text: "done"}, agent.TurnEnded{Reason: agent.EndTurn}}
	}
	h.start()
	h.mention("long job")
	deadline := time.Now().Add(5 * time.Second)
	for repos.refreshes() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("tokens not renewed during the turn")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	h.idle()
	n := repos.refreshes()
	time.Sleep(30 * time.Millisecond)
	if repos.refreshes() != n {
		t.Error("tokens still renewed after the turn ended")
	}
}
