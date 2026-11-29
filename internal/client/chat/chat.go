// Package chat defines the interface to the chat service (Slack) in the app's own terms.
//
// It must not import the SDK: the slack-go implementation lives in slack/,
// and an in-memory one for tests in fake/.
package chat

import "context"

type MessageRef struct{ ChannelID, TS string }

// Inbound has an empty ThreadTS when the message is a thread's root.
type Inbound struct {
	EventID, TeamID, ChannelID, ThreadTS, TS, UserID, Text string
	// Mention is true when the message mentions the bot. Replies in a thread
	// the bot takes part in arrive without one.
	Mention bool
}

func (m Inbound) RootTS() string {
	if m.ThreadTS != "" {
		return m.ThreadTS
	}
	return m.TS
}

// Handler may block: the Client acks the event before calling it, so Slack's
// 3-second deadline doesn't apply here.
type Handler func(ctx context.Context, m Inbound)

type Client interface {
	// Run blocks until ctx is done. Whether it uses Socket Mode or the Events API is up to the implementation.
	Run(ctx context.Context, h Handler) error
	Post(ctx context.Context, channelID, threadTS string, c Content) (MessageRef, error)
	Update(ctx context.Context, ref MessageRef, c Content) error
	GetUser(ctx context.Context, userID string) (User, error)
}

type Content struct {
	Markdown string // standard Markdown; the implementation converts it to mrkdwn
	Footer   string // Markdown too, shown apart from the body: e.g. "thinking…" or a link to the Console trace
}

type User struct {
	ID          string
	Name        string
	DisplayName string
	IsBot       bool
}
