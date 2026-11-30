// Package chat defines the interface to the chat service (Slack) in the app's own terms.
//
// It must not import the SDK: the slack-go implementation lives in slack/,
// and an in-memory one for tests in fake/.
package chat

import (
	"cmp"
	"context"
	"errors"
	"strings"
)

var ErrNotFound = errors.New("chat: not found")

type MessageRef struct{ ChannelID, TS string }

// Inbound has an empty ThreadTS when the message is a thread's root.
type Inbound struct {
	EventID, TeamID, ChannelID, ThreadTS, TS, UserID, Text string
	// Links are the message links in Text, in order, as written: the same
	// link can appear more than once.
	Links []Link
}

// Link is a link to a message in the chat service (a Slack permalink).
// TS is the linked message; ThreadTS is set when the link says the message
// is in a thread, and may equal TS for the thread's root.
type Link struct {
	URL                     string
	ChannelID, TS, ThreadTS string
	// Problem is why the link can't be read, as far as the link alone
	// tells. The IDs are empty unless it is LinkOK or LinkDM.
	Problem LinkProblem
}

type LinkProblem int

const (
	LinkOK LinkProblem = iota
	// LinkOtherWorkspace is a link to a workspace other than the bot's.
	LinkOtherWorkspace
	// LinkDM is a link to a direct message.
	LinkDM
	// LinkNotMessage is a link to the workspace that names no message, such
	// as a link to a whole channel.
	LinkNotMessage
)

// Conversation is a channel as the bot sees it.
type Conversation struct {
	ID string
	// Name is set by ListJoinedChannels only.
	Name      string
	IsPrivate bool
	// TeamID is the workspace the channel belongs to, empty when the
	// service doesn't say.
	TeamID string
	// IsDM is true for direct and group direct messages.
	IsDM bool
	// IsMember is true when the bot is in the channel.
	IsMember bool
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

// Identity is who a pair of tokens belongs to.
type Identity struct {
	TeamID, TeamName string
	// TeamDomain is the workspace's subdomain, e.g. "sandbox" for
	// sandbox.slack.com.
	TeamDomain             string
	BotUserID, BotUserName string
	BotID, AppID           string
}

type Client interface {
	// Verify checks the client's credentials without connecting, and says
	// which app and workspace they belong to.
	Verify(ctx context.Context) (Identity, error)
	// Run calls h for each message that mentions the bot in a channel,
	// thread replies included, and blocks until ctx is done. Direct
	// messages are not delivered. Whether it uses Socket Mode or the Events
	// API is up to the implementation.
	Run(ctx context.Context, h Handler) error
	// ListReplies returns the messages in the thread rooted at rootTS posted
	// after oldest (from the root when empty) and before latest, oldest
	// first. The root counts as one of them. Edits show as the current text;
	// deleted messages and joins are left out.
	ListReplies(ctx context.Context, channelID, rootTS, oldest, latest string) ([]Message, error)
	// GetMessage returns the top-level message at ts, or ErrNotFound.
	// Replies in threads aren't found: read them with ListReplies.
	GetMessage(ctx context.Context, channelID, ts string) (Message, error)
	// GetConversation fails for a channel the bot can't see, such as a
	// private channel it isn't in.
	GetConversation(ctx context.Context, channelID string) (Conversation, error)
	// HasMember reports whether the user is in the channel.
	HasMember(ctx context.Context, channelID, userID string) (bool, error)
	Post(ctx context.Context, channelID, threadTS string, c Content) (MessageRef, error)
	Update(ctx context.Context, ref MessageRef, c Content) error
	GetUser(ctx context.Context, userID string) (User, error)
	// ListJoinedChannels returns the channels the bot is a member of,
	// without archived ones. private is false when private channels
	// couldn't be listed (they need a scope the app may not have).
	ListJoinedChannels(ctx context.Context) (channels []Conversation, private bool, err error)
	// ListUsers returns the workspace's people: no bots, apps or
	// deactivated accounts.
	ListUsers(ctx context.Context) ([]User, error)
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
	// ReplyCount is the number of replies when the message is a thread's
	// root. Only GetMessage sets it.
	ReplyCount int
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
