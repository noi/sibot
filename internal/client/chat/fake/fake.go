// Package fake is an in-memory chat.Client for tests.
// Inject inbound messages with Deliver, add messages that don't mention the
// bot with AddReply, set up channels other than the ones messages arrive in
// with SetConversation, and inspect what was posted with Messages.
package fake

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/noi/sibot/internal/client/chat"
)

var _ chat.Client = (*Client)(nil)

type Message struct {
	Ref      chat.MessageRef
	ThreadTS string
	Content  chat.Content
	Updates  int
}

// ReplyQuery is one ListReplies call.
type ReplyQuery struct{ ChannelID, RootTS, Oldest, Latest string }

type Client struct {
	inbox chan chat.Inbound

	mu       sync.Mutex
	messages []Message
	users    map[string]chat.User
	// threads holds every message in each thread, by channel/root.
	threads      map[string][]chat.Message
	lastMicros   int64
	replyQueries []ReplyQuery
	repliesErr   error
	// conversations and members are what GetConversation and HasMember
	// answer; a channel not in them is one the bot can't see.
	conversations  map[string]chat.Conversation
	members        map[string][]string
	messageQueries []chat.MessageRef
	memberQueries  []string
	identity       chat.Identity
	verifyErr      error
	runErr         error
	// privateHidden makes ListJoinedChannels answer as an app without
	// groups:read; directoryErr fails both listings.
	privateHidden  bool
	directoryErr   error
	directoryCalls int
}

func New() *Client {
	return &Client{
		inbox:         make(chan chat.Inbound),
		users:         map[string]chat.User{},
		threads:       map[string][]chat.Message{},
		conversations: map[string]chat.Conversation{},
		members:       map[string][]string{},
	}
}

// SetIdentity sets what Verify returns: id, or err when not nil.
func (c *Client) SetIdentity(id chat.Identity, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.identity, c.verifyErr = id, err
}

func (c *Client) Verify(context.Context) (chat.Identity, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.identity, c.verifyErr
}

// FailRun makes Run return err at once, as when the connection is refused.
func (c *Client) FailRun(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.runErr = err
}

// Run calls h in its own goroutine per message, as the real client does.
func (c *Client) Run(ctx context.Context, h chat.Handler) error {
	c.mu.Lock()
	runErr := c.runErr
	c.mu.Unlock()
	if runErr != nil {
		return runErr
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-c.inbox:
			wg.Add(1)
			go func() {
				defer wg.Done()
				h(ctx, m)
			}()
		}
	}
}

// Deliver blocks until Run picks the message up. The message also becomes
// part of its thread for ListReplies.
func (c *Client) Deliver(ctx context.Context, m chat.Inbound) error {
	c.record(m.ChannelID, m.RootTS(), chat.Message{TS: m.TS, UserID: m.UserID, Text: m.Text})
	select {
	case c.inbox <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AddReply adds a message to a thread without delivering it, as a reply
// that doesn't mention the bot.
func (c *Client) AddReply(channelID, rootTS string, m chat.Message) {
	c.record(channelID, rootTS, m)
}

func (c *Client) record(channelID, rootTS string, m chat.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastMicros = max(c.lastMicros, micros(m.TS))
	k := channelID + "/" + rootTS
	c.threads[k] = append(c.threads[k], m)
}

// Post gives each message the timestamp one microsecond after the newest
// one the fake has seen, so posts sort after what they answer.
func (c *Client) Post(_ context.Context, channelID, threadTS string, content chat.Content) (chat.MessageRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastMicros == 0 {
		c.lastMicros = 1700000000 * 1e6
	}
	c.lastMicros++
	ts := fmt.Sprintf("%d.%06d", c.lastMicros/1e6, c.lastMicros%1e6)
	ref := chat.MessageRef{ChannelID: channelID, TS: ts}
	c.messages = append(c.messages, Message{Ref: ref, ThreadTS: threadTS, Content: content})
	root := threadTS
	if root == "" {
		root = ts
	}
	k := channelID + "/" + root
	c.threads[k] = append(c.threads[k], chat.Message{TS: ts, BotID: "BFAKE", Text: content.Markdown, Self: true})
	return ref, nil
}

func micros(ts string) int64 {
	sec, frac, _ := strings.Cut(ts, ".")
	s, _ := strconv.ParseInt(sec, 10, 64)
	f, _ := strconv.ParseInt((frac + "000000")[:6], 10, 64)
	return s*1e6 + f
}

// ListReplies sees each message as first posted: edits made with Update
// don't show.
func (c *Client) ListReplies(_ context.Context, channelID, rootTS, oldest, latest string) ([]chat.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replyQueries = append(c.replyQueries, ReplyQuery{channelID, rootTS, oldest, latest})
	if c.repliesErr != nil {
		return nil, c.repliesErr
	}
	var out []chat.Message
	for _, m := range c.threads[channelID+"/"+rootTS] {
		if oldest != "" && chat.CompareTS(m.TS, oldest) <= 0 || latest != "" && chat.CompareTS(m.TS, latest) >= 0 {
			continue
		}
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b chat.Message) int { return chat.CompareTS(a.TS, b.TS) })
	return out, nil
}

// SetRepliesErr makes ListReplies fail with err; nil clears it.
func (c *Client) SetRepliesErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.repliesErr = err
}

func (c *Client) ReplyQueries() []ReplyQuery {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ReplyQuery(nil), c.replyQueries...)
}

// SetConversation makes the channel visible to GetConversation and
// HasMember, with these members. Add its messages with AddReply: a message
// is top level when its TS is the root's.
func (c *Client) SetConversation(conv chat.Conversation, members ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conversations[conv.ID] = conv
	c.members[conv.ID] = members
}

func (c *Client) GetConversation(_ context.Context, channelID string) (chat.Conversation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conv, ok := c.conversations[channelID]
	if !ok {
		return chat.Conversation{}, fmt.Errorf("conversation %s: channel_not_found", channelID)
	}
	return conv, nil
}

func (c *Client) HasMember(_ context.Context, channelID, userID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberQueries = append(c.memberQueries, channelID)
	if _, ok := c.conversations[channelID]; !ok {
		return false, fmt.Errorf("conversation %s: channel_not_found", channelID)
	}
	return slices.Contains(c.members[channelID], userID), nil
}

// GetMessage finds a message added with AddReply as its thread's root.
func (c *Client) GetMessage(_ context.Context, channelID, ts string) (chat.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messageQueries = append(c.messageQueries, chat.MessageRef{ChannelID: channelID, TS: ts})
	thread := c.threads[channelID+"/"+ts]
	for _, m := range thread {
		if m.TS == ts {
			m.ReplyCount = len(thread) - 1
			return m, nil
		}
	}
	return chat.Message{}, fmt.Errorf("message %s/%s: %w", channelID, ts, chat.ErrNotFound)
}

func (c *Client) MessageQueries() []chat.MessageRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]chat.MessageRef(nil), c.messageQueries...)
}

// MemberQueries are the channels of the HasMember calls.
func (c *Client) MemberQueries() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.memberQueries...)
}

func (c *Client) Update(_ context.Context, ref chat.MessageRef, content chat.Content) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.messages {
		if c.messages[i].Ref == ref {
			c.messages[i].Content = content
			c.messages[i].Updates++
			return nil
		}
	}
	return fmt.Errorf("message %s/%s not found", ref.ChannelID, ref.TS)
}

func (c *Client) GetUser(_ context.Context, userID string) (chat.User, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u, ok := c.users[userID]; ok {
		return u, nil
	}
	return chat.User{ID: userID, Name: userID}, nil
}

func (c *Client) SetUser(u chat.User) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.users[u.ID] = u
}

// ListJoinedChannels lists the conversations set with SetConversation that
// the bot is a member of, by name.
func (c *Client) ListJoinedChannels(context.Context) ([]chat.Conversation, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.directoryCalls++
	if c.directoryErr != nil {
		return nil, false, c.directoryErr
	}
	var out []chat.Conversation
	for _, conv := range c.conversations {
		if conv.IsMember && !conv.IsDM && (!conv.IsPrivate || !c.privateHidden) {
			out = append(out, conv)
		}
	}
	slices.SortFunc(out, func(a, b chat.Conversation) int { return strings.Compare(a.Name, b.Name) })
	return out, !c.privateHidden, nil
}

// ListUsers lists the users set with SetUser that aren't bots, by ID.
func (c *Client) ListUsers(context.Context) ([]chat.User, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.directoryCalls++
	if c.directoryErr != nil {
		return nil, c.directoryErr
	}
	var out []chat.User
	for _, u := range c.users {
		if !u.IsBot {
			out = append(out, u)
		}
	}
	slices.SortFunc(out, func(a, b chat.User) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// SetPrivateHidden makes ListJoinedChannels leave out private channels, as
// for an app without groups:read.
func (c *Client) SetPrivateHidden(hidden bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.privateHidden = hidden
}

// SetDirectoryErr makes ListJoinedChannels and ListUsers fail with err.
func (c *Client) SetDirectoryErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.directoryErr = err
}

// DirectoryCalls counts ListJoinedChannels and ListUsers calls.
func (c *Client) DirectoryCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.directoryCalls
}

func (c *Client) Messages() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Message(nil), c.messages...)
}
