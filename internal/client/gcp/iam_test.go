package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type staticSource struct {
	tok   string
	quota string
	err   error
}

func (s staticSource) Token(context.Context) (Token, error) {
	return Token{Value: s.tok, Expiry: time.Now().Add(time.Hour)}, s.err
}

func (s staticSource) QuotaProject(context.Context) string { return s.quota }

// stub answers with fn's status and body, recording each request.
type stub struct {
	reqs []recorded
	fn   func(r recorded) (int, string)
}

type recorded struct {
	Method, Path, Auth, Quota string
	Body                      map[string]any
}

func (s *stub) start(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		rec := recorded{Method: r.Method, Path: r.URL.EscapedPath(), Auth: r.Header.Get("Authorization"), Quota: r.Header.Get("X-Goog-User-Project")}
		_ = json.Unmarshal(data, &rec.Body)
		s.reqs = append(s.reqs, rec)
		code, body := s.fn(rec)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const testSA = "sibot-investigate@example-project.iam.gserviceaccount.com"

func TestGenerateAccessToken(t *testing.T) {
	s := &stub{fn: func(r recorded) (int, string) {
		if strings.Contains(r.Path, "denied") {
			return 403, `{"error":{"code":403,"message":"Permission 'iam.serviceAccounts.getAccessToken' denied on resource (or it may not exist).","status":"PERMISSION_DENIED"}}`
		}
		return 200, `{"accessToken":"ya29.investigate","expireTime":"2026-12-06T10:00:00Z"}`
	}}
	im := Impersonator{Source: staticSource{tok: "ya29.sibot-bot", quota: "quota-project"}, BaseURL: s.start(t)}
	ctx := context.Background()

	tok, err := im.GenerateAccessToken(ctx, testSA, []string{"https://www.googleapis.com/auth/logging.read"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Value != "ya29.investigate" || !tok.Expiry.Equal(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("token = %+v", tok)
	}
	r := s.reqs[0]
	if r.Method != "POST" || r.Path != "/v1/projects/-/serviceAccounts/"+testSA+":generateAccessToken" {
		t.Errorf("request %s %s", r.Method, r.Path)
	}
	if r.Auth != "Bearer ya29.sibot-bot" || r.Quota != "quota-project" {
		t.Errorf("auth %q, quota project %q", r.Auth, r.Quota)
	}
	if r.Body["lifetime"] != "3600s" || len(r.Body["scope"].([]any)) != 1 {
		t.Errorf("body %v", r.Body)
	}

	_, err = im.GenerateAccessToken(ctx, "denied-account@example-project.iam.gserviceaccount.com", []string{ScopeCloudPlatform}, time.Hour)
	if !IsDenied(err) || !strings.Contains(err.Error(), "getAccessToken' denied") {
		t.Errorf("a denied impersonation: err = %v", err)
	}
	n := len(s.reqs)
	for _, bad := range []string{"", "someone@example.com", "123-compute@developer.gserviceaccount.com", "x@p.iam.gserviceaccount.com/../../v1"} {
		if _, err := im.GenerateAccessToken(ctx, bad, []string{ScopeCloudPlatform}, time.Hour); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	if len(s.reqs) != n {
		t.Error("an invalid email reached the API")
	}

	im.Source = staticSource{err: errors.New("no credentials")}
	if _, err := im.GenerateAccessToken(ctx, testSA, []string{ScopeCloudPlatform}, time.Hour); err == nil || !strings.Contains(err.Error(), "no credentials") {
		t.Errorf("without sibot's own token: err = %v", err)
	}
}

func TestTestProjectPermissions(t *testing.T) {
	s := &stub{fn: func(r recorded) (int, string) {
		switch r.Path {
		case "/v1/projects/logs-project:testIamPermissions":
			return 200, `{"permissions":["logging.logEntries.list"]}`
		case "/v1/projects/empty-project:testIamPermissions":
			return 200, `{}`
		}
		return 403, `{"error":{"code":403,"message":"The caller does not have permission"}}`
	}}
	rm := ResourceManager{BaseURL: s.start(t)}
	ctx := context.Background()
	perms := []string{"logging.logEntries.list", "bigquery.jobs.create"}

	got, err := rm.TestProjectPermissions(ctx, "ya29.investigate", "logs-project", perms)
	if err != nil || len(got) != 1 || got[0] != "logging.logEntries.list" {
		t.Errorf("TestProjectPermissions = %v, %v", got, err)
	}
	if r := s.reqs[0]; r.Auth != "Bearer ya29.investigate" || r.Quota != "" || len(r.Body["permissions"].([]any)) != 2 {
		t.Errorf("request %+v", r)
	}
	if got, err := rm.TestProjectPermissions(ctx, "t", "empty-project", perms); err != nil || len(got) != 0 {
		t.Errorf("none held: %v, %v", got, err)
	}
	if _, err := rm.TestProjectPermissions(ctx, "t", "hidden-project", perms); !IsDenied(err) {
		t.Errorf("a project out of reach: err = %v", err)
	}
	for _, bad := range []string{"", "123456789012", "Bad-Project", "p/../x"} {
		if _, err := rm.TestProjectPermissions(ctx, "t", bad, perms); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
