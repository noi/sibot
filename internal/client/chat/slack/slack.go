// Package slack implements chat.Client on top of slack-go/slack, receiving
// events over Socket Mode. It is the only package allowed to import the SDK.
package slack

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

var _ chat.Client = (*Client)(nil)

type Config struct {
	// BotToken is the Bot User OAuth Token (xoxb-), used for the Web API.
	BotToken string
	// AppToken is the App-Level Token (xapp-) with connections:write, used
	// only to open the Socket Mode connection.
	AppToken string

	// KnownThread is asked about a thread reply when the client hasn't seen
	// the bot take part in that thread since it started, e.g. after a
	// restart. It runs in the event's goroutine, after the ack. Nil means no.
	KnownThread func(ctx context.Context, channelID, threadTS string) bool

	// APIURL overrides the Web API base URL, e.g. "http://127.0.0.1:1234/api/".
	APIURL     string
	HTTPClient *http.Client
	Logger     *slog.Logger
}

type Client struct {
	api     *slack.Client
	log     *slog.Logger
	known   func(ctx context.Context, channelID, threadTS string) bool
	threads *threadSet

	// Set by Run from auth.test before any event is handled.
	botUserID string
}

// New checks the token prefixes up front: the two tokens come from different
// pages of the app settings and are easy to swap, and Slack's own error for a
// swapped token (not_allowed_token_type, invalid_auth) doesn't say which.
func New(cfg Config) (*Client, error) {
	if err := checkToken("bot token", cfg.BotToken, "xoxb-", "Bot User OAuth Token on the OAuth & Permissions page"); err != nil {
		return nil, err
	}
	if err := checkToken("app token", cfg.AppToken, "xapp-", "App-Level Token on the Basic Information page, with the connections:write scope"); err != nil {
		return nil, err
	}

	opts := []slack.Option{slack.OptionAppLevelToken(cfg.AppToken)}
	if cfg.APIURL != "" {
		opts = append(opts, slack.OptionAPIURL(cfg.APIURL))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, slack.OptionHTTPClient(cfg.HTTPClient))
	}
	// After OptionHTTPClient, so it wraps that client. chat.update is Tier 3
	// and streaming replies can hit 429; slack-go waits for Retry-After.
	opts = append(opts, slack.OptionRetry(3))

	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Client{
		api:     slack.New(cfg.BotToken, opts...),
		log:     log,
		known:   cfg.KnownThread,
		threads: newThreadSet(),
	}, nil
}

func checkToken(name, token, prefix, where string) error {
	switch {
	case token == "":
		return fmt.Errorf("slack %s is empty: want the %s (%s…)", name, where, prefix)
	case strings.HasPrefix(token, prefix):
		return nil
	case strings.HasPrefix(token, "xoxb-"), strings.HasPrefix(token, "xapp-"):
		return fmt.Errorf("slack %s starts with %q, want %q: the bot token and the app token look swapped (%s is the %s)",
			name, token[:5], prefix, prefix, where)
	default:
		return fmt.Errorf("slack %s has the wrong prefix, want %q: use the %s", name, prefix, where)
	}
}

func (c *Client) Post(ctx context.Context, channelID, threadTS string, content chat.Content) (chat.MessageRef, error) {
	opts, err := messageOptions(content)
	if err != nil {
		return chat.MessageRef{}, fmt.Errorf("slack chat.postMessage: %w", err)
	}
	if threadTS != "" {
		opts = append(opts, slack.MsgOptionTS(threadTS))
	}
	// Agent replies often cite several links; unfurling each would bury the answer.
	opts = append(opts, slack.MsgOptionDisableLinkUnfurl(), slack.MsgOptionDisableMediaUnfurl())
	ch, ts, err := c.api.PostMessageContext(ctx, channelID, opts...)
	if err != nil {
		return chat.MessageRef{}, fmt.Errorf("slack chat.postMessage to %s: %w", channelID, err)
	}
	if threadTS != "" {
		c.threads.add(ch, threadTS)
	} else {
		c.threads.add(ch, ts)
	}
	return chat.MessageRef{ChannelID: ch, TS: ts}, nil
}

func (c *Client) Update(ctx context.Context, ref chat.MessageRef, content chat.Content) error {
	opts, err := messageOptions(content)
	if err != nil {
		return fmt.Errorf("slack chat.update: %w", err)
	}
	if _, _, _, err := c.api.UpdateMessageContext(ctx, ref.ChannelID, ref.TS, opts...); err != nil {
		return fmt.Errorf("slack chat.update %s/%s: %w", ref.ChannelID, ref.TS, err)
	}
	return nil
}

func (c *Client) GetUser(ctx context.Context, userID string) (chat.User, error) {
	u, err := c.api.GetUserInfoContext(ctx, userID)
	if err != nil {
		return chat.User{}, fmt.Errorf("slack users.info %s: %w", userID, err)
	}
	// Slack shows real_name when display_name is unset.
	display := u.Profile.DisplayName
	if display == "" {
		display = u.Profile.RealName
	}
	return chat.User{ID: u.ID, Name: u.Name, DisplayName: display, IsBot: u.IsBot}, nil
}

var errEmptyContent = errors.New("content has neither markdown nor footer")

func messageOptions(content chat.Content) ([]slack.MsgOption, error) {
	body := toMrkdwn(content.Markdown)
	footer := toMrkdwn(content.Footer)
	if strings.TrimSpace(body) == "" && strings.TrimSpace(footer) == "" {
		return nil, errEmptyContent
	}
	blocks, fallback := buildBlocks(body, footer)
	return []slack.MsgOption{
		slack.MsgOptionText(fallback, false),
		slack.MsgOptionBlocks(blocks...),
	}, nil
}
