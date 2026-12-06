package gcpaccess

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/store"
)

// Tester tests which permissions a token's principal has on a project;
// gcp.ResourceManager is one.
type Tester interface {
	TestProjectPermissions(ctx context.Context, token, project string, perms []string) ([]string, error)
}

// Checker answers the admin service's check requests from the bot service,
// the only one that mints tokens: it impersonates each bot's service account
// and tests the permissions its services need on the resources their
// settings name, both ways: missing for an enabled service, still held for
// a disabled one.
type Checker struct {
	Store  Store
	Mint   Minter
	Test   Tester
	Logger *slog.Logger
	// Resync is how often requests are looked for without a change
	// notification (DefaultCheckResync when zero).
	Resync time.Duration
}

const (
	DefaultCheckResync = 30 * time.Second
	// checkLifetime is the check token's: it is used at once, and never
	// leaves the bot service.
	checkLifetime = 10 * time.Minute
)

// Watcher is store.Store's WatchChanges.
type Watcher interface {
	WatchChanges(ctx context.Context) <-chan struct{}
}

// Run checks every bot with a service account at once, then answers each
// request as it comes, until ctx is done.
func (c *Checker) Run(ctx context.Context, w Watcher) {
	log := c.log()
	resync := c.Resync
	if resync <= 0 {
		resync = DefaultCheckResync
	}
	changes := w.WatchChanges(ctx)
	t := time.NewTicker(resync)
	defer t.Stop()
	all := true
	for {
		if err := c.checkDue(ctx, all); err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, "gcp: check service accounts", "err", err)
		}
		all = false
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case <-t.C:
		}
	}
}

func (c *Checker) log() *slog.Logger {
	if c.Logger == nil {
		return slog.Default()
	}
	return c.Logger
}

// checkDue checks the bots with a request not yet answered, or all of them.
func (c *Checker) checkDue(ctx context.Context, all bool) error {
	gs, err := c.Store.ListGCP(ctx)
	if err != nil {
		return err
	}
	for id, g := range gs {
		chk, err := c.Store.GetGCPCheck(ctx, id)
		if err != nil {
			return err
		}
		due := g.CheckPending(chk) || (all && g.ServiceAccount != "")
		if !due {
			continue
		}
		res := c.Check(ctx, g)
		if err := c.Store.SaveGCPCheck(ctx, id, res); err != nil {
			c.log().WarnContext(ctx, "gcp: save check", "bot", id, "err", err)
		}
	}
	return nil
}

// Check tests g's service account. A bot without one gets an empty result,
// which clears what an earlier account was found to hold.
func (c *Checker) Check(ctx context.Context, g store.GCP) store.GCPCheck {
	res := store.GCPCheck{RequestedAt: g.CheckRequestedAt}
	if g.ServiceAccount == "" {
		return res
	}
	tok, err := c.Mint.GenerateAccessToken(ctx, g.ServiceAccount, []string{gcp.ScopeCloudPlatform}, checkLifetime)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	type key struct{ resource, perms string }
	held := map[key][]string{}
	failed := map[key]error{}
	for _, s := range Catalog {
		svc := g.Services[s.Key]
		for _, f := range s.Fields {
			for _, r := range svc.Settings[f.Key] {
				k := key{r, fmt.Sprint(f.Permissions)}
				if _, done := held[k]; !done && failed[k] == nil {
					got, err := c.Test.TestProjectPermissions(ctx, tok.Value, r, f.Permissions)
					if err != nil {
						failed[k] = err
					} else {
						held[k] = got
					}
				}
				fd := store.GCPFinding{Service: s.Key, Field: f.Key, Resource: r}
				err, got := failed[k], held[k]
				switch {
				case err != nil && svc.Enabled:
					// A project the account can't see at all holds none.
					fd.Error = err.Error()
					if gcp.IsDenied(err) {
						fd.Missing = f.Permissions
					}
				case err != nil && !gcp.IsDenied(err):
					fd.Error = err.Error()
				case err != nil:
					// Denied on a disabled service's project: as it should be.
				case svc.Enabled:
					for _, p := range f.Permissions {
						if !slices.Contains(got, p) {
							fd.Missing = append(fd.Missing, p)
						}
					}
				default:
					fd.Unneeded = got
				}
				if fd.Error != "" || len(fd.Missing) > 0 || len(fd.Unneeded) > 0 {
					res.Findings = append(res.Findings, fd)
				}
			}
		}
	}
	return res
}
