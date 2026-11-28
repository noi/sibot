package claude

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

const sessionID = "sesn_01test"

// fakeAPI serves one session's stream and event endpoints. The stream sends
// the fixture only after the message has been posted, so a client that sends
// before opening the stream fails the test.
type fakeAPI struct {
	t       *testing.T
	fixture []byte

	mu       sync.Mutex
	order    []string
	posted   [][]byte
	betas    []string
	queries  []string
	sent     chan struct{}
	sentOnce sync.Once
}

func newFakeAPI(t *testing.T, fixture string) (*fakeAPI, *Client) {
	t.Helper()
	var data []byte
	if fixture != "" {
		var err error
		data, err = os.ReadFile(filepath.Join("testdata", fixture))
		if err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeAPI{t: t, fixture: data, sent: make(chan struct{})}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, New(Config{APIKey: "test-key", BaseURL: srv.URL})
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.order = append(f.order, r.Method+" "+r.URL.Path)
	f.betas = append(f.betas, r.Header.Get("anthropic-beta"))
	f.queries = append(f.queries, r.URL.RawQuery)
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/"+sessionID+"/events/stream":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-f.sent:
		case <-time.After(5 * time.Second):
			f.t.Error("message was never posted")
			return
		}
		_, _ = w.Write(f.fixture)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/"+sessionID+"/events":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.posted = append(f.posted, body)
		f.mu.Unlock()
		f.sentOnce.Do(func() { close(f.sent) })
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"type":"user.message","id":"sevt_01user","content":[],"processed_at":null}]}`)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"not found"}}`)
	}
}

func collect(t *testing.T, ch <-chan agent.Event) []agent.Event {
	t.Helper()
	var out []agent.Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-timeout:
			t.Fatal("channel not closed")
		}
	}
}

func runTurn(t *testing.T, fixture string) (*fakeAPI, []agent.Event) {
	t.Helper()
	api, c := newFakeAPI(t, fixture)
	ch, err := c.RunTurn(context.Background(), sessionID, agent.UserMessage{Text: "Hi"})
	if err != nil {
		t.Fatal(err)
	}
	return api, collect(t, ch)
}

func TestRunTurnWithDeltas(t *testing.T) {
	api, got := runTurn(t, "turn_with_deltas.sse")

	future := `{"type":"agent.future_thing","id":"sevt_01future","payload":{"x":1}}`
	want := []agent.Event{
		agent.ToolUse{ID: "sevt_01tool", Name: "bash", Input: json.RawMessage(`{"command":"wc -l report.md"}`)},
		agent.ToolResult{ToolUseID: "sevt_01tool", Output: "42 report.md"},
		agent.TextDelta{MessageID: "sevt_01msg", Text: "Here is "},
		agent.TextDelta{MessageID: "sevt_01msg", Text: "the summary"},
		agent.MessageDone{MessageID: "sevt_01msg", Text: "Here is the summary: 42 lines."},
		agent.Unknown{Type: "agent.future_thing", Raw: json.RawMessage(future)},
		agent.TurnEnded{Reason: agent.EndTurn, Usage: agent.Usage{InputTokens: 1500, OutputTokens: 65}},
	}
	if !reflect.DeepEqual(known(got), want) {
		t.Errorf("events:\n got %#v\nwant %#v", known(got), want)
	}
	if !hasUnknown(got, "span.model_request_start") || !hasUnknown(got, "event_start") {
		t.Errorf("spans and event_start should pass through as Unknown: %#v", got)
	}

	api.mu.Lock()
	defer api.mu.Unlock()
	wantOrder := []string{"GET /v1/sessions/" + sessionID + "/events/stream", "POST /v1/sessions/" + sessionID + "/events"}
	if !reflect.DeepEqual(api.order, wantOrder) {
		t.Errorf("request order = %v, want %v", api.order, wantOrder)
	}
	for i, b := range api.betas {
		if b != betaHeader {
			t.Errorf("request %d: anthropic-beta = %q, want %q", i, b, betaHeader)
		}
	}
	if !strings.Contains(api.queries[0], "agent.message") {
		t.Errorf("stream query %q does not ask for agent.message deltas", api.queries[0])
	}
	var body struct {
		Events []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"events"`
	}
	if err := json.Unmarshal(api.posted[0], &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Events) != 1 || body.Events[0].Type != "user.message" || body.Events[0].Content[0].Text != "Hi" {
		t.Errorf("posted %s", api.posted[0])
	}
}

func TestRunTurnWithoutDeltas(t *testing.T) {
	_, got := runTurn(t, "turn_without_deltas.sse")
	want := []agent.Event{
		agent.MessageDone{MessageID: "sevt_02msg", Text: "Hello! How can I help?"},
		agent.TurnEnded{Reason: agent.EndTurn},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events:\n got %#v\nwant %#v", got, want)
	}
}

func TestRunTurnSkipsEarlierTurn(t *testing.T) {
	_, got := runTurn(t, "turn_queued_behind_previous.sse")
	want := []agent.Event{
		agent.MessageDone{MessageID: "sevt_03msg", Text: "Answer to the next question"},
		agent.TurnEnded{Reason: agent.EndTurn},
	}
	if !reflect.DeepEqual(known(got), want) {
		t.Errorf("events:\n got %#v\nwant %#v", known(got), want)
	}
}

func TestRunTurnRequiresAction(t *testing.T) {
	_, got := runTurn(t, "turn_requires_action.sse")
	end, ok := got[len(got)-1].(agent.TurnEnded)
	if !ok || end.Reason != agent.RequiresAction || end.Reason.IsReply() {
		t.Errorf("last event = %#v, want TurnEnded{RequiresAction}", got[len(got)-1])
	}
}

func TestRunTurnStreamEndsEarly(t *testing.T) {
	_, got := runTurn(t, "turn_truncated.sse")
	last, ok := got[len(got)-1].(agent.StreamFailed)
	if !ok || !errors.Is(last.Err, io.ErrUnexpectedEOF) {
		t.Fatalf("last event = %#v, want StreamFailed wrapping io.ErrUnexpectedEOF", got[len(got)-1])
	}
	if d, ok := got[len(got)-2].(agent.TextDelta); !ok || d.Text != "Hel" {
		t.Errorf("deltas before the break should still arrive: %#v", got)
	}
}

func TestRunTurnUnknownSession(t *testing.T) {
	_, c := newFakeAPI(t, "")
	_, err := c.RunTurn(context.Background(), "sesn_missing", agent.UserMessage{Text: "Hi"})
	if !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestRunTurnCancel(t *testing.T) {
	_, c := newFakeAPI(t, "turn_with_deltas.sse")
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := c.RunTurn(ctx, sessionID, agent.UserMessage{Text: "Hi"})
	if err != nil {
		t.Fatal(err)
	}
	<-ch
	cancel()
	collect(t, ch) // must close without the consumer reading to the end
}

// known drops the Unknown events the API sends around the ones sibot uses,
// except the made-up future type that checks Unknown passthrough.
func known(evs []agent.Event) []agent.Event {
	var out []agent.Event
	for _, ev := range evs {
		if u, ok := ev.(agent.Unknown); ok && u.Type != "agent.future_thing" {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func hasUnknown(evs []agent.Event, typ string) bool {
	for _, ev := range evs {
		if u, ok := ev.(agent.Unknown); ok && u.Type == typ {
			return true
		}
	}
	return false
}
