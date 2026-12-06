package gcpaccess

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

// fakeIAM holds each project's granted permissions; a project missing from
// it denies the caller.
type fakeIAM struct {
	mu      sync.Mutex
	granted map[string][]string
	tokens  []string
	calls   int
}

func (f *fakeIAM) TestProjectPermissions(_ context.Context, token, project string, perms []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.tokens = append(f.tokens, token)
	g, ok := f.granted[project]
	if !ok {
		return nil, &gcp.APIError{Status: 403, Message: "The caller does not have permission"}
	}
	var out []string
	for _, p := range perms {
		if slices.Contains(g, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	mint := &fakeMinter{fail: map[string]error{}}
	iam := &fakeIAM{granted: map[string][]string{
		// logging is off, but its project still grants it; logs-b holds
		// nothing.
		"logs-a": {"logging.logEntries.list", "bigquery.tables.list"},
		"logs-b": {},
		"jobs-p": {"bigquery.jobs.create"},
		// data-p lacks getData; the job project is fine.
		"data-p": {"bigquery.datasets.get", "bigquery.tables.list"},
	}}
	c := &Checker{Mint: mint, Test: iam}
	set := settings(false, true)
	set.Services["bigquery"].Settings["data_projects"] = []string{"data-p", "logs-a", "hidden-p"}
	req := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

	got := c.Check(ctx, store.GCP{GCPSettings: set, CheckRequestedAt: req})
	want := []store.GCPFinding{
		{Service: "logging", Field: "projects", Resource: "logs-a", Unneeded: []string{"logging.logEntries.list"}},
		{Service: "bigquery", Field: "data_projects", Resource: "data-p", Missing: []string{"bigquery.tables.getData"}},
		{Service: "bigquery", Field: "data_projects", Resource: "logs-a", Missing: []string{"bigquery.datasets.get", "bigquery.tables.getData"}},
		{Service: "bigquery", Field: "data_projects", Resource: "hidden-p", Missing: []string{"bigquery.datasets.get", "bigquery.tables.list", "bigquery.tables.getData"},
			Error: "403 Forbidden: The caller does not have permission"},
	}
	if !got.RequestedAt.Equal(req) || got.Error != "" || !reflect.DeepEqual(got.Findings, want) {
		t.Errorf("Check =\n%+v\nwant\n%+v", got.Findings, want)
	}
	if len(mint.calls) != 1 || mint.calls[0].Email != sa || !slices.Equal(mint.calls[0].Scopes, []string{gcp.ScopeCloudPlatform}) || mint.calls[0].Lifetime > 15*time.Minute {
		t.Errorf("minted %+v", mint.calls)
	}

	// All granted, all as wanted: no findings.
	iam.granted["data-p"] = append(iam.granted["data-p"], "bigquery.tables.getData")
	set.Services["bigquery"].Settings["data_projects"] = []string{"data-p"}
	set.Services["logging"].Settings["projects"] = []string{"logs-b"}
	if got := c.Check(ctx, store.GCP{GCPSettings: set}); got.Findings != nil || got.Error != "" {
		t.Errorf("a clean check: %+v", got)
	}

	// No token: the check says why.
	mint.fail[sa] = &gcp.APIError{Status: 403, Message: "iam.serviceAccounts.getAccessToken denied"}
	if got := c.Check(ctx, store.GCP{GCPSettings: set}); got.Error == "" || got.Findings != nil {
		t.Errorf("without a token: %+v", got)
	}
	// No account: an empty result, nothing minted.
	n := len(mint.calls)
	if got := c.Check(ctx, store.GCP{}); !reflect.DeepEqual(got, store.GCPCheck{}) || len(mint.calls) != n {
		t.Errorf("without an account: %+v", got)
	}
}

// The checker checks every bot when it starts, then answers requests.
func TestCheckerRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := sqlite.Open(ctx, sqlite.Config{Path: sqlite.Memory, WatchInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b, _ := st.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"})
	if err := st.SaveGCPSettings(ctx, b.ID, settings(true, false), false); err != nil {
		t.Fatal(err)
	}
	g, _ := st.GetGCP(ctx, b.ID)
	// Answered already, as by an earlier bot service: the start checks it
	// again anyway.
	if err := st.SaveGCPCheck(ctx, b.ID, store.GCPCheck{RequestedAt: g.CheckRequestedAt}); err != nil {
		t.Fatal(err)
	}
	iam := &fakeIAM{granted: map[string][]string{"logs-a": {"logging.logEntries.list"}}}
	c := &Checker{Store: st, Mint: &fakeMinter{fail: map[string]error{}}, Test: iam, Logger: slog.New(slog.DiscardHandler), Resync: time.Hour}
	go c.Run(ctx, st)

	findings := func() []store.GCPFinding {
		chk, _ := st.GetGCPCheck(ctx, b.ID)
		return chk.Findings
	}
	waitFor(t, "the first check", func() bool { return len(findings()) == 1 && findings()[0].Resource == "logs-b" })

	iam.mu.Lock()
	iam.granted["logs-b"] = []string{"logging.logEntries.list"}
	iam.mu.Unlock()
	time.Sleep(5 * time.Millisecond) // the store's clock is in milliseconds
	if err := st.RequestGCPCheck(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the requested check", func() bool { return findings() == nil })
	g, _ = st.GetGCP(ctx, b.ID)
	chk, _ := st.GetGCPCheck(ctx, b.ID)
	if g.CheckPending(chk) {
		t.Errorf("still pending: requested %v, answered %v", g.CheckRequestedAt, chk.RequestedAt)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
