package bot

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

// Bounds on the thread messages sent along with a mention. The newest are
// kept: they are the likeliest to be what the mention is about.
const (
	maxContextMessages = 50
	maxContextChars    = 16000
	// conversations.replies can wait out a rate limit; past this the turn
	// goes ahead without the context.
	readThreadTimeout = 30 * time.Second
)

type threadContext struct {
	msgs    []chat.Message
	omitted int
}

// readThread returns the thread's messages after oldest and before the
// newest of msgs, except msgs themselves: those are what the agent answers.
// A session that is just starting gets the whole thread, the bot's own posts
// included; one that goes on only gets what came after its last turn, which
// leaves out its own answers.
func (b *Bot) readThread(ctx context.Context, key store.ThreadKey, oldest string, fresh bool, msgs []chat.Inbound) (threadContext, error) {
	if len(msgs) == 1 && msgs[0].ThreadTS == "" {
		return threadContext{}, nil
	}
	// Every message in a DM thread is a turn, so a running session has seen
	// them all. A new one still reads the thread, to pick up after an
	// archived session.
	if msgs[0].IsDM && !fresh {
		return threadContext{}, nil
	}
	rctx, cancel := context.WithTimeout(ctx, readThreadTimeout)
	defer cancel()
	got, err := b.chat.ListReplies(rctx, key.ChannelID, key.RootTS, oldest, msgs[len(msgs)-1].TS)
	if err != nil {
		return threadContext{}, err
	}
	answered := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		answered[m.TS] = true
	}
	var keep []chat.Message
	for _, m := range got {
		if answered[m.TS] || (m.Self && !fresh) {
			continue
		}
		keep = append(keep, m)
	}
	return trimContext(keep), nil
}

func trimContext(msgs []chat.Message) threadContext {
	kept, omitted := trimNewest(msgs, maxContextMessages, maxContextChars)
	return threadContext{msgs: kept, omitted: omitted}
}

// trimNewest keeps the newest of msgs that fit in both bounds.
func trimNewest(msgs []chat.Message, maxMsgs, maxChars int) (kept []chat.Message, omitted int) {
	start, chars := len(msgs), 0
	for start > 0 && len(msgs)-start < maxMsgs {
		n := utf8.RuneCountInString(msgs[start-1].Text)
		if chars+n > maxChars {
			break
		}
		chars += n
		start--
	}
	return msgs[start:], start
}
