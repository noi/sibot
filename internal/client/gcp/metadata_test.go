package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIdentityToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" {
			http.Error(w, "missing Metadata-Flavor", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/computeMetadata/v1/instance/service-accounts/default/identity" ||
			r.URL.Query().Get("audience") != "https://api.anthropic.com" || r.URL.Query().Get("format") != "full" {
			http.Error(w, "unexpected "+r.URL.String(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("eyJhbGciOiJSUzI1NiJ9.e30.sig\n"))
	}))
	defer srv.Close()
	m := Metadata{Host: strings.TrimPrefix(srv.URL, "http://")}
	tok, err := m.IdentityToken(context.Background(), "https://api.anthropic.com")
	if err != nil || tok != "eyJhbGciOiJSUzI1NiJ9.e30.sig" {
		t.Errorf("IdentityToken = %q, %v", tok, err)
	}
	if _, err := m.IdentityToken(context.Background(), "https://other"); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("a refused request: err = %v", err)
	}
}

func TestAccessToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" || r.URL.Path != "/computeMetadata/v1/instance/service-accounts/default/token" {
			http.Error(w, "unexpected "+r.URL.String(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"ya29.sibot-bot","expires_in":3599,"token_type":"Bearer"}`))
	}))
	defer srv.Close()
	m := Metadata{Host: strings.TrimPrefix(srv.URL, "http://")}
	tok, err := m.AccessToken(context.Background())
	if err != nil || tok.Value != "ya29.sibot-bot" {
		t.Fatalf("AccessToken = %+v, %v", tok, err)
	}
	if d := time.Until(tok.Expiry); d < 59*time.Minute || d > time.Hour {
		t.Errorf("expiry in %s, want about an hour", d)
	}
}

func TestCachedToken(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	calls := 0
	c := &cached{now: func() time.Time { return now }, fetch: func(context.Context) (Token, error) {
		calls++
		return Token{Value: fmt.Sprint("t", calls), Expiry: now.Add(time.Hour)}, nil
	}}
	ctx := context.Background()
	for range 3 {
		if tok, _ := c.Token(ctx); tok.Value != "t1" {
			t.Fatalf("Token = %q, want the cached t1", tok.Value)
		}
	}
	now = now.Add(59*time.Minute + time.Second)
	if tok, _ := c.Token(ctx); tok.Value != "t2" {
		t.Errorf("a minute before expiry: Token = %q, want a fresh t2", tok.Value)
	}
}
