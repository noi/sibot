package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/noi/sibot/internal/client/repo"
	"github.com/noi/sibot/internal/client/repo/github"
	"github.com/noi/sibot/internal/repos"
	"github.com/noi/sibot/internal/store"
)

type installationJSON struct {
	ID           int64           `json:"id"`
	Account      string          `json:"account"`
	AccountType  string          `json:"accountType"`
	Contents     repo.Permission `json:"contents"`
	Repositories []string        `json:"repositories"`
}

type githubAppJSON struct {
	AppID         int64              `json:"appId"`
	Slug          string             `json:"slug"`
	PrivateKeySet bool               `json:"privateKeySet"`
	KeyUpdatedAt  time.Time          `json:"keyUpdatedAt"`
	Installations []installationJSON `json:"installations"`
	Error         string             `json:"error,omitempty"`
}

func appView(a repos.App) githubAppJSON {
	v := githubAppJSON{AppID: a.AppID, Slug: a.Slug, PrivateKeySet: true, KeyUpdatedAt: a.KeyUpdatedAt,
		Installations: []installationJSON{}, Error: a.Error}
	for _, in := range a.Installations {
		rs := in.Repositories
		if rs == nil {
			rs = []string{}
		}
		v.Installations = append(v.Installations, installationJSON{ID: in.ID, Account: in.Account, AccountType: in.AccountType, Contents: in.Contents, Repositories: rs})
	}
	return v
}

func appID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("app"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: App ID %q", errBadRequest, r.PathValue("app"))
	}
	return id, nil
}

func (s *Server) githubRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/github/apps", s.listGitHubApps)
	m.HandleFunc("POST /api/github/apps", s.addGitHubApp)
	m.HandleFunc("GET /api/github/apps/{app}", s.getGitHubApp)
	m.HandleFunc("PUT /api/github/apps/{app}/key", s.replaceGitHubAppKey)
	m.HandleFunc("DELETE /api/github/apps/{app}", s.removeGitHubApp)
	m.HandleFunc("PUT /api/bots/{id}/repositories", s.setRepositories)
}

func (s *Server) listGitHubApps(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	apps, err := s.cfg.Repos.Apps(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]githubAppJSON, 0, len(apps))
	for _, a := range apps {
		out = append(out, appView(a))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getGitHubApp(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	id, err := appID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.cfg.Repos.App(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, appView(a))
}

type appKeyJSON struct {
	AppID      int64  `json:"appId"`
	PrivateKey string `json:"privateKey"`
}

func (s *Server) saveApp(w http.ResponseWriter, r *http.Request, id int64, key string, status int) {
	if err := github.ParseKey([]byte(key)); err != nil {
		s.fail(w, r, fmt.Errorf("%w: %w", errBadRequest, err))
		return
	}
	a, err := s.cfg.Repos.AddApp(r.Context(), id, []byte(key))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, appView(a))
}

func (s *Server) addGitHubApp(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditGitHubApps) {
		return
	}
	var in appKeyJSON
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.cfg.Store.GetGitHubApp(r.Context(), in.AppID); err == nil {
		s.fail(w, r, fmt.Errorf("%w: App %d is already registered; replace its key instead", errBadRequest, in.AppID))
		return
	}
	s.saveApp(w, r, in.AppID, in.PrivateKey, http.StatusCreated)
}

// replaceGitHubAppKey takes a new key for a registered App. Tokens already
// handed to sessions stay valid until they expire.
func (s *Server) replaceGitHubAppKey(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditGitHubApps) {
		return
	}
	id, err := appID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		PrivateKey string `json:"privateKey"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.cfg.Store.GetGitHubApp(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.saveApp(w, r, id, in.PrivateKey, http.StatusOK)
}

func (s *Server) removeGitHubApp(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditGitHubApps) {
		return
	}
	id, err := appID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Repos.RemoveApp(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type repositoryJSON struct {
	ID             string          `json:"id"`
	FullName       string          `json:"fullName"`
	InstallationID int64           `json:"installationId"`
	Permission     repo.Permission `json:"permission"`
	Checkout       *checkoutJSON   `json:"checkout"`
	MountPath      string          `json:"mountPath"`
}

type checkoutJSON struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	SHA  string `json:"sha,omitempty"`
}

func repositoryView(r store.Repository) repositoryJSON {
	v := repositoryJSON{ID: r.ID, FullName: r.FullName, InstallationID: r.InstallationID, Permission: repo.Permission(r.Permission), MountPath: r.MountPath}
	switch {
	case r.Branch != "":
		v.Checkout = &checkoutJSON{Type: "branch", Name: r.Branch}
	case r.Commit != "":
		v.Checkout = &checkoutJSON{Type: "commit", SHA: r.Commit}
	}
	return v
}

type repositoriesJSON struct {
	// GitHubAppID is null with no repositories.
	GitHubAppID  *int64           `json:"githubAppId"`
	Repositories []repositoryJSON `json:"repositories"`
}

func (s *Server) setRepositories(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditRepositories) {
		return
	}
	var in repositoriesJSON
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	var app int64
	if in.GitHubAppID != nil {
		app = *in.GitHubAppID
	}
	rs := make([]store.Repository, 0, len(in.Repositories))
	for _, x := range in.Repositories {
		sr := store.Repository{ID: x.ID, FullName: x.FullName, InstallationID: x.InstallationID, Permission: string(x.Permission), MountPath: x.MountPath}
		if x.Checkout != nil {
			switch x.Checkout.Type {
			case "branch":
				sr.Branch = x.Checkout.Name
			case "commit":
				sr.Commit = x.Checkout.SHA
			default:
				s.fail(w, r, fmt.Errorf("%w: %s: checkout type %q", errBadRequest, x.FullName, x.Checkout.Type))
				return
			}
		}
		rs = append(rs, sr)
	}
	if err := s.cfg.Repos.SetRepositories(r.Context(), r.PathValue("id"), app, rs); err != nil {
		s.fail(w, r, err)
		return
	}
	// New sessions pick the repositories up; nothing to reload.
	s.respondBot(w, r, r.PathValue("id"))
}
