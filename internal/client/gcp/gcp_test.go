package gcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
