package fake_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/client/chat/fake"
)

func TestDeliverPostUpdate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := fake.New()

	var wg sync.WaitGroup
	wg.Add(1)
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- c.Run(runCtx, func(ctx context.Context, m chat.Inbound) {
			defer wg.Done()
			ref, err := c.Post(ctx, m.ChannelID, m.RootTS(), chat.Content{Markdown: "…"})
			if err != nil {
				t.Error(err)
				return
			}
			if err := c.Update(ctx, ref, chat.Content{Markdown: "echo: " + m.Text}); err != nil {
				t.Error(err)
			}
		})
	}()

	if err := c.Deliver(ctx, chat.Inbound{ChannelID: "C1", TS: "1.1", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	msgs := c.Messages()
	if len(msgs) != 1 {
		t.Fatalf("messages = %d, want 1", len(msgs))
	}
	m := msgs[0]
	if m.ThreadTS != "1.1" || m.Content.Markdown != "echo: hi" || m.Updates != 1 {
		t.Errorf("message = %+v", m)
	}
}

func TestUpdateUnknownMessage(t *testing.T) {
	err := fake.New().Update(context.Background(), chat.MessageRef{ChannelID: "C1", TS: "x"}, chat.Content{})
	if err == nil {
		t.Fatal("Update of unknown message succeeded")
	}
}
