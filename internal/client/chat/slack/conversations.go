package slack

import (
	"context"
	"fmt"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

const (
	membersPageSize = 1000
	// membersMaxPages bounds one HasMember call. conversations.members is
	// Tier 4 (about 100 calls a minute); a channel with more members than
	// this is reported as an error rather than checked to the end.
	membersMaxPages = 20
)

// GetConversation calls conversations.info, which needs channels:read
// (groups:read for private channels).
func (c *Client) GetConversation(ctx context.Context, channelID string) (chat.Conversation, error) {
	ch, err := c.api.GetConversationInfoContext(ctx, &slack.GetConversationInfoInput{ChannelID: channelID})
	if err != nil {
		return chat.Conversation{}, fmt.Errorf("slack conversations.info %s: %w", channelID, err)
	}
	return chat.Conversation{
		ID:       ch.ID,
		TeamID:   ch.ContextTeamID,
		IsDM:     ch.IsIM || ch.IsMpIM,
		IsMember: ch.IsMember,
	}, nil
}

// HasMember pages through conversations.members, which needs the same
// scopes as GetConversation, and stops at the first page that has the user.
// It answers for one channel at a time, unlike users.conversations, which
// lists every channel the user is in at Tier 3.
func (c *Client) HasMember(ctx context.Context, channelID, userID string) (bool, error) {
	params := &slack.GetUsersInConversationParameters{ChannelID: channelID, Limit: membersPageSize}
	for range membersMaxPages {
		ids, cursor, err := c.api.GetUsersInConversationContext(ctx, params)
		if err != nil {
			return false, fmt.Errorf("slack conversations.members %s: %w", channelID, err)
		}
		for _, id := range ids {
			if id == userID {
				return true, nil
			}
		}
		if cursor == "" {
			return false, nil
		}
		params.Cursor = cursor
	}
	return false, fmt.Errorf("slack conversations.members %s: more than %d members", channelID, membersPageSize*membersMaxPages)
}

// GetMessage reads one message with conversations.history, which needs
// channels:history (groups:history in private channels) and is Tier 3, like
// conversations.replies.
func (c *Client) GetMessage(ctx context.Context, channelID, ts string) (chat.Message, error) {
	res, err := c.api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{
		ChannelID: channelID, Latest: ts, Oldest: ts, Inclusive: true, Limit: 1,
	})
	if err != nil {
		return chat.Message{}, fmt.Errorf("slack conversations.history %s/%s: %w", channelID, ts, err)
	}
	for _, m := range res.Messages {
		if m.Timestamp == ts && replySubtypes[m.SubType] && m.Text != "" {
			msg := c.toMessage(m)
			msg.ReplyCount = m.ReplyCount
			return msg, nil
		}
	}
	return chat.Message{}, fmt.Errorf("slack conversations.history %s/%s: %w", channelID, ts, chat.ErrNotFound)
}

func (c *Client) toMessage(m slack.Message) chat.Message {
	return chat.Message{
		TS: m.Timestamp, UserID: m.User, BotID: m.BotID, Text: m.Text,
		Self: (c.botUserID != "" && m.User == c.botUserID) || (c.botID != "" && m.BotID == c.botID),
	}
}
