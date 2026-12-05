package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeAdmin is the part of the Admin API the wif command uses, in memory.
// Lists return one item per page, so paging is always exercised.
type fakeAdmin struct {
	mu          sync.Mutex
	issuers     []map[string]any
	accounts    []map[string]any
	members     map[string][]string
	rules       []map[string]any
	workspaces  []workspace
	posts       []string
	lastRuleReq map[string]any
	// forbidden answers as for an individual account: 403 from /me and
	// the workspaces, 404 from the rest.
	forbidden bool
}

func newFakeAdmin() *fakeAdmin {
	return &fakeAdmin{
		members:    map[string][]string{},
		workspaces: []workspace{{ID: "wrkspc_default", Name: "Default"}, {ID: "wrkspc_bots", Name: "Bots"}},
	}
}

func (f *fakeAdmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test-token" {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	if r.Header.Get("Anthropic-Version") != apiVersion {
		http.Error(w, `{"error":"version"}`, http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden {
		if r.URL.Path == "/v1/organizations/me" || r.URL.Path == "/v1/organizations/workspaces" {
			http.Error(w, `{"type":"error","error":{"type":"permission_error","message":"Missing permissions."}}`, http.StatusForbidden)
		} else {
			http.Error(w, `{"type":"error","error":{"type":"not_found_error","message":"Not found"}}`, http.StatusNotFound)
		}
		return
	}
	var body map[string]any
	if r.Method == http.MethodPost {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "content type", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.posts = append(f.posts, r.URL.Path)
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/organizations/")
	parts := strings.Split(path, "/")
	switch {
	case path == "me":
		reply(w, map[string]any{"id": "00000000-0000-0000-0000-000000000001", "type": "organization"})
	case path == "workspaces":
		f.workspacePage(w, r)
	case path == "federation_issuers" && r.Method == http.MethodGet:
		page(w, r, f.issuers)
	case path == "federation_issuers":
		f.issuers = append(f.issuers, f.make(w, body, "fdis_", f.issuers))
	case path == "service_accounts" && r.Method == http.MethodGet:
		page(w, r, f.accounts)
	case path == "service_accounts":
		f.accounts = append(f.accounts, f.make(w, body, "svac_", f.accounts))
	case len(parts) == 2 && parts[0] == "service_accounts":
		for _, a := range f.accounts {
			if a["id"] == parts[1] {
				reply(w, a)
				return
			}
		}
		http.NotFound(w, r)
	case len(parts) == 3 && parts[0] == "service_accounts" && parts[2] == "workspaces" && r.Method == http.MethodGet:
		var list []map[string]any
		for _, ws := range f.members[parts[1]] {
			list = append(list, map[string]any{"workspace_id": ws, "service_account_id": parts[1]})
		}
		page(w, r, list)
	case len(parts) == 3 && parts[0] == "service_accounts" && parts[2] == "workspaces":
		f.members[parts[1]] = append(f.members[parts[1]], body["workspace_id"].(string))
		reply(w, body)
	case path == "federation_rules" && r.Method == http.MethodGet:
		page(w, r, f.rules)
	case path == "federation_rules":
		f.lastRuleReq = body
		made := f.make(w, body, "fdrl_", f.rules)
		if made != nil {
			made["workspace_ids"] = []string{body["workspace_id"].(string)}
			f.rules = append(f.rules, made)
		}
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAdmin) make(w http.ResponseWriter, body map[string]any, prefix string, existing []map[string]any) map[string]any {
	for _, e := range existing {
		if e["name"] == body["name"] {
			http.Error(w, `{"error":"name taken"}`, http.StatusConflict)
			return nil
		}
	}
	made := map[string]any{"id": fmt.Sprintf("%s%d", prefix, len(existing)+1), "archived_at": nil}
	for k, v := range body {
		made[k] = v
	}
	reply(w, made)
	return made
}

func (f *fakeAdmin) workspacePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("include_default") != "true" {
		http.Error(w, "want include_default", http.StatusBadRequest)
		return
	}
	i := 0
	if after := r.URL.Query().Get("after_id"); after != "" {
		for j, ws := range f.workspaces {
			if ws.ID == after {
				i = j + 1
			}
		}
	}
	reply(w, map[string]any{
		"data":     f.workspaces[i : i+1],
		"has_more": i+1 < len(f.workspaces),
		"last_id":  f.workspaces[i].ID,
	})
}

func page[T any](w http.ResponseWriter, r *http.Request, items []T) {
	i, _ := strconv.Atoi(r.URL.Query().Get("page"))
	resp := map[string]any{"data": []T{}, "next_page": nil}
	if i < len(items) {
		resp["data"] = items[i : i+1]
	}
	if i+1 < len(items) {
		resp["next_page"] = strconv.Itoa(i + 1)
	}
	reply(w, resp)
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// fakeAnt puts an ant on ANT that prints token, or fails if it's empty.
func fakeAnt(t *testing.T, token string) {
	t.Helper()
	script := "#!/bin/sh\necho 'not logged in' >&2\nexit 1\n"
	if token != "" {
		script = "#!/bin/sh\n[ \"$*\" = 'auth print-credentials --profile sibot-setup --access-token' ] || exit 2\necho " + token + "\n"
	}
	path := filepath.Join(t.TempDir(), "ant")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANT", path)
}

const subjectsJSON = `{
  "anthropic_federation_subjects": {"value": {
    "bot":   {"email": "sibot-bot@my-sibot-project.iam.gserviceaccount.com", "sub": "111"},
    "admin": {"email": "sibot-admin@my-sibot-project.iam.gserviceaccount.com", "sub": "222"}
  }},
  "deploy_env": {"value": "PROJECT=my-sibot-project"}
}`

func runTool(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	t.Log(errOut.String())
	return out.String(), err
}

func setup(t *testing.T) *fakeAdmin {
	t.Helper()
	f := newFakeAdmin()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-should-not-matter")
	fakeAnt(t, "test-token")
	return f
}

const wantWIF = `ANTHROPIC_ORGANIZATION_ID=00000000-0000-0000-0000-000000000001
ANTHROPIC_SERVICE_ACCOUNT_ID=svac_1
ANTHROPIC_BOT_RULE_ID=fdrl_1
ANTHROPIC_ADMIN_RULE_ID=fdrl_2
`

func TestWIFFromScratchThenAgain(t *testing.T) {
	f := setup(t)
	args := []string{"anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots"}
	out, err := runTool(t, subjectsJSON, args...)
	if err != nil {
		t.Fatal(err)
	}
	if out != wantWIF {
		t.Errorf("first run printed\n%s", out)
	}
	if len(f.issuers) != 1 || f.issuers[0]["issuer_url"] != googleIssuer || f.issuers[0]["jwks"].(map[string]any)["type"] != "discovery" {
		t.Errorf("issuers: %v", f.issuers)
	}
	if len(f.accounts) != 1 || f.accounts[0]["name"] != "sibot-my-sibot-project" || f.accounts[0]["organization_role"] != "developer" {
		t.Errorf("accounts: %v", f.accounts)
	}
	if got := f.members["svac_1"]; len(got) != 1 || got[0] != "wrkspc_bots" {
		t.Errorf("memberships: %v", got)
	}
	want := `{"description":"sibot's admin service in the Google Cloud project my-sibot-project (made by make setup)","issuer_id":"fdis_1","match":{"audience":"https://api.anthropic.com","claims":{"email":"sibot-admin@my-sibot-project.iam.gserviceaccount.com","sub":"222"}},"name":"sibot-my-sibot-project-admin","oauth_scope":"workspace:developer","target":{"service_account_id":"svac_1","type":"service_account"},"workspace_id":"wrkspc_bots"}`
	if got, _ := json.Marshal(f.lastRuleReq); string(got) != want {
		t.Errorf("rule request\n%s\nwant\n%s", got, want)
	}

	posts := len(f.posts)
	out, err = runTool(t, subjectsJSON, append(args, "-service-account", "svac_1")...)
	if err != nil {
		t.Fatal(err)
	}
	if out != wantWIF {
		t.Errorf("second run printed\n%s", out)
	}
	if len(f.posts) != posts {
		t.Errorf("second run made %v", f.posts[posts:])
	}
}

func TestWIFReusesGoogleIssuerAndAccountByName(t *testing.T) {
	f := setup(t)
	f.issuers = []map[string]any{
		{"id": "fdis_gh", "name": "github", "issuer_url": "https://token.actions.githubusercontent.com"},
		{"id": "fdis_old", "name": "old", "issuer_url": googleIssuer, "archived_at": "2026-01-01T00:00:00Z"},
		{"id": "fdis_g", "name": "gcp", "issuer_url": googleIssuer + "/"},
	}
	f.accounts = []map[string]any{{"id": "svac_x", "name": "sibot-my-sibot-project"}}
	f.members["svac_x"] = []string{"wrkspc_bots"}
	out, err := runTool(t, subjectsJSON, "anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ANTHROPIC_SERVICE_ACCOUNT_ID=svac_x\n") {
		t.Errorf("printed\n%s", out)
	}
	if f.rules[0]["issuer_id"] != "fdis_g" {
		t.Errorf("rule issuer: %v", f.rules[0]["issuer_id"])
	}
	if strings.Join(f.posts, " ") != "/v1/organizations/federation_rules /v1/organizations/federation_rules" {
		t.Errorf("posts: %v", f.posts)
	}
}

func TestWIFRefusesAMismatchedRule(t *testing.T) {
	f := setup(t)
	if _, err := runTool(t, subjectsJSON, "anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots"); err != nil {
		t.Fatal(err)
	}
	// The project was made again: same names, new service account IDs.
	other := strings.ReplaceAll(subjectsJSON, `"111"`, `"333"`)
	_, err := runTool(t, other, "anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots")
	if err == nil || !strings.Contains(err.Error(), "sibot-my-sibot-project-bot (fdrl_1) exists with other settings") {
		t.Errorf("err = %v", err)
	}
	if len(f.rules) != 2 {
		t.Errorf("rules: %v", f.rules)
	}
}

func TestWIFRefusesAnArchivedRecordedAccount(t *testing.T) {
	f := setup(t)
	f.accounts = []map[string]any{{"id": "svac_x", "name": "sibot-my-sibot-project", "archived_at": "2026-01-01T00:00:00Z"}}
	_, err := runTool(t, subjectsJSON, "anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots", "-service-account", "svac_x")
	if err == nil || !strings.Contains(err.Error(), "archived") {
		t.Errorf("err = %v", err)
	}
}

func TestWIFNeedsSubjects(t *testing.T) {
	setup(t)
	for _, stdin := range []string{`{}`, `{"anthropic_federation_subjects": {"value": {"bot": {"email": "a", "sub": "1"}}}}`} {
		if _, err := runTool(t, stdin, "anthropic", "wif", "-project", "p", "-workspace", "w"); err == nil {
			t.Errorf("no error for %s", stdin)
		}
	}
	if _, err := runTool(t, subjectsJSON, "anthropic", "wif", "-project", "My_Project", "-workspace", "w"); err == nil {
		t.Error("no error for a project ID that can't name things")
	}
}

func TestOrgAndWorkspaces(t *testing.T) {
	setup(t)
	out, err := runTool(t, "", "anthropic", "org")
	if err != nil || out != "00000000-0000-0000-0000-000000000001\n" {
		t.Errorf("org: %q, %v", out, err)
	}
	out, err = runTool(t, "", "anthropic", "workspaces")
	if err != nil || out != "wrkspc_default Default\nwrkspc_bots Bots\n" {
		t.Errorf("workspaces: %q, %v", out, err)
	}
}

func TestSubjects(t *testing.T) {
	out, err := runTool(t, subjectsJSON, "subjects")
	want := "bot 111 sibot-bot@my-sibot-project.iam.gserviceaccount.com\nadmin 222 sibot-admin@my-sibot-project.iam.gserviceaccount.com\n"
	if err != nil || out != want {
		t.Errorf("subjects: %q, %v", out, err)
	}
}

func TestAdminAPIUnavailable(t *testing.T) {
	f := setup(t)
	f.forbidden = true
	for _, args := range [][]string{{"anthropic", "org"}, {"anthropic", "workspaces"}} {
		_, err := runTool(t, "", args...)
		var na unavailableError
		if !errors.As(err, &na) {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	_, err := runTool(t, subjectsJSON, "anthropic", "wif", "-project", "my-sibot-project", "-workspace", "wrkspc_bots")
	var na unavailableError
	if !errors.As(err, &na) {
		t.Errorf("wif: err = %v", err)
	}
	if len(f.posts) != 0 {
		t.Errorf("posts: %v", f.posts)
	}
}

func TestUnauthorized(t *testing.T) {
	setup(t)
	fakeAnt(t, "wrong-token")
	_, err := runTool(t, "", "anthropic", "org")
	var u unauthorizedError
	if !errors.As(err, &u) {
		t.Errorf("refused token: err = %v", err)
	}
	fakeAnt(t, "")
	_, err = runTool(t, "", "anthropic", "org")
	if !errors.As(err, &u) {
		t.Errorf("no login: err = %v", err)
	}
}
