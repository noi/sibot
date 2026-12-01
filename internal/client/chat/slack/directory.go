package slack

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

const (
	// Both methods take up to 1,000 a page. users.list is Tier 2 (about 20
	// calls a minute), so the larger the page, the fewer waits.
	directoryPageSize = 1000
	// directoryMaxPages bounds one listing; a workspace with more is
	// reported as an error rather than half listed.
	directoryMaxPages = 50
	// rateLimitRetries is how many Retry-After waits one page may take.
	rateLimitRetries = 3
)

// ListJoinedChannels pages through users.conversations (Tier 3) for the
// bot's own channels. Private channels need groups:read, which is
// optional; without it the public ones are listed alone.
func (c *Client) ListJoinedChannels(ctx context.Context) ([]chat.Conversation, bool, error) {
	chs, err := c.joinedChannels(ctx, []string{"public_channel", "private_channel"})
	if err == nil {
		return chs, true, nil
	}
	if !isMissingScope(err) {
		return nil, false, err
	}
	chs, err = c.joinedChannels(ctx, []string{"public_channel"})
	return chs, false, err
}

func (c *Client) joinedChannels(ctx context.Context, types []string) ([]chat.Conversation, error) {
	params := &slack.GetConversationsForUserParameters{Types: types, Limit: directoryPageSize, ExcludeArchived: true}
	var out []chat.Conversation
	for range directoryMaxPages {
		var (
			page   []slack.Channel
			cursor string
		)
		err := retryRateLimited(ctx, func() (err error) {
			page, cursor, err = c.api.GetConversationsForUserContext(ctx, params)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("slack users.conversations: %w", err)
		}
		for _, ch := range page {
			out = append(out, chat.Conversation{
				ID: ch.ID, Name: ch.Name, TeamID: ch.ContextTeamID,
				IsPrivate: ch.IsPrivate, IsMember: true,
			})
		}
		if cursor == "" {
			return out, nil
		}
		params.Cursor = cursor
	}
	return nil, fmt.Errorf("slack users.conversations: more than %d channels", directoryPageSize*directoryMaxPages)
}

// ListUsers pages through users.list, which needs users:read.
func (c *Client) ListUsers(ctx context.Context) ([]chat.User, error) {
	p := c.api.GetUsersPaginated(slack.GetUsersOptionLimit(directoryPageSize))
	var out []chat.User
	for range directoryMaxPages {
		err := retryRateLimited(ctx, func() (err error) {
			next, err := p.Next(ctx)
			if err == nil {
				p = next
			}
			return err
		})
		if p.Done(err) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("slack users.list: %w", err)
		}
		for _, u := range p.Users {
			// Slackbot is neither a bot nor an app user by these flags.
			if u.Deleted || u.IsBot || u.IsAppUser || u.ID == "USLACKBOT" {
				continue
			}
			display := u.Profile.DisplayName
			if display == "" {
				display = u.Profile.RealName
			}
			out = append(out, chat.User{ID: u.ID, Name: u.Name, DisplayName: display})
		}
	}
	return nil, fmt.Errorf("slack users.list: more than %d users", directoryPageSize*directoryMaxPages)
}

// retryRateLimited waits out Slack's Retry-After a few times: a listing
// spans many calls, and a short wait beats failing the whole of it.
func retryRateLimited(ctx context.Context, call func() error) error {
	for i := 0; ; i++ {
		err := call()
		rl, ok := errors.AsType[*slack.RateLimitedError](err)
		if !ok || i == rateLimitRetries {
			return err
		}
		t := time.NewTimer(rl.RetryAfter)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

func isMissingScope(err error) bool {
	var se slack.SlackErrorResponse
	return errors.As(err, &se) && se.Err == "missing_scope"
}
