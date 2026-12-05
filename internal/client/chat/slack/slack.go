// Package slack implements chat.Client on top of slack-go/slack, receiving
// events over Socket Mode or, with Config.Events, the Events API over HTTP.
// It is the only package allowed to import the SDK.
package slack

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/slack-go/slack"

	"github.com/noi/sibot/internal/client/chat"
)

var _ chat.Client = (*Client)(nil)

type Config struct {
	// BotToken is the Bot User OAuth Token (xoxb-), used for the Web API.
	BotToken string
	// AppToken is the App-Level Token (xapp-) with connections:write, used
	// only to open the Socket Mode connection: required without Events.
	AppToken string
	// SigningSecret verifies the Events API requests Slack signs for the
	// app: required with Events.
	SigningSecret string
	// Events, when set, is where Run receives the app's events, over HTTP,
	// instead of Socket Mode.
	Events *Events

	// APIURL overrides the Web API base URL, e.g. "http://127.0.0.1:1234/api/".
	APIURL     string
	HTTPClient *http.Client
	Logger     *slog.Logger
}

type Client struct {
	api *slack.Client
	log *slog.Logger

	appToken, signingSecret string
	events                  *Events
	// handle delivers an event while Run runs over HTTP, nil otherwise;
	// inflight counts the deliveries Run waits for.
	mu       sync.Mutex
	handle   func(chat.Inbound)
	inflight sync.WaitGroup

	// Set by Run from auth.test before any event is handled. host is the
	// workspace's, e.g. "sandbox.slack.com".
	botUserID, botID, host string
}

// New checks the token prefixes up front: the two tokens come from different
// pages of the app settings and are easy to swap, and Slack's own error for a
// swapped token (not_allowed_token_type, invalid_auth) doesn't say which.
func New(cfg Config) (*Client, error) {
	if err := checkToken("bot token", cfg.BotToken, "xoxb-", "Bot User OAuth Token on the OAuth & Permissions page"); err != nil {
		return nil, err
	}
	if cfg.Events == nil || cfg.AppToken != "" {
		if err := checkToken("app token", cfg.AppToken, "xapp-", "App-Level Token on the Basic Information page, with the connections:write scope"); err != nil {
			return nil, err
		}
	}
	if cfg.Events != nil || cfg.SigningSecret != "" {
		if err := CheckSigningSecret(cfg.SigningSecret); err != nil {
			return nil, err
		}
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
		api: slack.New(cfg.BotToken, opts...),
		log: log,

		appToken: cfg.AppToken, signingSecret: cfg.SigningSecret, events: cfg.Events,
	}, nil
}

// CheckSigningSecret checks the shape of a signing secret (Basic
// Information → App Credentials). Slack can't be asked whether it is right:
// a wrong one shows up as rejected requests.
func CheckSigningSecret(s string) error {
	switch {
	case s == "":
		return errors.New("slack signing secret is empty: want the Signing Secret from the Basic Information page (App Credentials)")
	case strings.HasPrefix(s, "xoxb-"), strings.HasPrefix(s, "xapp-"):
		return errors.New("slack signing secret looks like a token: want the Signing Secret from the Basic Information page (App Credentials), not a token")
	case len(s) < 16 || len(s) > 128 || !alnum(s):
		return errors.New("slack signing secret doesn't look like one: want the Signing Secret from the Basic Information page (App Credentials), letters and digits")
	}
	return nil
}

func alnum(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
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
		return chat.MessageRef{}, apiError("chat.postMessage to "+channelID, err)
	}
	return chat.MessageRef{ChannelID: ch, TS: ts}, nil
}

func (c *Client) Update(ctx context.Context, ref chat.MessageRef, content chat.Content) error {
	opts, err := messageOptions(content)
	if err != nil {
		return fmt.Errorf("slack chat.update: %w", err)
	}
	if _, _, _, err := c.api.UpdateMessageContext(ctx, ref.ChannelID, ref.TS, opts...); err != nil {
		return apiError("chat.update "+ref.ChannelID+"/"+ref.TS, err)
	}
	return nil
}

func (c *Client) GetUser(ctx context.Context, userID string) (chat.User, error) {
	u, err := c.api.GetUserInfoContext(ctx, userID)
	if err != nil {
		return chat.User{}, apiError("users.info "+userID, err)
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
