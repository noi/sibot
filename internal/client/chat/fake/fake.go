// Package fake is an in-memory chat.Client for tests.
// Inject inbound messages with Deliver and inspect what was posted with Messages.
package fake

import (
	"context"
	"fmt"
	"strconv"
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

type Client struct {
	inbox chan chat.Inbound

	mu       sync.Mutex
	seq      int
	messages []Message
	users    map[string]chat.User
}

func New() *Client {
	return &Client{
		inbox: make(chan chat.Inbound),
		users: map[string]chat.User{},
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

// Deliver blocks until Run picks the message up.
func (c *Client) Deliver(ctx context.Context, m chat.Inbound) error {
	select {
	case c.inbox <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) Post(_ context.Context, channelID, threadTS string, content chat.Content) (chat.MessageRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	ref := chat.MessageRef{ChannelID: channelID, TS: "1700000000." + strconv.Itoa(c.seq)}
	c.messages = append(c.messages, Message{Ref: ref, ThreadTS: threadTS, Content: content})
	return ref, nil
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
