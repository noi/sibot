package claude

import (
	"context"
	"fmt"
	"io"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/noi/sibot/internal/client/agent"
)

// RunTurn opens the stream before sending: the stream only carries events
// emitted after it opens, so sending first could lose the start of the turn.
//
// The caller must drain the channel or cancel ctx; otherwise the reader
// goroutine blocks.
func (c *Client) RunTurn(ctx context.Context, id agent.SessionID, msg agent.UserMessage) (<-chan agent.Event, error) {
	stream := c.sdk.Beta.Sessions.Events.StreamEvents(ctx, string(id), anthropic.BetaSessionEventStreamParams{
		EventDeltas: []anthropic.BetaManagedAgentsDeltaType{anthropic.BetaManagedAgentsDeltaTypeAgentMessage},
	})
	if err := stream.Err(); err != nil {
		_ = stream.Close()
		return nil, wrapErr("open event stream of session "+string(id), err)
	}

	res, err := c.sdk.Beta.Sessions.Events.Send(ctx, string(id), anthropic.BetaSessionEventSendParams{
		Events: []anthropic.BetaManagedAgentsEventParamsUnion{{
			OfUserMessage: &anthropic.BetaManagedAgentsUserMessageEventParams{
				Content: []anthropic.BetaManagedAgentsUserMessageEventParamsContentUnion{{
					OfText: &anthropic.BetaManagedAgentsTextBlockParam{Text: msg.Text},
				}},
			},
		}},
	})
	if err != nil {
		_ = stream.Close()
		return nil, wrapErr("send message to session "+string(id), err)
	}
	t := &turn{}
	if len(res.Data) > 0 {
		t.sentID = res.Data[0].ID
	}

	ch := make(chan agent.Event)
	go func() {
		defer close(ch)
		defer func() { _ = stream.Close() }()
		emit := func(ev agent.Event) bool {
			select {
			case ch <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for stream.Next() {
			d, err := decodeEvent([]byte(stream.Current().RawJSON()))
			if err != nil {
				emit(agent.StreamFailed{Err: err})
				return
			}
			ev, done := t.handle(d)
			if ev != nil && !emit(ev) {
				return
			}
			if done {
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		err := stream.Err()
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		emit(agent.StreamFailed{Err: fmt.Errorf("event stream of session %s ended before the turn did: %w", id, err)})
	}()
	return ch, nil
}

// turn tracks one RunTurn's stream.
type turn struct {
	// sentID is the id the API gave our user.message. Empty when the send
	// response didn't carry one.
	sentID  string
	started bool
	usage   agent.Usage
}

// handle returns the event to emit (nil for none) and whether the turn is over.
//
// Events before the turn starts belong to an earlier turn still running on
// the server (a message sent while busy is queued behind it); passing them on
// would end this turn at the earlier turn's session.status_idle. The turn
// starts at the echo of our user.message, or at session.status_running in case
// the echo never comes.
func (t *turn) handle(d decoded) (agent.Event, bool) {
	if !t.started {
		switch {
		case d.typ == "user.message" && (t.sentID == "" || d.id == t.sentID):
			t.started = true
			return nil, false
		case d.typ == "session.status_running":
			t.started = true
		default:
			return nil, false
		}
	}
	t.usage.InputTokens += d.usage.InputTokens
	t.usage.OutputTokens += d.usage.OutputTokens
	if end, ok := d.event.(agent.TurnEnded); ok {
		end.Usage = t.usage
		return end, true
	}
	return d.event, false
}
