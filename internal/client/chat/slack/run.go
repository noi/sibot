package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/noi/sibot/internal/client/chat"
)

// Run connects over Socket Mode and calls h for each app_mention and each
// reply in a thread the bot takes part in.
//
// Every envelope is acked as soon as it arrives, before any filtering, so the
// handler never races Slack's 3-second deadline. Slack still redelivers an
// envelope whose ack it didn't get (e.g. the connection dropped in between,
// which happens around the periodic reconnects); a redelivery carries
// retry_attempt/retry_reason in the envelope but the same event_id, so
// Inbound.EventID is what callers dedupe on. Run doesn't dedupe itself.
func (c *Client) Run(ctx context.Context, h chat.Handler) error {
	auth, err := c.api.AuthTestContext(ctx)
	if err != nil {
		return fmt.Errorf("slack auth.test: %w", err)
	}
	c.botUserID = auth.UserID

	sm := socketmode.New(c.api)
	smCtx, cancel := context.WithCancel(ctx)
	smDone := make(chan error, 1)
	go func() { smDone <- sm.RunContext(smCtx) }()

	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		select {
		case <-ctx.Done():
			cancel()
			if err := <-smDone; err != nil && !errors.Is(err, context.Canceled) {
				c.log.Warn("slack: socket mode stopped", "err", err)
			}
			return nil
		case err := <-smDone:
			cancel()
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("slack socket mode: %w", err)
		case evt := <-sm.Events:
			c.dispatch(ctx, sm, evt, h, &wg)
		}
	}
}

func (c *Client) dispatch(ctx context.Context, sm *socketmode.Client, evt socketmode.Event, h chat.Handler, wg *sync.WaitGroup) {
	switch evt.Type {
	case socketmode.EventTypeEventsAPI:
		c.ack(ctx, sm, evt.Request)
		ev, ok := evt.Data.(slackevents.EventsAPIEvent)
		if !ok {
			return
		}
		m, check, ok := c.toInbound(ev)
		if !ok {
			return
		}
		if !check {
			// Before spawning, so a quick reply in the thread is already known.
			c.threads.add(m.ChannelID, m.RootTS())
		}
		wg.Go(func() {
			if check && !c.knownThread(ctx, m.ChannelID, m.ThreadTS) {
				return
			}
			h(ctx, m)
		})
	case socketmode.EventTypeSlashCommand, socketmode.EventTypeInteractive:
		// Not used yet, but an unacked envelope is redelivered and the user sees an error.
		c.ack(ctx, sm, evt.Request)
	case socketmode.EventTypeErrorBadMessage:
		// slack-go doesn't emit envelopes it can't parse (e.g. an inner event
		// type it doesn't know), so ack them here or Slack keeps redelivering.
		if bad, ok := evt.Data.(*socketmode.ErrorBadMessage); ok {
			var req socketmode.Request
			if json.Unmarshal(bad.Message, &req) == nil && req.EnvelopeID != "" {
				c.ack(ctx, sm, &req)
			}
			c.log.Warn("slack: unparsable socket mode message", "err", bad.Cause)
		}
	case socketmode.EventTypeConnectionError, socketmode.EventTypeIncomingError, socketmode.EventTypeErrorWriteFailed:
		c.log.Warn("slack: socket mode error", "type", evt.Type, "data", evt.Data)
	case socketmode.EventTypeInvalidAuth:
		c.log.Error("slack: socket mode rejected the app token")
	}
}

func (c *Client) ack(ctx context.Context, sm *socketmode.Client, req *socketmode.Request) {
	if req == nil || req.EnvelopeID == "" {
		return
	}
	if err := sm.AckCtx(ctx, req.EnvelopeID, nil); err != nil {
		c.log.Warn("slack: ack failed", "envelope_id", req.EnvelopeID, "err", err)
	}
}

func (c *Client) knownThread(ctx context.Context, channelID, threadTS string) bool {
	if c.threads.has(channelID, threadTS) {
		return true
	}
	if c.known == nil || !c.known(ctx, channelID, threadTS) {
		return false
	}
	c.threads.add(channelID, threadTS)
	return true
}

// Subtypes that are a person writing something new. Everything else (edits,
// deletions, joins, bot_message, …) is dropped.
var userSubtypes = map[string]bool{"": true, "thread_broadcast": true, "file_share": true}

// toInbound reports whether ev should reach the handler and, if so, whether
// the thread still has to be checked with knownThread.
func (c *Client) toInbound(ev slackevents.EventsAPIEvent) (m chat.Inbound, checkThread, ok bool) {
	cb, isCallback := ev.Data.(*slackevents.EventsAPICallbackEvent)
	if ev.Type != slackevents.CallbackEvent || !isCallback {
		return chat.Inbound{}, false, false
	}
	m = chat.Inbound{EventID: cb.EventID, TeamID: ev.TeamID}

	switch e := ev.InnerEvent.Data.(type) {
	case *slackevents.AppMentionEvent:
		// Bots are dropped, not just this one: two bots answering each other
		// would burn API credits until someone notices.
		if e.BotID != "" || e.User == "" || e.User == c.botUserID || e.Edited != nil {
			return chat.Inbound{}, false, false
		}
		m.ChannelID, m.ThreadTS, m.TS, m.UserID, m.Text = e.Channel, e.ThreadTimeStamp, e.TimeStamp, e.User, e.Text
		m.Mention = true
		return normalize(m), false, true

	case *slackevents.MessageEvent:
		if !userSubtypes[e.SubType] || e.BotID != "" || e.User == "" || e.User == c.botUserID {
			return chat.Inbound{}, false, false
		}
		// Top-level channel messages reach the bot only by mentioning it.
		if e.ThreadTimeStamp == "" || e.ThreadTimeStamp == e.TimeStamp {
			return chat.Inbound{}, false, false
		}
		// A reply that mentions the bot also arrives as app_mention, with a
		// different event_id, so dedup by event_id wouldn't catch it.
		if c.botUserID != "" && strings.Contains(e.Text, "<@"+c.botUserID) {
			return chat.Inbound{}, false, false
		}
		m.ChannelID, m.ThreadTS, m.TS, m.UserID, m.Text = e.Channel, e.ThreadTimeStamp, e.TimeStamp, e.User, e.Text
		return normalize(m), true, true
	}
	return chat.Inbound{}, false, false
}

// Slack sets thread_ts == ts on a thread's root; Inbound leaves it empty.
func normalize(m chat.Inbound) chat.Inbound {
	if m.ThreadTS == m.TS {
		m.ThreadTS = ""
	}
	return m
}

// threadSet remembers the threads the bot was mentioned or posted in, so
// later replies there reach the handler without a mention. It lives in
// memory only; Config.KnownThread covers threads from before a restart.
type threadSet struct {
	mu        sync.Mutex
	seen      map[string]time.Time
	lastPrune time.Time
	now       func() time.Time
}

// threadMemory bounds the set's growth; it's longer than any idle-archive
// setting worth having, and KnownThread answers past it anyway.
const threadMemory = 7 * 24 * time.Hour

func newThreadSet() *threadSet {
	return &threadSet{seen: map[string]time.Time{}, now: time.Now}
}

func (s *threadSet) add(channelID, rootTS string) {
	if channelID == "" || rootTS == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.seen[channelID+"/"+rootTS] = now
	if now.Sub(s.lastPrune) > time.Hour {
		for k, t := range s.seen {
			if now.Sub(t) > threadMemory {
				delete(s.seen, k)
			}
		}
		s.lastPrune = now
	}
}

func (s *threadSet) has(channelID, rootTS string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.seen[channelID+"/"+rootTS]
	return ok
}
