package gcpaccess

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/store"
)

// Minter mints access tokens for a service account; gcp.Impersonator is
// one. Only the bot service has one: the admin service never mints.
type Minter interface {
	GenerateAccessToken(ctx context.Context, email string, scopes []string, lifetime time.Duration) (gcp.Token, error)
}

// Store is the part of store.Store the bot service's side uses.
type Store interface {
	GetGCP(ctx context.Context, botID string) (store.GCP, error)
	ListGCP(ctx context.Context) (map[string]store.GCP, error)
	GetGCPCheck(ctx context.Context, botID string) (store.GCPCheck, error)
	SaveGCPCheck(ctx context.Context, botID string, c store.GCPCheck) error
	SaveGCPTurnError(ctx context.Context, botID, msg string) error
}

var _ Store = store.Store(nil)

// TokenLifetime is how long a turn's token lasts, the most the IAM
// Credentials API gives without an organization policy exception. A turn
// can't renew it, so a longer turn loses access.
const TokenLifetime = time.Hour

// Runtime is the bot service's side: it mints each bot's token before each
// of its turns.
type Runtime struct {
	store  Store
	vaults agent.Vaults
	mint   Minter
	log    *slog.Logger

	mu sync.Mutex
	// failing are the bots whose last turn error was saved and not yet
	// cleared, as far as this process knows; a bot not in it is checked
	// once.
	failing map[string]bool
}

func NewRuntime(st Store, vaults agent.Vaults, mint Minter, log *slog.Logger) *Runtime {
	if log == nil {
		log = slog.Default()
	}
	return &Runtime{store: st, vaults: vaults, mint: mint, log: log, failing: map[string]bool{}}
}

// Bot is one bot's access, for bot.Config.GCP.
type Bot struct {
	r  *Runtime
	id string
}

func (r *Runtime) ForBot(id string) *Bot { return &Bot{r: r, id: id} }

// BeforeTurn mints a token for the bot's service account with the scopes
// of its enabled services, and puts it in the bot's credential. A failure
// is logged and saved as the check's TurnError, for the admin UI; the turn
// goes on, and the agent's calls fail with an auth error the prompt tells
// it how to report.
func (b *Bot) BeforeTurn(ctx context.Context) {
	g, err := b.r.store.GetGCP(ctx, b.id)
	if err != nil {
		b.r.log.ErrorContext(ctx, "gcp: read settings before a turn", "bot", b.id, "err", err)
		return
	}
	on := Enabled(g.GCPSettings)
	if len(on) == 0 || g.CredentialID == "" {
		return
	}
	err = b.rotate(ctx, g, on)
	if err != nil {
		b.r.log.ErrorContext(ctx, "gcp: renew token before a turn", "bot", b.id, "err", err)
	}
	b.r.recordTurn(ctx, b.id, err)
}

func (b *Bot) rotate(ctx context.Context, g store.GCP, on []Service) error {
	tok, err := b.r.mint.GenerateAccessToken(ctx, g.ServiceAccount, Scopes(on), TokenLifetime)
	if err != nil {
		return err
	}
	if _, err := b.r.vaults.UpdateEnvCredential(ctx, g.VaultID, g.CredentialID, agent.EnvCredentialUpdate{Secret: tok.Value}); err != nil {
		return fmt.Errorf("put the token in the credential: %w", err)
	}
	return nil
}

// recordTurn saves err as the bot's turn error, or clears a saved one.
func (r *Runtime) recordTurn(ctx context.Context, id string, err error) {
	r.mu.Lock()
	failing, known := r.failing[id]
	r.mu.Unlock()
	msg := ""
	if err != nil {
		msg = err.Error()
	} else if known && !failing {
		return
	}
	if serr := r.store.SaveGCPTurnError(ctx, id, msg); serr != nil {
		r.log.WarnContext(ctx, "gcp: save turn error", "bot", id, "err", serr)
		return
	}
	r.mu.Lock()
	r.failing[id] = err != nil
	r.mu.Unlock()
}

// RevokedSince reports whether the bot's access was narrowed after t.
func (b *Bot) RevokedSince(ctx context.Context, t time.Time) bool {
	g, err := b.r.store.GetGCP(ctx, b.id)
	if err != nil {
		b.r.log.WarnContext(ctx, "gcp: read settings after a turn", "bot", b.id, "err", err)
		return false
	}
	return g.RevokedAt.After(t)
}
