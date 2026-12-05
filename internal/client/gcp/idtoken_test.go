package gcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An ADC file as gcloud auth application-default login
// --impersonate-service-account writes it, with the token endpoint moved.
func writeADC(t *testing.T, content map[string]any) {
	t.Helper()
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "application_default_credentials.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

func TestImpersonatedADCIdentityToken(t *testing.T) {
	const account = "sibot-admin@my-project.iam.gserviceaccount.com"
	var got struct {
		path, auth string
		body       map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "user-refresh" {
				http.Error(w, "bad refresh: "+r.Form.Encode(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"user-access","token_type":"Bearer","expires_in":3600}`)
		case strings.HasSuffix(r.URL.Path, ":generateIdToken"):
			got.path, got.auth = r.URL.Path, r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&got.body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"token":"id.token.sig"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	writeADC(t, map[string]any{
		"type":                              "impersonated_service_account",
		"service_account_impersonation_url": "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/" + account + ":generateAccessToken",
		"delegates":                         []string{},
		"source_credentials": map[string]any{
			"type":          "authorized_user",
			"client_id":     "client",
			"client_secret": "secret",
			"refresh_token": "user-refresh",
			"token_uri":     srv.URL + "/token",
		},
	})

	tok, err := ImpersonatedADC{endpoint: srv.URL + "/"}.IdentityToken(context.Background(), "https://api.anthropic.com")
	if err != nil || tok != "id.token.sig" {
		t.Fatalf("IdentityToken = %q, %v", tok, err)
	}
	// The person's own credentials ask for the service account's token, with
	// its email in it.
	if got.path != "/v1/projects/-/serviceAccounts/"+account+":generateIdToken" || got.auth != "Bearer user-access" {
		t.Errorf("generateIdToken: %s with %q", got.path, got.auth)
	}
	if got.body["audience"] != "https://api.anthropic.com" || got.body["includeEmail"] != true {
		t.Errorf("generateIdToken body: %v", got.body)
	}
}

func TestImpersonatedADCRefuses(t *testing.T) {
	for name, adc := range map[string]map[string]any{
		"a person's own credentials": {
			"type": "authorized_user", "client_id": "c", "client_secret": "s", "refresh_token": "r",
		},
		"no account in the URL": {
			"type": "impersonated_service_account", "service_account_impersonation_url": "https://example.com/",
			"source_credentials": map[string]any{"type": "authorized_user", "client_id": "c", "client_secret": "s", "refresh_token": "r"},
		},
	} {
		writeADC(t, adc)
		if _, err := (ImpersonatedADC{endpoint: "http://127.0.0.1:1/"}).IdentityToken(context.Background(), "aud"); err == nil {
			t.Errorf("%s: no error", name)
		} else if name == "a person's own credentials" && !strings.Contains(err.Error(), "--impersonate-service-account") {
			t.Errorf("%s: err = %v, want the gcloud command", name, err)
		}
	}
}
