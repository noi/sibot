package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

const (
	// directoryTTL is how long a bot's Slack channels and users are
	// reused. users.list is Tier 2 (about 20 calls a minute) and a large
	// workspace takes several pages, while the Access tab asks on every
	// visit.
	directoryTTL = time.Minute
	// directoryMinAge is how fresh a listing is served even when a reload
	// is asked for, so clicking reload can't run into the rate limit.
	directoryMinAge = 10 * time.Second
	// directoryTimeout leaves room for a few Retry-After waits within the
	// server's write timeout.
	directoryTimeout = 90 * time.Second
)

// directory caches what Slack lists for each bot, by bot ID and kind.
type directory struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*dirEntry
}

type dirEntry struct {
	// mu is held while fetching, so requests that arrive meanwhile share
	// the one fetch.
	mu  sync.Mutex
	at  time.Time
	val any
}

func newDirectory() *directory {
	return &directory{now: time.Now, entries: map[string]*dirEntry{}}
}

func cached[T any](d *directory, ctx context.Context, botID, kind string, reload bool, fetch func(context.Context) (T, error)) (T, error) {
	d.mu.Lock()
	key := botID + "/" + kind
	e := d.entries[key]
	if e == nil {
		e = &dirEntry{}
		d.entries[key] = e
	}
	d.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if v, ok := e.val.(T); ok {
		age := d.now().Sub(e.at)
		if age < directoryMinAge || (!reload && age < directoryTTL) {
			return v, nil
		}
	}
	v, err := fetch(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	e.val, e.at = v, d.now()
	return v, nil
}

// forget drops what was listed with the bot's old tokens.
func (d *directory) forget(botID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k := range d.entries {
		if strings.HasPrefix(k, botID+"/") {
			delete(d.entries, k)
		}
	}
}

type slackChannelJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"isPrivate"`
}

type slackChannelsJSON struct {
	Channels []slackChannelJSON `json:"channels"`
	// IncludesPrivate is false when the app lacks groups:read.
	IncludesPrivate bool `json:"includesPrivate"`
}

type slackUserJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// slackFor connects with the bot's saved tokens.
func (s *Server) slackFor(ctx context.Context, botID string) (chat.Client, error) {
	tok, err := s.cfg.Store.GetSlackTokens(ctx, botID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: the bot has no Slack tokens yet", errBadRequest)
	}
	if err != nil {
		return nil, err
	}
	return s.cfg.NewChat(tok)
}

func (s *Server) listSlackChannels(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	out, err := cached(s.dir, ctx, b.ID, "channels", r.URL.Query().Get("reload") == "true", func(ctx context.Context) (slackChannelsJSON, error) {
		c, err := s.slackFor(ctx, b.ID)
		if err != nil {
			return slackChannelsJSON{}, err
		}
		chs, private, err := c.ListJoinedChannels(ctx)
		if err != nil {
			return slackChannelsJSON{}, err
		}
		out := slackChannelsJSON{Channels: make([]slackChannelJSON, 0, len(chs)), IncludesPrivate: private}
		for _, ch := range chs {
			out.Channels = append(out.Channels, slackChannelJSON{ID: ch.ID, Name: ch.Name, IsPrivate: ch.IsPrivate})
		}
		return out, nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listSlackUsers(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	out, err := cached(s.dir, ctx, b.ID, "users", r.URL.Query().Get("reload") == "true", func(ctx context.Context) ([]slackUserJSON, error) {
		c, err := s.slackFor(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		us, err := c.ListUsers(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]slackUserJSON, 0, len(us))
		for _, u := range us {
			out = append(out, slackUserJSON{ID: u.ID, Name: u.Name, DisplayName: u.DisplayName})
		}
		return out, nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
