// Package admin serves the admin API and UI over HTTP.
//
// It has no login of its own, so it runs one of two ways:
//
//   - Locally, it must only listen on a loopback address (CheckAddr) and be
//     reached through an SSH tunnel or Tailscale. Every request is checked
//     for a loopback Host, against DNS rebinding.
//   - On Cloud Run, behind Identity-Aware Proxy (Config.IAP): every request
//     must carry IAP's signed JWT, which says who the user is (UserFrom),
//     and a *.run.app Host.
//
// Either way a page on another site, open in the same browser, could send
// requests to it, so every change must come as JSON from the same origin.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/iap"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/repos"
	"github.com/noi/sibot/internal/store"
)

// Action names what a request does, for Authorize, and later for the audit
// log.
type Action string

const (
	ActionRead             Action = "read"
	ActionCreateBot        Action = "bot.create"
	ActionEditBot          Action = "bot.edit"
	ActionRunBot           Action = "bot.run"
	ActionDeleteBot        Action = "bot.delete"
	ActionDeleteMemory     Action = "memory.delete"
	ActionSetTokens        Action = "slack.tokens"
	ActionEditAgent        Action = "agent.edit"
	ActionSetNetworking    Action = "environment.networking"
	ActionEditMemory       Action = "memory.edit"
	ActionArchiveThread    Action = "thread.archive"
	ActionEditSettings     Action = "settings.edit"
	ActionEditGitHubApp    Action = "github.app"
	ActionEditRepositories Action = "bot.repositories"
	ActionEditGCP          Action = "bot.gcp"
)

// AdminOnly are the actions only an admin will be allowed once there are
// roles: they widen what a bot can reach, or destroy what can't be restored.
var AdminOnly = map[Action]bool{
	ActionSetNetworking: true,
	ActionDeleteMemory:  true,
	ActionEditGitHubApp: true,
	ActionEditGCP:       true,
}

type Config struct {
	Store  store.Store
	Manage *manage.Service
	Repos  *repos.Service
	// Agent archives sessions.
	Agent agent.Client
	// NewChat builds a client for a pair of Slack tokens, to verify them.
	NewChat func(store.SlackTokens) (chat.Client, error)
	// Authorize decides whether the request may do a; behind IAP, UserFrom
	// says who asks. Nil allows everything: there are no roles yet.
	Authorize func(r *http.Request, a Action) error
	// IAP, when set, requires every request to come through Identity-Aware
	// Proxy with a *.run.app Host, instead of from loopback.
	IAP *iap.Verifier
	// UI is the built admin UI (web/dist), served at /. Nil serves none.
	UI     fs.FS
	Logger *slog.Logger
	// Slack is how the bots get Slack's events, for the manifest and for
	// which tokens are required.
	Slack SlackSetup
	// BotPrincipal is the IAM member the bot service runs as
	// ("serviceAccount:<email>"), for the gcloud commands shown; empty
	// shows a placeholder.
	BotPrincipal string
	// StopWait bounds how long deleting a running bot waits for the fleet
	// to stop it (DefaultStopWait when zero).
	StopWait time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
}

const DefaultStopWait = 30 * time.Second

// SlackTransport is how the bots get Slack's events.
type SlackTransport string

const (
	// SocketMode needs each app's app-level token (xapp-), and no public
	// URL.
	SocketMode SlackTransport = "socket"
	// HTTPEvents is the Events API: Slack posts to the bot service's public
	// URL, and each app's signing secret verifies the requests.
	HTTPEvents SlackTransport = "http"
)

type SlackSetup struct {
	// Transport is SocketMode when empty.
	Transport SlackTransport
	// EventsURL is where Slack sends events with HTTPEvents; empty when
	// the public URL isn't configured.
	EventsURL string
}

func (s *Server) now() time.Time { return s.cfg.Now() }

type Server struct {
	cfg Config
	log *slog.Logger
	mux *http.ServeMux
	dir *directory
}

func New(cfg Config) *Server {
	s := &Server{cfg: cfg, log: cfg.Logger, mux: http.NewServeMux(), dir: newDirectory()}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.cfg.StopWait <= 0 {
		s.cfg.StopWait = DefaultStopWait
	}
	if s.cfg.Now == nil {
		s.cfg.Now = time.Now
	}
	if s.cfg.Slack.Transport == "" {
		s.cfg.Slack.Transport = SocketMode
	}
	s.routes()
	return s
}

// CheckAddr refuses an address that isn't loopback: without a login, anyone
// who can reach the server can run every bot.
func CheckAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("admin address %q: %w", addr, err)
	}
	if !isLoopback(host) {
		return fmt.Errorf("admin address %q isn't loopback: the admin UI has no login yet, so it listens on 127.0.0.1 or ::1 only; reach it through an SSH tunnel (ssh -L) or Tailscale", addr)
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const maxBody = 1 << 20

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if s.cfg.IAP != nil {
		if !strings.HasSuffix(host, ".run.app") {
			writeJSON(w, http.StatusForbidden, errorBody{fmt.Sprintf("host %q isn't the service's run.app URL", r.Host)})
			return
		}
		id, err := s.cfg.IAP.Verify(r.Context(), r.Header.Get(iap.Header))
		if err != nil {
			s.log.WarnContext(r.Context(), "admin: request without a valid IAP assertion", "path", r.URL.Path, "err", err)
			writeJSON(w, http.StatusUnauthorized, errorBody{"this service is reached through Identity-Aware Proxy only"})
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), userKey{}, User(id)))
	} else if !isLoopback(strings.Trim(host, "[]")) {
		// A DNS rebinding attack reaches the loopback address under the
		// attacker's own hostname.
		writeJSON(w, http.StatusForbidden, errorBody{fmt.Sprintf("host %q isn't loopback", r.Host)})
		return
	}
	if err := checkOrigin(r); err != nil {
		writeJSON(w, http.StatusForbidden, errorBody{err.Error()})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	s.mux.ServeHTTP(w, r)
}

// User is who IAP says sent the request.
type User iap.Identity

type userKey struct{}

// UserFrom returns the request's user; false when the server isn't behind
// IAP (local, loopback only).
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// checkOrigin turns away changes that a browser sends on behalf of another
// site.
func checkOrigin(r *http.Request) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return errors.New("cross-site request")
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host != r.Host {
			return fmt.Errorf("origin %q doesn't match host %q", o, r.Host)
		}
	}
	// A form or a simple fetch from another site can't send this without a
	// CORS preflight, which the server never answers.
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return errors.New("changes must be sent as application/json")
	}
	return nil
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request, a Action) bool {
	if s.cfg.Authorize == nil {
		return true
	}
	if err := s.cfg.Authorize(r, a); err != nil {
		writeJSON(w, http.StatusForbidden, errorBody{err.Error()})
		return false
	}
	return true
}

type errorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fail maps an error to a status. Messages go to the client as they are:
// the only client is the admin, and they say what to fix.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errBadRequest), errors.Is(err, manage.ErrInvalid), errors.Is(err, repos.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, store.ErrNotFound), errors.Is(err, agent.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, agent.ErrConflict), errors.Is(err, store.ErrSlackAppTaken),
		errors.Is(err, store.ErrNameTaken), errors.Is(err, manage.ErrIncomplete), errors.Is(err, store.ErrInUse):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError {
		u, _ := UserFrom(r.Context())
		s.log.ErrorContext(r.Context(), "admin: request failed", "method", r.Method, "path", r.URL.Path, "user", u.Email, "err", err)
	}
	writeJSON(w, status, errorBody{err.Error()})
}

var errBadRequest = errors.New("bad request")

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", errBadRequest, err)
	}
	return nil
}
