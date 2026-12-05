package slack

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack/slackevents"
)

// Events receives Slack's Events API requests for every bot in the process
// at one URL, and hands each to the running Client of the app it names
// (api_app_id). Clients in HTTP mode register while they run.
//
// It acks before the bot does anything with the event, so Slack's 3-second
// deadline is never at risk. Slack redelivers an event it got no 2xx for,
// with the same event_id: callers dedupe on Inbound.EventID, as for Socket
// Mode.
type Events struct {
	log *slog.Logger
	now func() time.Time

	mu   sync.RWMutex
	apps map[string]*Client
}

func NewEvents(log *slog.Logger) *Events {
	if log == nil {
		log = slog.Default()
	}
	return &Events{log: log, now: time.Now, apps: map[string]*Client{}}
}

// EventsPath is where Events is served; the app manifest's request_url
// ends with it.
const EventsPath = "/slack/events"

const (
	// maxEventBody is far above any event sibot subscribes to.
	maxEventBody = 1 << 20
	// maxSkew is how old a signed request may be (Slack's own advice), so a
	// captured one can't be replayed later.
	maxSkew = 5 * time.Minute
	// maxChallenge bounds what url_verification echoes back.
	maxChallenge = 256
)

var errAppRunning = errors.New("slack: another client is running for this app")

func (e *Events) add(appID string, c *Client) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.apps[appID]; ok {
		return errAppRunning
	}
	e.apps[appID] = c
	return nil
}

func (e *Events) remove(appID string, c *Client) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.apps[appID] == c {
		delete(e.apps, appID)
	}
}

func (e *Events) client(appID string) *Client {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.apps[appID]
}

type envelope struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	APIAppID  string `json:"api_app_id"`
}

func (e *Events) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEventBody))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		http.Error(w, "not JSON", http.StatusBadRequest)
		return
	}

	// Slack sends url_verification when the request URL is set, including
	// when the app is created from sibot's manifest: before sibot has the
	// app's signing secret, so it can't be checked. Echoing the challenge
	// does nothing else, and only a short token-like value is echoed.
	if env.Type == slackevents.URLVerification {
		if env.Challenge == "" || len(env.Challenge) > maxChallenge || !printable(env.Challenge) {
			http.Error(w, "bad challenge", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, env.Challenge)
		return
	}

	// No running client for the app: its bot is stopped, still starting,
	// or runs in another process (this one doesn't hold the lease). A 503
	// makes Slack try again later, with the same event_id.
	c := e.client(env.APIAppID)
	if c == nil {
		http.Error(w, "this app's bot isn't running here", http.StatusServiceUnavailable)
		return
	}
	if err := verifySignature(c.signingSecret, r.Header, body, e.now()); err != nil {
		e.log.Warn("slack: rejected an event request", "app_id", env.APIAppID, "err", err)
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
	if env.Type != slackevents.CallbackEvent {
		return
	}
	ev, err := slackevents.ParseEvent(body, slackevents.OptionNoVerifyToken())
	if err != nil {
		e.log.Warn("slack: unparsable event", "app_id", env.APIAppID, "err", err)
		return
	}
	c.deliver(ev)
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// verifySignature checks Slack's request signature: v0= followed by the
// hex HMAC-SHA256 of "v0:<timestamp>:<body>" under the app's signing secret
// (https://docs.slack.dev/authentication/verifying-requests-from-slack).
func verifySignature(secret string, h http.Header, body []byte, now time.Time) error {
	if secret == "" {
		return errors.New("no signing secret")
	}
	ts := h.Get("X-Slack-Request-Timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errors.New("no timestamp")
	}
	if d := now.Sub(time.Unix(sec, 0)); d > maxSkew || d < -maxSkew {
		return errors.New("timestamp too far from now")
	}
	got, ok := strings.CutPrefix(h.Get("X-Slack-Signature"), "v0=")
	if !ok {
		return errors.New("no v0 signature")
	}
	sig, err := hex.DecodeString(got)
	if err != nil {
		return errors.New("signature isn't hex")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(mac, "v0:"+ts+":")
	_, _ = mac.Write(body)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return errors.New("signature mismatch")
	}
	return nil
}
