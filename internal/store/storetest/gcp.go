package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/noi/sibot/internal/store"
)

func testGCP(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	b := createBot(t, s, "alpha")
	other := createBot(t, s, "beta")

	if g, err := s.GetGCP(ctx, b.ID); err != nil || !reflect.DeepEqual(g, store.GCP{}) {
		t.Errorf("never saved: %+v, %v", g, err)
	}
	if _, err := s.GetGCP(ctx, store.NewBotID()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown bot: err = %v", err)
	}
	if got, err := s.ListGCP(ctx); err != nil || len(got) != 0 {
		t.Errorf("ListGCP with none saved = %+v, %v", got, err)
	}

	set := store.GCPSettings{
		ServiceAccount: "investigate@example-project.iam.gserviceaccount.com",
		Services: map[string]store.GCPService{
			"logging":  {Enabled: true, Settings: map[string][]string{"projects": {"logs-a", "logs-b"}}},
			"bigquery": {Settings: map[string][]string{"job_project": {"jobs-p"}, "data_projects": {"data-p"}}},
		},
	}
	c.advance(time.Second)
	if err := s.SaveGCPSettings(ctx, b.ID, set, false); err != nil {
		t.Fatal(err)
	}
	g, err := s.GetGCP(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.GCPSettings, set) {
		t.Errorf("settings = %+v, want %+v", g.GCPSettings, set)
	}
	if !g.CheckRequestedAt.Equal(c.now()) || !g.UpdatedAt.Equal(c.now()) || !g.RevokedAt.IsZero() || g.VaultID != "" {
		t.Errorf("after the first save: %+v", g)
	}
	if !g.AnyEnabled() {
		t.Error("AnyEnabled = false with logging on")
	}

	c.advance(time.Second)
	if err := s.SaveGCPResources(ctx, b.ID, "vlt_1", "vcrd_1"); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GetGCP(ctx, b.ID)
	if g.VaultID != "vlt_1" || g.CredentialID != "vcrd_1" || !reflect.DeepEqual(g.GCPSettings, set) || !g.CheckRequestedAt.Equal(t0.Add(time.Second)) {
		t.Errorf("after SaveGCPResources: %+v", g)
	}

	c.advance(time.Second)
	set.Services["logging"] = store.GCPService{Settings: set.Services["logging"].Settings}
	if err := s.SaveGCPSettings(ctx, b.ID, set, true); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GetGCP(ctx, b.ID)
	if !g.RevokedAt.Equal(c.now()) || g.AnyEnabled() || g.VaultID != "vlt_1" {
		t.Errorf("after a revoking save: %+v", g)
	}
	if err := s.SaveGCPResources(ctx, b.ID, "vlt_1", ""); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.GetGCP(ctx, b.ID); g.CredentialID != "" || g.VaultID != "vlt_1" {
		t.Errorf("credential cleared: %+v", g)
	}

	// Requests and checks.
	chk, err := s.GetGCPCheck(ctx, b.ID)
	if err != nil || !reflect.DeepEqual(chk, store.GCPCheck{}) {
		t.Errorf("no check yet: %+v, %v", chk, err)
	}
	if !g.CheckPending(chk) {
		t.Error("CheckPending = false before any check")
	}
	c.advance(time.Second)
	found := []store.GCPFinding{
		{Service: "logging", Field: "projects", Resource: "logs-a", Unneeded: []string{"logging.logEntries.list"}},
		{Service: "bigquery", Field: "data_projects", Resource: "data-p", Error: "403 Forbidden"},
	}
	if err := s.SaveGCPCheck(ctx, b.ID, store.GCPCheck{RequestedAt: g.CheckRequestedAt, Findings: found}); err != nil {
		t.Fatal(err)
	}
	chk, _ = s.GetGCPCheck(ctx, b.ID)
	if !chk.CheckedAt.Equal(c.now()) || !chk.RequestedAt.Equal(g.CheckRequestedAt) || !reflect.DeepEqual(chk.Findings, found) || chk.Error != "" {
		t.Errorf("check = %+v", chk)
	}
	if g.CheckPending(chk) {
		t.Error("CheckPending = true once answered")
	}
	c.advance(time.Second)
	if err := s.RequestGCPCheck(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GetGCP(ctx, b.ID)
	if !g.CheckRequestedAt.Equal(c.now()) || !g.CheckPending(chk) {
		t.Errorf("after RequestGCPCheck: %+v", g)
	}

	c.advance(time.Second)
	if err := s.SaveGCPTurnError(ctx, b.ID, "403: getAccessToken denied"); err != nil {
		t.Fatal(err)
	}
	chk, _ = s.GetGCPCheck(ctx, b.ID)
	if chk.TurnError != "403: getAccessToken denied" || !chk.TurnErrorAt.Equal(c.now()) || !reflect.DeepEqual(chk.Findings, found) {
		t.Errorf("turn error kept apart from the check: %+v", chk)
	}
	if err := s.SaveGCPCheck(ctx, b.ID, store.GCPCheck{RequestedAt: g.CheckRequestedAt, Error: "no token"}); err != nil {
		t.Fatal(err)
	}
	chk, _ = s.GetGCPCheck(ctx, b.ID)
	if chk.Error != "no token" || chk.Findings != nil || chk.TurnError == "" {
		t.Errorf("a new check keeps the turn error: %+v", chk)
	}
	if err := s.SaveGCPTurnError(ctx, b.ID, ""); err != nil {
		t.Fatal(err)
	}
	if chk, _ = s.GetGCPCheck(ctx, b.ID); chk.TurnError != "" || !chk.TurnErrorAt.IsZero() || chk.Error != "no token" {
		t.Errorf("turn error cleared: %+v", chk)
	}

	if err := s.SaveGCPSettings(ctx, other.ID, store.GCPSettings{ServiceAccount: set.ServiceAccount}, false); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListGCP(ctx)
	if err != nil || len(all) != 2 || all[other.ID].ServiceAccount != set.ServiceAccount || all[b.ID].VaultID != "vlt_1" {
		t.Errorf("ListGCP = %+v, %v", all, err)
	}

	// Deleting forgets it all.
	if err := s.DeleteBot(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetGCP(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetGCP of a deleted bot: err = %v", err)
	}
	if chk, err := s.GetGCPCheck(ctx, b.ID); err != nil || !reflect.DeepEqual(chk, store.GCPCheck{}) {
		t.Errorf("GetGCPCheck of a deleted bot = %+v, %v", chk, err)
	}
	for name, write := range map[string]func() error{
		"SaveGCPSettings":  func() error { return s.SaveGCPSettings(ctx, b.ID, set, false) },
		"SaveGCPResources": func() error { return s.SaveGCPResources(ctx, b.ID, "v", "c") },
		"RequestGCPCheck":  func() error { return s.RequestGCPCheck(ctx, b.ID) },
		"SaveGCPCheck":     func() error { return s.SaveGCPCheck(ctx, b.ID, store.GCPCheck{}) },
		"SaveGCPTurnError": func() error { return s.SaveGCPTurnError(ctx, b.ID, "x") },
	} {
		if err := write(); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s on a deleted bot: err = %v", name, err)
		}
	}
	if all, _ := s.ListGCP(ctx); len(all) != 1 {
		t.Errorf("ListGCP after delete = %+v", all)
	}
}
