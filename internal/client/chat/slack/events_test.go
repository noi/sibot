package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/chat"
)

const testSecret = "8f742231b10e8888abcd99yyyzzz85a5"

func sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + strconv.FormatInt(ts, 10) + ":"))
	mac.Write(body)
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

// post sends body to e as Slack would, signed with secret at ts (no
// signature when secret is empty).
func post(e *Events, body []byte, secret string, ts time.Time) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, EventsPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(ts.Unix(), 10))
		req.Header.Set("X-Slack-Signature", sign(secret, ts.Unix(), body))
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func payload(t *testing.T, fixture string) []byte {
	t.Helper()
	req, _ := loadEnvelope(t, fixture)
	return req.Payload
}

func TestEventsURLVerification(t *testing.T) {
	e := NewEvents(slog.New(slog.DiscardHandler))
	// Answered before any bot runs: Slack checks the URL when the app is
	// created from the manifest, before sibot has its signing secret.
	rec := post(e, []byte(`{"token":"x","challenge":"3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P","type":"url_verification"}`), "", time.Now())
	if rec.Code != http.StatusOK || rec.Body.String() != "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P" {
		t.Errorf("url_verification: %d %q", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q", ct)
	}
	for _, bad := range []string{
		`{"type":"url_verification","challenge":""}`,
		`{"type":"url_verification","challenge":"<script>alert(1)</script> x"}`,
		`{"type":"url_verification","challenge":"` + strings.Repeat("a", maxChallenge+1) + `"}`,
	} {
		if rec := post(e, []byte(bad), "", time.Now()); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	if rec := post(e, []byte(`not json`), "", time.Now()); rec.Code != http.StatusBadRequest {
		t.Errorf("not JSON: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, EventsPath, nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

// An event for an app no bot here runs (stopped, or another process holds
// the lease) gets a 503, so Slack tries again later.
func TestEventsUnknownApp(t *testing.T) {
	e := NewEvents(slog.New(slog.DiscardHandler))
	if rec := post(e, payload(t, "app_mention_root"), testSecret, time.Now()); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("unknown app: %d", rec.Code)
	}
}

func TestEventsDeliver(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"auth.test": authTestJSON,
		"bots.info": `{"ok":true,"bot":{"id":"B0SIBOT","name":"sibot","app_id":"A0SIBOT","user_id":"U0SIBOT"}}`,
	})
	e := NewEvents(slog.New(slog.DiscardHandler))
	now := time.Now()
	e.now = func() time.Time { return now }
	c, err := New(Config{BotToken: testBotToken, SigningSecret: testSecret, Events: e, APIURL: s.srv.URL + "/api/", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan chat.Inbound, 4)
	release := make(chan struct{})
	runErr := make(chan error, 1)
	go func() {
		runErr <- c.Run(ctx, func(_ context.Context, m chat.Inbound) {
			got <- m
			<-release // a slow handler must not delay the ack
		})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for e.client("A0SIBOT") == nil {
		if time.Now().After(deadline) {
			t.Fatal("client didn't register")
		}
		time.Sleep(time.Millisecond)
	}

	body := payload(t, "app_mention_root")
	if rec := post(e, body, testSecret, now); rec.Code != http.StatusOK {
		t.Fatalf("signed event: %d %s", rec.Code, rec.Body)
	}
	select {
	case m := <-got:
		if m.EventID != "Ev0MENTION01" || m.ChannelID != "C0GENERAL" || m.UserID != "U0ALICE" {
			t.Errorf("delivered %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event not delivered")
	}
	// Acked while the first is still being handled.
	if rec := post(e, payload(t, "app_mention_in_thread"), testSecret, now); rec.Code != http.StatusOK {
		t.Errorf("second event: %d", rec.Code)
	}
	// Dropped after the ack: a DM.
	if rec := post(e, payload(t, "message_im_root"), testSecret, now); rec.Code != http.StatusOK {
		t.Errorf("DM: %d", rec.Code)
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"wrong secret":   post(e, body, "0000000000000000000000000000000a", now),
		"unsigned":       post(e, body, "", now),
		"too old":        post(e, body, testSecret, now.Add(-maxSkew-time.Second)),
		"in the future":  post(e, body, testSecret, now.Add(maxSkew+time.Second)),
		"body tampered":  postTampered(e, body, now),
		"other app's id": post(e, bytes.Replace(body, []byte("A0SIBOT"), []byte("A0OTHER"), 1), testSecret, now),
	} {
		want := http.StatusUnauthorized
		if name == "other app's id" {
			want = http.StatusServiceUnavailable
		}
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", name, rec.Code, want)
		}
	}

	close(release)
	select {
	case m := <-got:
		if m.EventID != "Ev0MENTION04" && m.ThreadTS == "" {
			t.Errorf("second delivery %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second event not delivered")
	}
	select {
	case m := <-got:
		t.Errorf("delivered a DM or a rejected request: %+v", m)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if err := <-runErr; err != nil {
		t.Errorf("Run: %v", err)
	}
	if e.client("A0SIBOT") != nil {
		t.Error("client still registered after Run returned")
	}
	if rec := post(e, body, testSecret, now); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("after Run: %d", rec.Code)
	}
}

func postTampered(e *Events, body []byte, now time.Time) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, EventsPath, bytes.NewReader(bytes.Replace(body, []byte("summarize"), []byte("delete all"), 1)))
	req.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("X-Slack-Signature", sign(testSecret, now.Unix(), body))
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestCheckSigningSecret(t *testing.T) {
	if err := CheckSigningSecret(testSecret); err != nil {
		t.Errorf("a signing secret: %v", err)
	}
	for _, bad := range []string{"", "xoxb-1234567890abcdef", "short", "has spaces in it 1234", strings.Repeat("a", 129)} {
		if err := CheckSigningSecret(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// Without Events the app token is required (Socket Mode); with it, the
// signing secret is, and the app token isn't.
func TestNewByTransport(t *testing.T) {
	e := NewEvents(nil)
	if _, err := New(Config{BotToken: testBotToken}); err == nil {
		t.Error("Socket Mode without an app token: no error")
	}
	if _, err := New(Config{BotToken: testBotToken, Events: e}); err == nil {
		t.Error("HTTP without a signing secret: no error")
	}
	if _, err := New(Config{BotToken: testBotToken, SigningSecret: testSecret, Events: e}); err != nil {
		t.Errorf("HTTP with a signing secret: %v", err)
	}
	if _, err := New(Config{BotToken: testBotToken, AppToken: "xoxb-swapped", SigningSecret: testSecret, Events: e}); err == nil {
		t.Error("HTTP with a bad app token: no error")
	}
}
