// Package fake is an in-memory chat.Client for tests.
// Inject inbound messages with Deliver, add messages that don't mention the
// bot with AddReply, and inspect what was posted with Messages.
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
}

func New() *Client {
	return &Client{
		inbox:   make(chan chat.Inbound),
		users:   map[string]chat.User{},
		threads: map[string][]chat.Message{},
	}
}

// Run calls h in its own goroutine per message, as the real client does.
func (c *Client) Run(ctx context.Context, h chat.Handler) error {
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

func (c *Client) Messages() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Message(nil), c.messages...)
}
