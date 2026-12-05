package claude

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// With Federation, the client exchanges the identity token at
// /v1/oauth/token and calls the API with the access token it gets.
func TestFederation(t *testing.T) {
	var (
		mu        sync.Mutex
		exchanged map[string]string
		auth      []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/v1/oauth/token" {
			_ = json.Unmarshal(body, &exchanged)
			_, _ = io.WriteString(w, `{"access_token":"sk-ant-oat-federated","token_type":"Bearer","expires_in":3600}`)
			return
		}
		auth = append(auth, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Api-Key"))
		_, _ = io.WriteString(w, `{"id":"sesn_1","type":"session_deleted"}`)
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, Federation: &Federation{
		IdentityToken:  func(context.Context) (string, error) { return "google.id.token", nil },
		RuleID:         "fdrl_test",
		OrganizationID: "00000000-0000-0000-0000-000000000000",
		WorkspaceID:    "wrkspc_test",
	}})
	_ = c.ArchiveSession(context.Background(), "sesn_1")

	mu.Lock()
	defer mu.Unlock()
	if exchanged["grant_type"] != "urn:ietf:params:oauth:grant-type:jwt-bearer" || exchanged["assertion"] != "google.id.token" ||
		exchanged["federation_rule_id"] != "fdrl_test" || exchanged["workspace_id"] != "wrkspc_test" {
		t.Errorf("exchange request = %v", exchanged)
	}
	if len(auth) == 0 || auth[0] != "Bearer sk-ant-oat-federated|" {
		t.Errorf("API calls authenticated with %v, want the federated token", auth)
	}
}
