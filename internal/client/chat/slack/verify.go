package slack

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

// Verify checks both tokens and says which app and workspace they belong to.
// auth.test and bots.info (users:read) use the bot token; apps.connections.open
// is the only method an app-level token can call, so it is how the app token
// is tested. It only hands out a WebSocket URL, which is never dialed here.
func (c *Client) Verify(ctx context.Context) (chat.Identity, error) {
	auth, err := c.api.AuthTestContext(ctx)
	if err != nil {
		return chat.Identity{}, fmt.Errorf("slack auth.test with the bot token: %w", err)
	}
	bot, err := c.api.GetBotInfoContext(ctx, slack.GetBotInfoParameters{Bot: auth.BotID})
	if err != nil {
		return chat.Identity{}, fmt.Errorf("slack bots.info %s: %w", auth.BotID, err)
	}
	if _, _, err := c.api.StartSocketModeContext(ctx); err != nil {
		return chat.Identity{}, fmt.Errorf("slack apps.connections.open with the app token: %w", err)
	}
	id := chat.Identity{
		TeamID:      auth.TeamID,
		TeamName:    auth.Team,
		BotUserID:   auth.UserID,
		BotUserName: auth.User,
		BotID:       auth.BotID,
		AppID:       bot.AppID,
	}
	if u, err := url.Parse(auth.URL); err == nil {
		id.TeamDomain, _, _ = strings.Cut(u.Hostname(), ".")
	}
	return id, nil
}
