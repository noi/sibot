package slack

import (
	"context"
	"fmt"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

const (
	repliesPageSize = 200
	// repliesMaxPages bounds one ListReplies call. conversations.replies is
	// Tier 3 (about 50 calls a minute) for apps installed in their own
	// workspace, and slack-go waits out a 429 rather than failing.
	repliesMaxPages = 5
)

// Subtypes that are someone writing something. Everything else (joins,
// tombstones of deleted messages, …) is left out.
var replySubtypes = map[string]bool{
	"":                              true,
	slack.MsgSubTypeThreadBroadcast: true,
	slack.MsgSubTypeBotMessage:      true,
	"file_share":                    true,
	slack.MsgSubTypeMeMessage:       true,
}

// ListReplies reads the thread with conversations.replies, which needs the
// channels:history scope (groups:history in private channels). A thread
// longer than repliesMaxPages pages after oldest comes back cut short at
// its newest end.
func (c *Client) ListReplies(ctx context.Context, channelID, rootTS, oldest, latest string) ([]chat.Message, error) {
	params := &slack.GetConversationRepliesParameters{
		ChannelID: channelID,
		Timestamp: rootTS,
		Oldest:    oldest,
		Latest:    latest,
		Limit:     repliesPageSize,
	}
	var out []chat.Message
	for range repliesMaxPages {
		msgs, more, cursor, err := c.api.GetConversationRepliesContext(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("slack conversations.replies %s/%s: %w", channelID, rootTS, err)
		}
		for _, m := range msgs {
			// The root comes first on every page, whatever oldest says.
			if oldest != "" && chat.CompareTS(m.Timestamp, oldest) <= 0 {
				continue
			}
			if n := len(out); n > 0 && chat.CompareTS(m.Timestamp, out[n-1].TS) <= 0 {
				continue
			}
			if latest != "" && chat.CompareTS(m.Timestamp, latest) >= 0 {
				continue
			}
			if !replySubtypes[m.SubType] || m.Text == "" {
				continue
			}
			out = append(out, chat.Message{
				TS: m.Timestamp, UserID: m.User, BotID: m.BotID, Text: m.Text,
				Self: (c.botUserID != "" && m.User == c.botUserID) || (c.botID != "" && m.BotID == c.botID),
			})
		}
		if !more || cursor == "" {
			break
		}
		params.Cursor = cursor
	}
	return out, nil
}
