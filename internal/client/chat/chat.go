// Package chat defines the interface to the chat service (Slack) in the app's own terms.
//
// It must not import the SDK: the slack-go implementation lives in slack/,
// and an in-memory one for tests in fake/.
package chat

import (
	"cmp"
	"context"
	"strings"
)

type MessageRef struct{ ChannelID, TS string }

// Inbound has an empty ThreadTS when the message is a thread's root.
type Inbound struct {
	EventID, TeamID, ChannelID, ThreadTS, TS, UserID, Text string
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
	// Run calls h for each message that mentions the bot, thread replies
	// included, and blocks until ctx is done. Whether it uses Socket Mode or
	// the Events API is up to the implementation.
	Run(ctx context.Context, h Handler) error
	// ListReplies returns the messages in the thread rooted at rootTS posted
	// after oldest (from the root when empty) and before latest, oldest
	// first. The root counts as one of them. Edits show as the current text;
	// deleted messages and joins are left out.
	ListReplies(ctx context.Context, channelID, rootTS, oldest, latest string) ([]Message, error)
	Post(ctx context.Context, channelID, threadTS string, c Content) (MessageRef, error)
	Update(ctx context.Context, ref MessageRef, c Content) error
	GetUser(ctx context.Context, userID string) (User, error)
}

type Content struct {
	Markdown string // standard Markdown; the implementation converts it to mrkdwn
	Footer   string // Markdown too, shown apart from the body: e.g. "thinking…" or a link to the Console trace
}

// Message is a message read back from a thread. UserID is empty for some
// messages posted by integrations, which have only BotID.
type Message struct {
	TS, UserID, BotID, Text string
	// Self is true for the bot's own posts.
	Self bool
}

// CompareTS orders Slack timestamps ("1700000000.000100"), whose two parts
// are decimal integers.
func CompareTS(a, b string) int {
	ai, af, _ := strings.Cut(a, ".")
	bi, bf, _ := strings.Cut(b, ".")
	if c := cmp.Compare(len(ai), len(bi)); c != 0 {
		return c
	}
	if c := cmp.Compare(ai, bi); c != 0 {
		return c
	}
	if c := cmp.Compare(len(af), len(bf)); c != 0 {
		return c
	}
	return cmp.Compare(af, bf)
}

type User struct {
	ID          string
	Name        string
	DisplayName string
	IsBot       bool
}
