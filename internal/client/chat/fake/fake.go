// Package fake は chat.Client のメモリ上の実装。
// Deliver で受信メッセージを差し込み、Messages で投稿・更新の結果を確かめる。
package fake

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/noi/sibot/internal/client/chat"
)

var _ chat.Client = (*Client)(nil)

// Message は投稿されたメッセージの最新の状態。
type Message struct {
	Ref      chat.MessageRef
	ThreadTS string
	Content  chat.Content
	Updates  int // Update された回数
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

// Run は ctx が終わるまで、Deliver されたメッセージを h に渡す。
// 本物と同じく、h は1件ごとに goroutine で呼ぶ。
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

// Deliver は受信メッセージを1件差し込む。Run が受け取るまで待つ。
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

func (c *Client) UserInfo(_ context.Context, userID string) (chat.User, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u, ok := c.users[userID]; ok {
		return u, nil
	}
	return chat.User{ID: userID, Name: userID}, nil
}

// SetUser は UserInfo が返すユーザーを登録する。
func (c *Client) SetUser(u chat.User) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.users[u.ID] = u
}

// Messages は投稿されたメッセージを投稿順に返す。
func (c *Client) Messages() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Message(nil), c.messages...)
}
