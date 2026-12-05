// Package claude implements agent.Client and agent.Resources on top of
// anthropic-sdk-go. It is the only package allowed to import the SDK.
package claude

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/noi/sibot/internal/client/agent"
)

// betaHeader is the Managed Agents beta this adapter is written against. The
// SDK hardcodes its own value per call; a client-level header overrides it, so
// this constant is what actually goes on the wire.
const betaHeader = "managed-agents-2026-04-01"

var (
	_ agent.Client = (*Client)(nil)
)

type Config struct {
	// APIKey, when set, is the credential. Otherwise the SDK finds one:
	// ANTHROPIC_API_KEY, a profile, or workload identity federation from
	// ANTHROPIC_FEDERATION_RULE_ID and friends with an identity token file.
	APIKey string
	// Federation, when set (and APIKey isn't), exchanges the identity tokens
	// it supplies for short-lived API tokens, which the SDK renews.
	Federation *Federation
	// BaseURL falls back to ANTHROPIC_BASE_URL, then the production API.
	BaseURL    string
	HTTPClient *http.Client
}

// Federation is workload identity federation with a token source of the
// caller's, such as Google Cloud's metadata server.
type Federation struct {
	IdentityToken    func(ctx context.Context) (string, error)
	RuleID           string
	OrganizationID   string
	ServiceAccountID string
	WorkspaceID      string
}

type Client struct {
	sdk anthropic.Client
}

func New(cfg Config) *Client {
	opts := []option.RequestOption{option.WithHeader("anthropic-beta", betaHeader)}
	switch {
	case cfg.APIKey != "":
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	case cfg.Federation != nil:
		f := cfg.Federation
		opts = append(opts, option.WithFederationTokenProvider(f.IdentityToken, option.FederationOptions{
			FederationRuleID: f.RuleID, OrganizationID: f.OrganizationID,
			ServiceAccountID: f.ServiceAccountID, WorkspaceID: f.WorkspaceID,
		}))
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}
	return &Client{sdk: anthropic.NewClient(opts...)}
}

func (c *Client) CreateSession(ctx context.Context, in agent.CreateSessionInput) (agent.Session, error) {
	ref := anthropic.BetaManagedAgentsAgentParams{ID: in.Agent.ID}
	if in.Agent.Version > 0 {
		ref.Version = param.NewOpt(int64(in.Agent.Version))
	}
	p := anthropic.BetaSessionNewParams{
		Agent:         anthropic.BetaSessionNewParamsAgentUnion{OfBetaManagedAgentsAgents: &ref},
		EnvironmentID: in.EnvironmentID,
		Metadata:      in.Metadata,
		VaultIDs:      in.VaultIDs,
	}
	if in.Title != "" {
		p.Title = param.NewOpt(in.Title)
	}
	if in.MemoryStoreID != "" {
		ms := &anthropic.BetaManagedAgentsMemoryStoreResourceParam{
			MemoryStoreID: in.MemoryStoreID,
			Access:        anthropic.BetaManagedAgentsMemoryStoreResourceParamAccess(in.MemoryAccess),
		}
		if in.MemoryInstructions != "" {
			ms.Instructions = param.NewOpt(in.MemoryInstructions)
		}
		p.Resources = append(p.Resources, anthropic.BetaSessionNewParamsResourceUnion{OfMemoryStore: ms})
	}
	for _, r := range in.Repositories {
		gr := &anthropic.BetaManagedAgentsGitHubRepositoryResourceParams{URL: r.URL, AuthorizationToken: r.Token}
		if r.MountPath != "" {
			gr.MountPath = param.NewOpt(r.MountPath)
		}
		switch {
		case r.Branch != "":
			gr.Checkout = anthropic.BetaManagedAgentsGitHubRepositoryResourceParamsCheckoutUnion{
				OfBranch: &anthropic.BetaManagedAgentsBranchCheckoutParam{Name: r.Branch},
			}
		case r.Commit != "":
			gr.Checkout = anthropic.BetaManagedAgentsGitHubRepositoryResourceParamsCheckoutUnion{
				OfCommit: &anthropic.BetaManagedAgentsCommitCheckoutParam{Sha: r.Commit},
			}
		}
		p.Resources = append(p.Resources, anthropic.BetaSessionNewParamsResourceUnion{OfGitHubRepository: gr})
	}
	s, err := c.sdk.Beta.Sessions.New(ctx, p)
	if err != nil {
		return agent.Session{}, wrapErr("create session", err)
	}
	return toSession(s), nil
}

func (c *Client) GetSession(ctx context.Context, id agent.SessionID) (agent.Session, error) {
	s, err := c.sdk.Beta.Sessions.Get(ctx, string(id), anthropic.BetaSessionGetParams{})
	if err != nil {
		return agent.Session{}, wrapErr("get session "+string(id), err)
	}
	return toSession(s), nil
}

func (c *Client) ArchiveSession(ctx context.Context, id agent.SessionID) error {
	_, err := c.sdk.Beta.Sessions.Archive(ctx, string(id), anthropic.BetaSessionArchiveParams{})
	return wrapErr("archive session "+string(id), err)
}

// Interrupt ends the running turn; the turn's stream then sees
// session.status_idle with end_turn, not a distinct stop reason.
func (c *Client) Interrupt(ctx context.Context, id agent.SessionID) error {
	_, err := c.sdk.Beta.Sessions.Events.Send(ctx, string(id), anthropic.BetaSessionEventSendParams{
		Events: []anthropic.BetaManagedAgentsEventParamsUnion{{
			OfUserInterrupt: &anthropic.BetaManagedAgentsUserInterruptEventParams{},
		}},
	})
	return wrapErr("interrupt session "+string(id), err)
}

func (c *Client) ListEvents(ctx context.Context, id agent.SessionID, cursor string) (agent.Page[agent.Event], error) {
	p := anthropic.BetaSessionEventListParams{}
	if cursor != "" {
		p.Page = param.NewOpt(cursor)
	}
	page, err := c.sdk.Beta.Sessions.Events.List(ctx, string(id), p)
	if err != nil {
		return agent.Page[agent.Event]{}, wrapErr("list events of session "+string(id), err)
	}
	out := agent.Page[agent.Event]{NextCursor: page.NextPage}
	for _, e := range page.Data {
		ev, err := decodeEvent([]byte(e.RawJSON()))
		if err != nil {
			return agent.Page[agent.Event]{}, fmt.Errorf("list events of session %s: %w", id, err)
		}
		out.Items = append(out.Items, ev.event)
	}
	return out, nil
}

func (c *Client) ListSessionResources(ctx context.Context, id agent.SessionID) ([]agent.SessionResource, error) {
	var out []agent.SessionResource
	it := c.sdk.Beta.Sessions.Resources.ListAutoPaging(ctx, string(id), anthropic.BetaSessionResourceListParams{})
	for it.Next() {
		r := it.Current()
		out = append(out, agent.SessionResource{ID: r.ID, Type: r.Type, URL: r.URL})
	}
	if err := it.Err(); err != nil {
		return nil, wrapErr("list resources of session "+string(id), err)
	}
	return out, nil
}

func (c *Client) UpdateResourceToken(ctx context.Context, id agent.SessionID, resourceID, token string) error {
	_, err := c.sdk.Beta.Sessions.Resources.Update(ctx, resourceID, anthropic.BetaSessionResourceUpdateParams{
		SessionID: string(id), AuthorizationToken: token,
	})
	return wrapErr("update token of resource "+resourceID+" in session "+string(id), err)
}

func toSession(s *anthropic.BetaManagedAgentsSession) agent.Session {
	status := agent.SessionStatus(s.Status)
	// Archiving is a timestamp, not a status, in the API.
	if !s.ArchivedAt.IsZero() {
		status = agent.StatusArchived
	}
	return agent.Session{
		ID:            agent.SessionID(s.ID),
		Agent:         agent.AgentRef{ID: s.Agent.ID, Version: int(s.Agent.Version)},
		EnvironmentID: s.EnvironmentID,
		Status:        status,
		Title:         s.Title,
		Metadata:      s.Metadata,
	}
}

func wrapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("%s: %w: %w", op, agent.ErrNotFound, err)
		case http.StatusConflict:
			return fmt.Errorf("%s: %w: %w", op, agent.ErrConflict, err)
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}
