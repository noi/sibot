package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/store"
)

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/defaults", s.getDefaults)
	m.HandleFunc("POST /api/slack/verify", s.verifySlack)

	m.HandleFunc("GET /api/bots", s.listBots)
	m.HandleFunc("GET /api/status", s.listStatus)
	m.HandleFunc("POST /api/bots", s.createBot)
	m.HandleFunc("GET /api/bots/{id}", s.getBot)
	m.HandleFunc("PATCH /api/bots/{id}", s.updateBot)
	m.HandleFunc("DELETE /api/bots/{id}", s.deleteBot)
	m.HandleFunc("POST /api/bots/{id}/start", s.startBot)
	m.HandleFunc("POST /api/bots/{id}/stop", s.stopBot)
	m.HandleFunc("POST /api/bots/{id}/repair", s.repairBot)
	m.HandleFunc("PUT /api/bots/{id}/slack", s.setSlackTokens)
	m.HandleFunc("POST /api/bots/{id}/slack/test", s.testSlackTokens)
	m.HandleFunc("GET /api/bots/{id}/slack/channels", s.listSlackChannels)
	m.HandleFunc("GET /api/bots/{id}/slack/users", s.listSlackUsers)
	m.HandleFunc("PUT /api/bots/{id}/channels", s.setChannels)
	m.HandleFunc("PUT /api/bots/{id}/users", s.setUsers)
	m.HandleFunc("POST /api/bots/{id}/agent/versions", s.saveAgentVersion)
	m.HandleFunc("PUT /api/bots/{id}/agent/pin", s.pinAgentVersion)
	m.HandleFunc("PUT /api/bots/{id}/environment/networking", s.setNetworking)
	m.HandleFunc("PUT /api/bots/{id}/memory", s.setMemory)
	m.HandleFunc("GET /api/bots/{id}/gcp", s.getGCP)
	m.HandleFunc("PUT /api/bots/{id}/gcp", s.setGCP)
	m.HandleFunc("POST /api/bots/{id}/gcp/check", s.checkGCP)

	m.HandleFunc("GET /api/threads", s.listThreads)
	m.HandleFunc("POST /api/threads/{session}/archive", s.archiveThread)

	m.HandleFunc("GET /api/settings", s.getSettings)
	m.HandleFunc("PUT /api/settings", s.setSettings)

	if s.cfg.Repos != nil {
		s.githubRoutes()
	}

	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, errorBody{"no such API endpoint"})
	})
	// Method-less, as "/api/" is: a "GET /" pattern would conflict with it.
	ui := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "This sibot was built without the admin UI. Build it with `npm ci && npm run build` in web/, then build sibot again. The API is at /api/.\n")
	}))
	if s.cfg.UI != nil {
		ui = http.FileServerFS(s.cfg.UI)
	}
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ui.ServeHTTP(w, r)
	})
}

type slackSetupJSON struct {
	Transport SlackTransport `json:"transport"`
	EventsURL string         `json:"eventsUrl"`
}

type defaultsJSON struct {
	Slack      slackSetupJSON `json:"slack"`
	Model      string         `json:"model"`
	Tools      []string       `json:"tools"`
	KnownTools []string       `json:"knownTools"`
	Languages  []string       `json:"languages"`
	// Prompts and FixedPrompts are by language.
	Prompts      map[string]string `json:"prompts"`
	FixedPrompts map[string]string `json:"fixedPrompts"`
	FixedVersion int               `json:"fixedVersion"`
}

func (s *Server) getDefaults(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	nb, err := s.cfg.Manage.Defaults(r.Context(), manage.DefaultLanguage)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := defaultsJSON{
		Slack: slackSetupJSON{Transport: s.cfg.Slack.Transport, EventsURL: s.cfg.Slack.EventsURL},
		Model: nb.Model, Tools: nb.Tools, KnownTools: manage.KnownTools, Languages: manage.Languages,
		Prompts: map[string]string{}, FixedPrompts: map[string]string{}, FixedVersion: manage.FixedVersion,
	}
	for _, l := range manage.Languages {
		out.Prompts[l] = manage.DefaultPrompt(l)
		out.FixedPrompts[l] = manage.FixedPart(manage.FixedVersion, l)
	}
	writeJSON(w, http.StatusOK, out)
}

// tokensJSON are a bot's Slack credentials. Which are required depends on
// the transport: the app-level token for Socket Mode, the signing secret
// for the Events API. The other may be sent too, and is kept.
type tokensJSON struct {
	BotToken      string `json:"botToken"`
	AppToken      string `json:"appToken"`
	SigningSecret string `json:"signingSecret"`
}

func (t tokensJSON) store() store.SlackTokens {
	return store.SlackTokens{BotToken: t.BotToken, AppToken: t.AppToken, SigningSecret: t.SigningSecret}
}

// verify checks the credentials with Slack, as far as it can. Its error is
// the client's to fix, so it is a bad request.
func (s *Server) verify(ctx context.Context, t tokensJSON) (chat.Identity, error) {
	if s.cfg.Slack.Transport == HTTPEvents && t.SigningSecret == "" {
		return chat.Identity{}, fmt.Errorf("%w: the signing secret is required: sibot takes Slack's events over HTTP", errBadRequest)
	}
	if s.cfg.Slack.Transport == SocketMode && t.AppToken == "" {
		return chat.Identity{}, fmt.Errorf("%w: the app-level token is required: sibot takes Slack's events over Socket Mode", errBadRequest)
	}
	c, err := s.cfg.NewChat(t.store())
	if err != nil {
		return chat.Identity{}, fmt.Errorf("%w: %w", errBadRequest, err)
	}
	id, err := c.Verify(ctx)
	if err != nil {
		return chat.Identity{}, fmt.Errorf("%w: %w", errBadRequest, err)
	}
	return id, nil
}

// appTaken reports the other bot using the Slack app, if any.
func (s *Server) appTaken(ctx context.Context, appID, except string) (string, error) {
	bots, err := s.cfg.Store.ListBots(ctx)
	if err != nil {
		return "", err
	}
	for _, b := range bots {
		if b.ID == except {
			continue
		}
		app, err := s.cfg.Store.GetSlackApp(ctx, b.ID)
		if err == nil && app.AppID == appID {
			return b.Name, nil
		}
	}
	return "", nil
}

func identityView(id chat.Identity) authJSON {
	return authJSON{OK: true, Team: workspaceJSON{TeamID: id.TeamID, Name: id.TeamName, Domain: id.TeamDomain},
		BotUserID: id.BotUserID, BotUserName: id.BotUserName, AppID: id.AppID}
}

func slackApp(id chat.Identity) store.SlackApp {
	return store.SlackApp{TeamID: id.TeamID, TeamName: id.TeamName, TeamDomain: id.TeamDomain,
		BotUserID: id.BotUserID, BotUserName: id.BotUserName, AppID: id.AppID}
}

func (s *Server) verifySlack(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionSetTokens) {
		return
	}
	var t tokensJSON
	if err := decode(r, &t); err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := s.verify(r.Context(), t)
	if err != nil {
		writeJSON(w, http.StatusOK, authJSON{OK: false, Error: err.Error()})
		return
	}
	v := identityView(id)
	if other, err := s.appTaken(r.Context(), id.AppID, ""); err != nil {
		s.fail(w, r, err)
		return
	} else if other != "" {
		v.OK, v.Error = false, fmt.Sprintf("bot %q already uses this Slack app; each bot needs its own app", other)
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) listBots(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	bots, err := s.cfg.Store.ListBots(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]botJSON, 0, len(bots))
	statuses := s.statuses(r.Context())
	for _, b := range bots {
		out = append(out, s.botViewWith(r.Context(), b, statuses))
	}
	writeJSON(w, http.StatusOK, out)
}

type statusJSON struct {
	ID            string `json:"id"`
	Enabled       bool   `json:"enabled"`
	Status        string `json:"status"`
	StatusMessage string `json:"statusMessage,omitempty"`
}

// listStatus is the cheap poll: what the fleet last saved about each bot,
// with no call to the Claude API (GET /api/bots makes several per bot).
func (s *Server) listStatus(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	bots, err := s.cfg.Store.ListBots(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]statusJSON, 0, len(bots))
	statuses := s.statuses(r.Context())
	for _, b := range bots {
		state, msg := s.botStatus(b, statuses)
		out = append(out, statusJSON{ID: b.ID, Enabled: b.Enabled, Status: string(state), StatusMessage: msg})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) bot(w http.ResponseWriter, r *http.Request) (store.Bot, bool) {
	b, err := s.cfg.Store.GetBot(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return store.Bot{}, false
	}
	return b, true
}

func (s *Server) getBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.botView(r.Context(), b))
}

type newBotJSON struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Model       string   `json:"model"`
	Tools       []string `json:"tools"`
	Prompt      string   `json:"prompt"`
	// Language is the prompts' language; empty is English.
	Language string        `json:"language"`
	Channels []channelJSON `json:"channels"`
	// Empty scopes start the bot in listed channels only, for all users.
	ChannelScope store.Scope `json:"channelScope"`
	UserScope    store.Scope `json:"userScope"`
	Slack        tokensJSON  `json:"slack"`
}

// createBot checks the tokens before making anything, so a bad token
// doesn't leave a bot and its Claude resources behind.
func (s *Server) createBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionCreateBot) {
		return
	}
	var nb newBotJSON
	if err := decode(r, &nb); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	id, err := s.verify(ctx, nb.Slack)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if other, err := s.appTaken(ctx, id.AppID, ""); err != nil {
		s.fail(w, r, err)
		return
	} else if other != "" {
		s.fail(w, r, fmt.Errorf("bot %q: %w", other, store.ErrSlackAppTaken))
		return
	}
	chs, err := channels(nb.Channels)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	chScope, err := scopeOr(nb.ChannelScope, store.ScopeListed)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	userScope, err := scopeOr(nb.UserScope, store.ScopeAll)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, err := s.cfg.Manage.Create(ctx, manage.NewBot{
		Name: nb.Name, Description: nb.Description, Model: nb.Model, Tools: nb.Tools, Prompt: nb.Prompt, Language: nb.Language,
	})
	if err != nil && b.ID == "" {
		s.fail(w, r, err)
		return
	}
	// A bot whose resources failed partway is saved; finish setting it up so
	// a retry (repair) is all that's left.
	if serr := s.cfg.Store.SaveSlack(ctx, b.ID, slackApp(id), nb.Slack.store()); serr != nil {
		s.fail(w, r, serr)
		return
	}
	if serr := s.cfg.Store.SetChannels(ctx, b.ID, chScope, chs); serr != nil {
		s.fail(w, r, serr)
		return
	}
	if serr := s.cfg.Store.SetUsers(ctx, b.ID, userScope, nil); serr != nil {
		s.fail(w, r, serr)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, err = s.cfg.Store.GetBot(ctx, b.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.botView(ctx, b))
}

func scopeOr(s, def store.Scope) (store.Scope, error) {
	switch s {
	case "":
		return def, nil
	case store.ScopeAll, store.ScopeListed:
		return s, nil
	}
	return "", fmt.Errorf("%w: scope %q (all or listed)", errBadRequest, s)
}

func channels(in []channelJSON) ([]store.Channel, error) {
	out := make([]store.Channel, 0, len(in))
	for _, c := range in {
		if !validSlackID(c.ID, "CG") {
			return nil, fmt.Errorf("%w: %q is not a channel ID", errBadRequest, c.ID)
		}
		out = append(out, store.Channel{ID: c.ID, Name: c.Name})
	}
	return out, nil
}

// validSlackID checks the shape of a Slack ID: an uppercase letter from
// prefixes, then uppercase letters and digits.
func validSlackID(id, prefixes string) bool {
	if len(id) < 3 || len(id) > 32 {
		return false
	}
	ok := false
	for _, p := range prefixes {
		ok = ok || rune(id[0]) == p
	}
	for _, c := range id[1:] {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return ok
}

type botPatchJSON struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	// ThreadIdleArchive: a duration, or "" to inherit the global default.
	ThreadIdleArchive *string `json:"threadIdleArchive"`
}

func (s *Server) updateBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditBot) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	var p botPatchJSON
	if err := decode(r, &p); err != nil {
		s.fail(w, r, err)
		return
	}
	if p.Name != nil {
		b.Name = *p.Name
	}
	if p.Description != nil {
		b.Description = *p.Description
	}
	if p.ThreadIdleArchive != nil {
		b.ThreadIdleArchive = 0
		if *p.ThreadIdleArchive != "" {
			d, err := parseDuration(*p.ThreadIdleArchive)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			b.ThreadIdleArchive = d
		}
	}
	if err := s.cfg.Manage.Rename(r.Context(), b); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, b.ID)
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request) {
	deleteMemory := r.URL.Query().Get("deleteMemory") == "true"
	if !s.authorize(w, r, ActionDeleteBot) {
		return
	}
	if deleteMemory && !s.authorize(w, r, ActionDeleteMemory) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	if b.Enabled {
		b.Enabled = false
		if err := s.cfg.Store.UpdateBot(r.Context(), b); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.waitStopped(r.Context(), b.ID)
	if err := s.cfg.Manage.Delete(r.Context(), b.ID, deleteMemory); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) startBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRunBot) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	if b.AgentID == "" || b.EnvironmentID == "" || b.MemoryStoreID == "" {
		s.fail(w, r, manage.ErrIncomplete)
		return
	}
	if _, err := s.cfg.Store.GetSlackApp(r.Context(), b.ID); err != nil {
		s.fail(w, r, fmt.Errorf("%w: save the Slack tokens first", errBadRequest))
		return
	}
	// The fleet starts it when it sees the change.
	b.Enabled = true
	if err := s.cfg.Store.UpdateBot(r.Context(), b); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, b.ID)
}

func (s *Server) stopBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRunBot) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	b.Enabled = false
	if err := s.cfg.Store.UpdateBot(r.Context(), b); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, b.ID)
}

func (s *Server) respondBot(w http.ResponseWriter, r *http.Request, id string) {
	b, err := s.cfg.Store.GetBot(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.botView(r.Context(), b))
}

func (s *Server) repairBot(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditBot) {
		return
	}
	if _, err := s.cfg.Manage.EnsureResources(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

func (s *Server) setSlackTokens(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionSetTokens) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	var t tokensJSON
	if err := decode(r, &t); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	// An app-level token or signing secret left empty keeps the saved one,
	// so switching transports needs only the new one.
	if t.AppToken == "" || t.SigningSecret == "" {
		if old, err := s.cfg.Store.GetSlackTokens(ctx, b.ID); err == nil {
			t.AppToken = cmp.Or(t.AppToken, old.AppToken)
			t.SigningSecret = cmp.Or(t.SigningSecret, old.SigningSecret)
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	}
	id, err := s.verify(ctx, t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Store.SaveSlack(ctx, b.ID, slackApp(id), t.store()); err != nil {
		s.fail(w, r, err)
		return
	}
	// The fleet reconnects a running bot with the new tokens when it sees
	// them.
	s.dir.forget(b.ID)
	s.respondBot(w, r, b.ID)
}

func (s *Server) testSlackTokens(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	b, ok := s.bot(w, r)
	if !ok {
		return
	}
	tok, err := s.cfg.Store.GetSlackTokens(r.Context(), b.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := s.verify(r.Context(), tokensJSON{BotToken: tok.BotToken, AppToken: tok.AppToken, SigningSecret: tok.SigningSecret})
	if err != nil {
		writeJSON(w, http.StatusOK, authJSON{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, identityView(id))
}

func (s *Server) setChannels(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditBot) {
		return
	}
	var in struct {
		Scope    store.Scope   `json:"scope"`
		Channels []channelJSON `json:"channels"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	scope, err := scopeOr(in.Scope, "")
	if err == nil && scope == "" {
		err = fmt.Errorf("%w: no scope", errBadRequest)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	chs, err := channels(in.Channels)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Store.SetChannels(r.Context(), r.PathValue("id"), scope, chs); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

func (s *Server) setUsers(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditBot) {
		return
	}
	var in struct {
		Scope store.Scope `json:"scope"`
		Users []userJSON  `json:"users"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	scope, err := scopeOr(in.Scope, "")
	if err == nil && scope == "" {
		err = fmt.Errorf("%w: no scope", errBadRequest)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	users := make([]store.User, 0, len(in.Users))
	for _, u := range in.Users {
		if !validSlackID(u.ID, "UW") {
			s.fail(w, r, fmt.Errorf("%w: %q is not a user ID", errBadRequest, u.ID))
			return
		}
		users = append(users, store.User{ID: u.ID, Name: u.Name})
	}
	if err := s.cfg.Store.SetUsers(r.Context(), r.PathValue("id"), scope, users); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

type agentEditJSON struct {
	Model   string   `json:"model"`
	Tools   []string `json:"tools"`
	Prompt  string   `json:"prompt"`
	Summary string   `json:"summary"`
	// BaseVersion is the version the edit started from.
	BaseVersion int `json:"baseVersion"`
	// Language changes the bot's prompt language; empty keeps it.
	Language string `json:"language"`
}

func (s *Server) saveAgentVersion(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditAgent) {
		return
	}
	var e agentEditJSON
	if err := decode(r, &e); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.cfg.Manage.SaveAgent(r.Context(), r.PathValue("id"),
		manage.AgentEdit{Model: e.Model, Tools: e.Tools, Prompt: e.Prompt, Summary: e.Summary, Language: e.Language}, e.BaseVersion)
	if errors.Is(err, agent.ErrConflict) {
		writeJSON(w, http.StatusConflict, errorBody{fmt.Sprintf("the agent changed after version %d (someone saved, here or in the Console): reload and edit the newest version", e.BaseVersion)})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"version": v})
}

type pinJSON struct {
	// Version is null to follow the latest.
	Version *int `json:"version"`
}

func (s *Server) pinAgentVersion(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditAgent) {
		return
	}
	var p pinJSON
	if err := decode(r, &p); err != nil {
		s.fail(w, r, err)
		return
	}
	v := 0
	if p.Version != nil {
		if *p.Version < 1 {
			s.fail(w, r, fmt.Errorf("%w: version %d", errBadRequest, *p.Version))
			return
		}
		v = *p.Version
	}
	if err := s.cfg.Manage.Pin(r.Context(), r.PathValue("id"), v); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

func (s *Server) setNetworking(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionSetNetworking) {
		return
	}
	var n networkingJSON
	if err := decode(r, &n); err != nil {
		s.fail(w, r, err)
		return
	}
	err := s.cfg.Manage.SetNetworking(r.Context(), r.PathValue("id"), agent.Networking{
		Type: n.Type, AllowedHosts: n.AllowedHosts, AllowPackageManagers: n.AllowPackageManagers, AllowMCPServers: n.AllowMCPServers,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

type memorySettingsJSON struct {
	Enabled      bool   `json:"enabled"`
	Access       string `json:"access"`
	Instructions string `json:"instructions"`
}

func (s *Server) setMemory(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditMemory) {
		return
	}
	var m memorySettingsJSON
	if err := decode(r, &m); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Manage.SetMemory(r.Context(), r.PathValue("id"), store.MemorySettings{Enabled: m.Enabled, Access: m.Access, Instructions: m.Instructions}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondBot(w, r, r.PathValue("id"))
}

type threadJSON struct {
	SessionID      string    `json:"sessionId"`
	BotID          string    `json:"botId"`
	TeamID         string    `json:"teamId"`
	ChannelID      string    `json:"channelId"`
	ThreadTS       string    `json:"threadTs"`
	StartedBy      string    `json:"startedBy"`
	Turns          int       `json:"turns"`
	Status         string    `json:"status"`
	StartedAt      time.Time `json:"startedAt"`
	LastActivityAt time.Time `json:"lastActivityAt"`
}

const (
	defaultThreadLimit = 200
	maxThreadLimit     = 1000
)

func (s *Server) listThreads(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	limit := defaultThreadLimit
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > maxThreadLimit {
			s.fail(w, r, fmt.Errorf("%w: limit must be 1 to %d", errBadRequest, maxThreadLimit))
			return
		}
		limit = n
	}
	ts, err := s.cfg.Store.ListThreads(r.Context(), r.URL.Query().Get("botId"), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]threadJSON, 0, len(ts))
	for _, t := range ts {
		status := "active"
		if t.Archived() {
			status = "archived"
		}
		out = append(out, threadJSON{
			SessionID: string(t.SessionID), BotID: t.BotID, TeamID: t.Key.TeamID, ChannelID: t.Key.ChannelID,
			ThreadTS: t.Key.RootTS, StartedBy: t.StartedBy, Turns: t.Turns, Status: status,
			StartedAt: t.CreatedAt, LastActivityAt: t.LastActiveAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// archiveThread ends the thread's session; the next mention in the thread
// starts a new one, as after the idle archive.
func (s *Server) archiveThread(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionArchiveThread) {
		return
	}
	ctx := r.Context()
	t, err := s.cfg.Store.FindThread(ctx, agent.SessionID(r.PathValue("session")))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Agent.ArchiveSession(ctx, t.SessionID); err != nil && !errors.Is(err, agent.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if err := s.cfg.Store.Bot(t.BotID).MarkThreadArchived(ctx, t.Key); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type settingsJSON struct {
	ThreadIdleArchive string `json:"threadIdleArchive"`
	DefaultModel      string `json:"defaultModel"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	set, err := s.cfg.Store.GetSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsJSON{ThreadIdleArchive: formatDuration(set.ThreadIdleArchive), DefaultModel: set.DefaultModel})
}

func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditSettings) {
		return
	}
	var in settingsJSON
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := parseDuration(in.ThreadIdleArchive)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	if err := s.cfg.Store.SaveSettings(ctx, store.Settings{ThreadIdleArchive: d, DefaultModel: in.DefaultModel}); err != nil {
		s.fail(w, r, fmt.Errorf("%w: %w", errBadRequest, err))
		return
	}
	s.getSettings(w, r)
}
