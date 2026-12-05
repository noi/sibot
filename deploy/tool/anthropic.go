package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The Admin API's federation endpoints, as documented in
// https://platform.claude.com/docs/en/manage-claude/wif-admin-api. They take
// only an OAuth token with the org:admin scope, never an Admin API key.
const (
	defaultBaseURL = "https://api.anthropic.com"
	apiVersion     = "2026-10-21"
	googleIssuer   = "https://accounts.google.com"
	ruleAudience   = "https://api.anthropic.com"
	ruleScope      = "workspace:developer"
	memberRole     = "workspace_developer"
	defaultProfile = "sibot-setup"
)

// The services that get a rule each, matched by their service accounts.
var services = []string{"bot", "admin"}

var slug = regexp.MustCompile(`^[a-z0-9-]+$`)

// unauthorizedError means the caller should sign in (again) with
// ant auth login --scope org:admin.
type unauthorizedError struct{ msg string }

func (e unauthorizedError) Error() string { return e.msg }

// unavailableError means a signed-in org:admin token can't use the Admin
// API: an individual Console account (which must set up an organization
// first), or a user without the admin role. Signing in again won't help.
type unavailableError struct{ err error }

func (e unavailableError) Error() string {
	return "the Admin API isn't available to this sign-in (an individual account, or no admin role): " + e.err.Error()
}

func (e unavailableError) Unwrap() error { return e.err }

type apiError struct {
	status       int
	method, path string
	body         string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s: %d: %s", e.method, e.path, e.status, strings.TrimSpace(e.body))
}

// logf reports progress; a failed write to the terminal isn't worth stopping for.
func logf(w io.Writer, format string, a ...any) {
	_, _ = fmt.Fprintf(w, format, a...)
}

func isStatus(err error, status int) bool {
	var a *apiError
	return errors.As(err, &a) && a.status == status
}

type adminClient struct {
	base  string
	token string
	hc    *http.Client
}

func newAdminClient(ctx context.Context, profile string) (*adminClient, error) {
	token, err := accessToken(ctx, profile)
	if err != nil {
		return nil, err
	}
	base := os.Getenv("ANTHROPIC_BASE_URL")
	if base == "" {
		base = defaultBaseURL
	}
	return &adminClient{base: strings.TrimSuffix(base, "/"), token: token, hc: &http.Client{Timeout: 30 * time.Second}}, nil
}

// accessToken asks ant for the profile's access token, which it refreshes
// when it's near expiry. An API key in the environment would take ant's
// precedence over the profile, so it's left out.
func accessToken(ctx context.Context, profile string) (string, error) {
	ant := os.Getenv("ANT")
	if ant == "" {
		ant = "ant"
	}
	cmd := exec.CommandContext(ctx, ant, "auth", "print-credentials", "--profile", profile, "--access-token")
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") || strings.HasPrefix(kv, "ANTHROPIC_AUTH_TOKEN=")
	})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	token := strings.TrimSpace(string(out))
	if err != nil || token == "" {
		return "", unauthorizedError{fmt.Sprintf("no access token in the ant profile %s (%v: %s)", profile, err, strings.TrimSpace(stderr.String()))}
	}
	return token, nil
}

func (c *adminClient) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Anthropic-Version", apiVersion)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // read to the end below
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return unauthorizedError{fmt.Sprintf("%s %s: %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))}
	case resp.StatusCode >= 300:
		return &apiError{status: resp.StatusCode, method: method, path: path, body: string(data)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// listPages lists a collection paged by next_page, as the service account,
// issuer and rule lists are.
func listPages[T any](ctx context.Context, c *adminClient, path string, query url.Values) ([]T, error) {
	q := url.Values{"limit": {"100"}}
	for k, v := range query {
		q[k] = v
	}
	var all []T
	for range 1000 {
		var page struct {
			Data     []T     `json:"data"`
			NextPage *string `json:"next_page"`
		}
		if err := c.do(ctx, http.MethodGet, path, q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if page.NextPage == nil || *page.NextPage == "" {
			return all, nil
		}
		q.Set("page", *page.NextPage)
	}
	return nil, fmt.Errorf("GET %s: too many pages", path)
}

type workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listWorkspaces lists the live workspaces, the default one included; this
// list is paged by after_id.
func (c *adminClient) listWorkspaces(ctx context.Context) ([]workspace, error) {
	q := url.Values{"limit": {"100"}, "include_default": {"true"}}
	var all []workspace
	for range 1000 {
		var page struct {
			Data    []workspace `json:"data"`
			HasMore bool        `json:"has_more"`
			LastID  string      `json:"last_id"`
		}
		if err := c.do(ctx, http.MethodGet, "/v1/organizations/workspaces", q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || page.LastID == "" {
			return all, nil
		}
		q.Set("after_id", page.LastID)
	}
	return nil, errors.New("GET /v1/organizations/workspaces: too many pages")
}

// organizationID is the first call each command makes, so it is where an
// organization that can't use the Admin API shows: an individual account
// gets 403 here (and 404 from the federation endpoints).
func (c *adminClient) organizationID(ctx context.Context) (string, error) {
	var org struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/organizations/me", nil, nil, &org); err != nil {
		if isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) {
			return "", unavailableError{err}
		}
		return "", err
	}
	if org.ID == "" {
		return "", errors.New("GET /v1/organizations/me: no id")
	}
	return org.ID, nil
}

type issuer struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	IssuerURL  string  `json:"issuer_url"`
	ArchivedAt *string `json:"archived_at"`
}

// ensureIssuer returns the organization's Google issuer, made if there is
// none. One issuer serves every Google workload; rules tell them apart.
func (c *adminClient) ensureIssuer(ctx context.Context, log io.Writer) (string, error) {
	issuers, err := listPages[issuer](ctx, c, "/v1/organizations/federation_issuers", nil)
	if err != nil {
		return "", err
	}
	for _, is := range issuers {
		if is.ArchivedAt == nil && strings.TrimSuffix(is.IssuerURL, "/") == googleIssuer {
			logf(log, "Anthropic: reusing the Google issuer %s (%s)\n", is.Name, is.ID)
			return is.ID, nil
		}
	}
	var made issuer
	err = c.do(ctx, http.MethodPost, "/v1/organizations/federation_issuers", nil, map[string]any{
		"name":       "google",
		"issuer_url": googleIssuer,
		"jwks":       map[string]string{"type": "discovery"},
	}, &made)
	if isStatus(err, http.StatusConflict) {
		return "", fmt.Errorf("an issuer named google exists but isn't %s; make the Google issuer under another name and run setup again: %w", googleIssuer, err)
	}
	if err != nil {
		return "", err
	}
	logf(log, "Anthropic: made the Google issuer %s\n", made.ID)
	return made.ID, nil
}

type serviceAccount struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	ArchivedAt *string `json:"archived_at"`
}

// ensureServiceAccount returns the recorded service account, or the one
// with this name, or a new one.
func (c *adminClient) ensureServiceAccount(ctx context.Context, recorded, name, project string, log io.Writer) (string, error) {
	if recorded != "" {
		var sa serviceAccount
		if err := c.do(ctx, http.MethodGet, "/v1/organizations/service_accounts/"+url.PathEscape(recorded), nil, nil, &sa); err != nil {
			return "", err
		}
		if sa.ArchivedAt != nil {
			return "", fmt.Errorf("the service account %s recorded by an earlier run is archived; remove ANTHROPIC_SERVICE_ACCOUNT_ID from deploy/setup.env to make a new one", recorded)
		}
		logf(log, "Anthropic: reusing the service account %s (%s)\n", sa.Name, sa.ID)
		return sa.ID, nil
	}
	accounts, err := listPages[serviceAccount](ctx, c, "/v1/organizations/service_accounts", nil)
	if err != nil {
		return "", err
	}
	for _, sa := range accounts {
		if sa.ArchivedAt == nil && sa.Name == name {
			logf(log, "Anthropic: reusing the service account %s (%s)\n", sa.Name, sa.ID)
			return sa.ID, nil
		}
	}
	var made serviceAccount
	if err := c.do(ctx, http.MethodPost, "/v1/organizations/service_accounts", nil, map[string]any{
		"name":              name,
		"organization_role": "developer",
		"description":       "sibot's Cloud Run services in the Google Cloud project " + project + " (made by make setup)",
	}, &made); err != nil {
		return "", err
	}
	logf(log, "Anthropic: made the service account %s (%s)\n", name, made.ID)
	return made.ID, nil
}

// ensureMembership makes the service account a member of the workspace,
// which federated tokens need to act in it. Rule creation doesn't check it.
func (c *adminClient) ensureMembership(ctx context.Context, account, ws string, log io.Writer) error {
	path := "/v1/organizations/service_accounts/" + url.PathEscape(account) + "/workspaces"
	members, err := listPages[struct {
		WorkspaceID string `json:"workspace_id"`
	}](ctx, c, path, nil)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.WorkspaceID == ws {
			return nil
		}
	}
	err = c.do(ctx, http.MethodPost, path, nil, map[string]string{"workspace_id": ws, "workspace_role": memberRole}, nil)
	if err != nil && !isStatus(err, http.StatusConflict) {
		return err
	}
	logf(log, "Anthropic: added the service account to %s as %s\n", ws, memberRole)
	return nil
}

type rule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IssuerID string `json:"issuer_id"`
	Match    struct {
		Audience      string            `json:"audience"`
		Claims        map[string]string `json:"claims"`
		Condition     string            `json:"condition"`
		SubjectPrefix string            `json:"subject_prefix"`
	} `json:"match"`
	Target struct {
		Type             string `json:"type"`
		ServiceAccountID string `json:"service_account_id"`
	} `json:"target"`
	OAuthScope   string   `json:"oauth_scope"`
	WorkspaceID  string   `json:"workspace_id"`
	WorkspaceIDs []string `json:"workspace_ids"`
	ArchivedAt   *string  `json:"archived_at"`
}

type subject struct {
	Email string `json:"email"`
	Sub   string `json:"sub"`
}

type ruleSpec struct {
	name, issuer, account, workspace, description string
	subject                                       subject
}

// mismatch says how an existing rule differs from the spec, or "".
func (r rule) mismatch(s ruleSpec) string {
	var diffs []string
	if r.IssuerID != s.issuer {
		diffs = append(diffs, "issuer "+r.IssuerID)
	}
	if r.Match.Audience != ruleAudience {
		diffs = append(diffs, "audience "+r.Match.Audience)
	}
	if r.Match.SubjectPrefix != "" || r.Match.Condition != "" {
		diffs = append(diffs, "a subject prefix or condition")
	}
	if len(r.Match.Claims) != 2 || r.Match.Claims["sub"] != s.subject.Sub || r.Match.Claims["email"] != s.subject.Email {
		diffs = append(diffs, fmt.Sprintf("claims %v", r.Match.Claims))
	}
	if r.Target.Type != "service_account" || r.Target.ServiceAccountID != s.account {
		diffs = append(diffs, "target "+r.Target.ServiceAccountID)
	}
	if r.OAuthScope != ruleScope {
		diffs = append(diffs, "scope "+r.OAuthScope)
	}
	if r.WorkspaceID != s.workspace && !slices.Contains(r.WorkspaceIDs, s.workspace) {
		diffs = append(diffs, "not enabled for "+s.workspace)
	}
	return strings.Join(diffs, ", ")
}

// ensureRule returns the rule with the spec's name, made if missing. A rule
// of that name that matches anything else is an error, never changed here.
func (c *adminClient) ensureRule(ctx context.Context, existing []rule, s ruleSpec, log io.Writer) (string, error) {
	for _, r := range existing {
		if r.ArchivedAt != nil || r.Name != s.name {
			continue
		}
		if m := r.mismatch(s); m != "" {
			return "", fmt.Errorf("the federation rule %s (%s) exists with other settings (%s); archive it (ant organization:federation:rules archive --federation-rule-id %s) and run setup again", r.Name, r.ID, m, r.ID)
		}
		logf(log, "Anthropic: reusing the federation rule %s (%s)\n", r.Name, r.ID)
		return r.ID, nil
	}
	var made rule
	if err := c.do(ctx, http.MethodPost, "/v1/organizations/federation_rules", nil, map[string]any{
		"name":        s.name,
		"description": s.description,
		"issuer_id":   s.issuer,
		"match": map[string]any{
			"audience": ruleAudience,
			"claims":   map[string]string{"sub": s.subject.Sub, "email": s.subject.Email},
		},
		"target":       map[string]string{"type": "service_account", "service_account_id": s.account},
		"workspace_id": s.workspace,
		"oauth_scope":  ruleScope,
	}, &made); err != nil {
		return "", err
	}
	logf(log, "Anthropic: made the federation rule %s (%s)\n", s.name, made.ID)
	return made.ID, nil
}

// readSubjects reads anthropic_federation_subjects from tofu output -json.
func readSubjects(r io.Reader) (map[string]subject, error) {
	var outputs struct {
		Subjects *struct {
			Value map[string]subject `json:"value"`
		} `json:"anthropic_federation_subjects"`
	}
	if err := json.NewDecoder(r).Decode(&outputs); err != nil {
		return nil, fmt.Errorf("reading tofu output -json: %w", err)
	}
	if outputs.Subjects == nil {
		return nil, errors.New("tofu output has no anthropic_federation_subjects; has the base been applied?")
	}
	for _, svc := range services {
		s := outputs.Subjects.Value[svc]
		if s.Sub == "" || s.Email == "" {
			return nil, fmt.Errorf("anthropic_federation_subjects has no sub and email for %s", svc)
		}
	}
	return outputs.Subjects.Value, nil
}

func runAnthropic(ctx context.Context, args []string, stdin io.Reader, stdout, log io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: tool anthropic org|workspaces|wif [flags]")
	}
	fs := flag.NewFlagSet("anthropic "+args[0], flag.ContinueOnError)
	profile := fs.String("profile", defaultProfile, "the ant profile signed in with the org:admin scope")
	project := fs.String("project", "", "wif: the Google Cloud project ID, which names what is made")
	ws := fs.String("workspace", "", "wif: the workspace the rules and the service account are for")
	recorded := fs.String("service-account", "", "wif: the service account an earlier run made")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "org", "workspaces", "wif":
	default:
		return fmt.Errorf("unknown anthropic command %q", args[0])
	}
	var subjects map[string]subject
	if args[0] == "wif" {
		if !slug.MatchString(*project) || *ws == "" {
			return errors.New("wif needs -project (lowercase letters, digits and hyphens) and -workspace")
		}
		var err error
		if subjects, err = readSubjects(stdin); err != nil {
			return err
		}
	}

	c, err := newAdminClient(ctx, *profile)
	if err != nil {
		return err
	}
	switch args[0] {
	case "org":
		id, err := c.organizationID(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, id)
		return err
	case "workspaces":
		if _, err := c.organizationID(ctx); err != nil {
			return err
		}
		list, err := c.listWorkspaces(ctx)
		if err != nil {
			return err
		}
		for _, w := range list {
			if _, err := fmt.Fprintf(stdout, "%s %s\n", w.ID, w.Name); err != nil {
				return err
			}
		}
		return nil
	}

	org, err := c.organizationID(ctx)
	if err != nil {
		return err
	}
	issuerID, err := c.ensureIssuer(ctx, log)
	if err != nil {
		return err
	}
	account, err := c.ensureServiceAccount(ctx, *recorded, "sibot-"+*project, *project, log)
	if err != nil {
		return err
	}
	if err := c.ensureMembership(ctx, account, *ws, log); err != nil {
		return err
	}
	existing, err := listPages[rule](ctx, c, "/v1/organizations/federation_rules", nil)
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, svc := range services {
		id, err := c.ensureRule(ctx, existing, ruleSpec{
			name:        "sibot-" + *project + "-" + svc,
			issuer:      issuerID,
			account:     account,
			workspace:   *ws,
			subject:     subjects[svc],
			description: "sibot's " + svc + " service in the Google Cloud project " + *project + " (made by make setup)",
		}, log)
		if err != nil {
			return err
		}
		ids[svc] = id
	}
	_, err = fmt.Fprintf(stdout, "ANTHROPIC_ORGANIZATION_ID=%s\nANTHROPIC_SERVICE_ACCOUNT_ID=%s\nANTHROPIC_BOT_RULE_ID=%s\nANTHROPIC_ADMIN_RULE_ID=%s\n",
		org, account, ids["bot"], ids["admin"])
	return err
}
