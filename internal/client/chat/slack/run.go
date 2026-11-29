package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/noi/sibot/internal/client/chat"
)

// Run connects over Socket Mode and calls h for each app_mention in a
// channel and each message.im; the bot reads a channel thread with
// ListReplies when it is mentioned. Any other event is acked and dropped,
// because an app set up before the bot stopped subscribing to
// message.channels / message.groups still receives them.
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
	c.botUserID, c.botID = auth.UserID, auth.BotID
	if u, err := url.Parse(auth.URL); err == nil {
		c.host = u.Hostname()
	}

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
		m, ok := c.toInbound(ev)
		if !ok {
			return
		}
		wg.Go(func() { h(ctx, m) })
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

func (c *Client) toInbound(ev slackevents.EventsAPIEvent) (chat.Inbound, bool) {
	cb, isCallback := ev.Data.(*slackevents.EventsAPICallbackEvent)
	if ev.Type != slackevents.CallbackEvent || !isCallback {
		return chat.Inbound{}, false
	}
	switch e := ev.InnerEvent.Data.(type) {
	case *slackevents.AppMentionEvent:
		// A DM arrives as message.im, mention or not; answering its
		// app_mention twin too would answer the message twice.
		if c.isBot(e.User, e.BotID) || e.Edited != nil || isDMChannel(e.Channel) {
			return chat.Inbound{}, false
		}
		return normalize(chat.Inbound{
			EventID: cb.EventID, TeamID: ev.TeamID,
			ChannelID: e.Channel, ThreadTS: e.ThreadTimeStamp, TS: e.TimeStamp, UserID: e.User, Text: e.Text,
			Links: parseLinks(e.Text, c.host),
		}), true
	case *slackevents.MessageEvent:
		// message.channels / message.groups from an older setup land here
		// too, and are dropped by the channel type.
		if e.ChannelType != "im" || !dmSubtypes[e.SubType] || c.isBot(e.User, e.BotID) {
			return chat.Inbound{}, false
		}
		return normalize(chat.Inbound{
			EventID: cb.EventID, TeamID: ev.TeamID,
			ChannelID: e.Channel, ThreadTS: e.ThreadTimeStamp, TS: e.TimeStamp, UserID: e.User, Text: e.Text,
			Links: parseLinks(e.Text, c.host), IsDM: true,
		}), true
	}
	return chat.Inbound{}, false
}

// dmSubtypes are the message subtypes that are a person writing to the bot.
// The rest (message_changed, message_deleted, bot_message, joins, …) are
// not, and the bot's own posts come back with no subtype, so they are
// dropped by user instead.
var dmSubtypes = map[string]bool{"": true, "thread_broadcast": true, "file_share": true}

// isBot reports whether a message's author is a bot. All bots are dropped, not just this one: two bots answering each other would burn API
// credits until someone notices.
func (c *Client) isBot(user, botID string) bool {
	return botID != "" || user == "" || user == c.botUserID
}

// Slack sets thread_ts == ts on a thread's root; Inbound leaves it empty.
func normalize(m chat.Inbound) chat.Inbound {
	if m.ThreadTS == m.TS {
		m.ThreadTS = ""
	}
	return m
}

// isDMChannel tells a 1:1 DM by its ID, for events and links that don't
// carry the channel type. Group DMs can't be told this way: their IDs start
// with G, like older private channels.
func isDMChannel(id string) bool { return strings.HasPrefix(id, "D") }
