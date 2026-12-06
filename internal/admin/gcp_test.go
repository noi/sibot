package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/store"
)

const testSA = "investigate@sa-project.iam.gserviceaccount.com"

func TestGCP(t *testing.T) {
	h := newHarness(t, func(c *Config) {
		c.BotPrincipal = "serviceAccount:sibot-bot@sibot-project.iam.gserviceaccount.com"
	})
	a, b := h.create("alpha"), h.create("beta")
	ctx := context.Background()

	code, body := h.do("GET", "/api/bots/"+a+"/gcp", nil)
	var v gcpJSON
	if err := json.Unmarshal([]byte(body), &v); code != http.StatusOK || err != nil {
		t.Fatalf("GET = %d %s", code, body)
	}
	if v.ServiceAccount != "" || len(v.Services) != 2 || v.Services[0].Key != "logging" || v.Services[0].Enabled || len(v.Commands.Setup) != 0 || v.Check.Pending {
		t.Errorf("a fresh bot: %s", body)
	}

	in := map[string]any{
		"serviceAccount": testSA,
		"services": map[string]any{
			"logging":  map[string]any{"enabled": true, "settings": map[string][]string{"projects": {"logs-p"}}},
			"bigquery": map[string]any{"enabled": false, "settings": map[string][]string{"job_project": {"jobs-p"}}},
		},
	}
	code, body = h.do("PUT", "/api/bots/"+a+"/gcp", in)
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	_ = json.Unmarshal([]byte(body), &v)
	if !v.Services[0].Enabled || v.Services[1].Fields[0].Values[0] != "jobs-p" || !v.Check.Pending || !v.BotPrincipalKnown {
		t.Errorf("after PUT: %s", body)
	}
	if !strings.Contains(strings.Join(v.Commands.Setup, "\n"), "add-iam-policy-binding logs-p --member=serviceAccount:"+testSA+" --role=roles/logging.viewer") {
		t.Errorf("commands: %v", v.Commands.Setup)
	}

	// A second bot on the same account sees the first one.
	if code, body := h.do("PUT", "/api/bots/"+b+"/gcp", map[string]any{"serviceAccount": testSA}); code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	_, body = h.do("GET", "/api/bots/"+b+"/gcp", nil)
	_ = json.Unmarshal([]byte(body), &v)
	if len(v.SharedWith) != 1 || v.SharedWith[0].Name != "alpha" {
		t.Errorf("shared with: %s", body)
	}

	// The bot service answers the check; a re-check asks again.
	g, _ := h.st.GetGCP(ctx, a)
	if err := h.st.SaveGCPCheck(ctx, a, store.GCPCheck{RequestedAt: g.CheckRequestedAt, Findings: []store.GCPFinding{
		{Service: "bigquery", Field: "job_project", Resource: "jobs-p", Unneeded: []string{"bigquery.jobs.create"}},
	}}); err != nil {
		t.Fatal(err)
	}
	_, body = h.do("GET", "/api/bots/"+a+"/gcp", nil)
	_ = json.Unmarshal([]byte(body), &v)
	if v.Check.Pending || v.Check.CheckedAt == nil || len(v.Check.Findings) != 1 || len(v.Commands.Cleanup) != 1 {
		t.Errorf("after the check: %s", body)
	}
	code, body = h.do("POST", "/api/bots/"+a+"/gcp/check", nil)
	_ = json.Unmarshal([]byte(body), &v)
	if code != http.StatusOK {
		t.Errorf("re-check = %d %s", code, body)
	}

	// Refused: an invalid project, a service on without an account.
	bad := map[string]any{"serviceAccount": testSA, "services": map[string]any{
		"logging": map[string]any{"enabled": true, "settings": map[string][]string{"projects": {"Not A Project"}}},
	}}
	if code, body := h.do("PUT", "/api/bots/"+a+"/gcp", bad); code != http.StatusBadRequest {
		t.Errorf("an invalid project: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/bots/"+a+"/gcp", map[string]any{"services": map[string]any{"logging": map[string]any{"enabled": true}}}); code != http.StatusBadRequest {
		t.Errorf("no account: %d", code)
	}
	if code, _ := h.do("GET", "/api/bots/"+store.NewBotID()+"/gcp", nil); code != http.StatusNotFound {
		t.Errorf("an unknown bot: %d", code)
	}
}
