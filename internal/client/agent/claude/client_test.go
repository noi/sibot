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
	"sync"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
)

type recorded struct {
	method, path, query, beta string
	body                      []byte
}

// stubAPI answers each "METHOD /path" with a canned JSON body; anything else
// gets a 404 in the API's error shape.
func stubAPI(t *testing.T, routes map[string]string) (*Client, func() []recorded) {
	t.Helper()
	var (
		mu   sync.Mutex
		reqs []recorded
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("anthropic-beta"), body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		key := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			if res, ok := routes[key+"?"+r.URL.RawQuery]; ok {
				_, _ = io.WriteString(w, res)
				return
			}
		}
		res, ok := routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"not found"}}`)
			return
		}
		_, _ = io.WriteString(w, res)
	}))
	t.Cleanup(srv.Close)
	return New(Config{APIKey: "test-key", BaseURL: srv.URL}), func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), reqs...)
	}
}

const sessionJSON = `{
  "id": "sesn_01test", "type": "session", "status": "idle", "title": "C1/123.456",
  "agent": {"id": "agent_01", "version": 3, "type": "agent", "name": "assistant"},
  "environment_id": "env_01", "metadata": {"thread": "C1/123.456"},
  "archived_at": null, "created_at": "2026-11-28T10:00:00Z", "updated_at": "2026-11-28T10:00:00Z"
}`

func TestCreateSession(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/sessions": sessionJSON})
	got, err := c.CreateSession(context.Background(), agent.CreateSessionInput{
		Agent:         agent.AgentRef{ID: "agent_01", Version: 3},
		EnvironmentID: "env_01",
		MemoryStoreID: "memstore_01",
		Metadata:      map[string]string{"thread": "C1/123.456"},
		Title:         "C1/123.456",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := agent.Session{
		ID: "sesn_01test", Agent: agent.AgentRef{ID: "agent_01", Version: 3}, EnvironmentID: "env_01",
		Status: agent.StatusIdle, Title: "C1/123.456", Metadata: map[string]string{"thread": "C1/123.456"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("session:\n got %#v\nwant %#v", got, want)
	}
	assertJSON(t, reqs()[0].body, `{
	  "agent": {"id": "agent_01", "version": 3, "type": "agent"},
	  "environment_id": "env_01",
	  "metadata": {"thread": "C1/123.456"},
	  "resources": [{"memory_store_id": "memstore_01", "type": "memory_store"}],
	  "title": "C1/123.456"
	}`)
	if reqs()[0].beta != betaHeader {
		t.Errorf("anthropic-beta = %q", reqs()[0].beta)
	}
}

func TestGetSessionArchived(t *testing.T) {
	archived := `{"id":"sesn_01test","status":"idle","archived_at":"2026-11-28T11:00:00Z","agent":{"id":"agent_01","version":3}}`
	c, _ := stubAPI(t, map[string]string{"GET /v1/sessions/sesn_01test": archived})
	got, err := c.GetSession(context.Background(), "sesn_01test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != agent.StatusArchived {
		t.Errorf("status = %q, want archived", got.Status)
	}
}

func TestNotFound(t *testing.T) {
	c, _ := stubAPI(t, nil)
	ctx := context.Background()
	_, err := c.GetSession(ctx, "sesn_missing")
	if !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("GetSession: err = %v, want ErrNotFound", err)
	}
	if err := c.ArchiveSession(ctx, "sesn_missing"); !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("ArchiveSession: err = %v, want ErrNotFound", err)
	}
	if _, err := c.UpdateAgent(ctx, "agent_missing", agent.AgentDef{Name: "a", Model: "m"}); !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("UpdateAgent: err = %v, want ErrNotFound", err)
	}
}

func TestInterrupt(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/sessions/sesn_01test/events": `{"data":[]}`})
	if err := c.Interrupt(context.Background(), "sesn_01test"); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, reqs()[0].body, `{"events":[{"type":"user.interrupt"}]}`)
}

func TestListEvents(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "events_page.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, reqs := stubAPI(t, map[string]string{"GET /v1/sessions/sesn_01test/events": string(page)})
	got, err := c.ListEvents(context.Background(), "sesn_01test", "page_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.NextCursor != "page_2" {
		t.Errorf("NextCursor = %q", got.NextCursor)
	}
	if reqs()[0].query != "page=page_1" {
		t.Errorf("query = %q", reqs()[0].query)
	}
	if len(got.Items) != 3 {
		t.Fatalf("items = %#v", got.Items)
	}
	if u, ok := got.Items[0].(agent.Unknown); !ok || u.Type != "user.message" {
		t.Errorf("items[0] = %#v", got.Items[0])
	}
	if !reflect.DeepEqual(got.Items[1:], []agent.Event{
		agent.MessageDone{MessageID: "sevt_06msg", Text: "Hello!"},
		agent.TurnEnded{Reason: agent.BudgetReached},
	}) {
		t.Errorf("items[1:] = %#v", got.Items[1:])
	}
}

func TestFindEnvironmentByName(t *testing.T) {
	c, _ := stubAPI(t, map[string]string{
		"GET /v1/environments":         `{"data":[{"id":"env_01","name":"other"}],"next_page":"p2"}`,
		"GET /v1/environments?page=p2": `{"data":[{"id":"env_02","name":"assistant"}],"next_page":null}`,
	})
	ctx := context.Background()
	got, ok, err := c.FindEnvironmentByName(ctx, "assistant")
	if err != nil || !ok || got != (agent.Environment{ID: "env_02", Name: "assistant"}) {
		t.Errorf("got %#v, %v, %v", got, ok, err)
	}
	_, ok, err = c.FindEnvironmentByName(ctx, "missing")
	if err != nil || ok {
		t.Errorf("missing: ok = %v, err = %v", ok, err)
	}
}

func TestCreateEnvironmentPassesConfigThrough(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/environments": `{"id":"env_01","name":"assistant"}`})
	cfg := `{"type":"cloud","networking":{"type":"unrestricted"},"some_future_field":true}`
	got, err := c.CreateEnvironment(context.Background(), agent.EnvironmentDef{Name: "assistant", Config: json.RawMessage(cfg)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "env_01" {
		t.Errorf("got %#v", got)
	}
	assertJSON(t, reqs()[0].body, `{"name":"assistant","config":`+cfg+`}`)
}

func TestUpdateEnvironmentPassesConfigThrough(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/environments/env_01": `{"id":"env_01","name":"assistant"}`})
	cfg := `{"type":"cloud","networking":{"type":"limited","allowed_hosts":["example.com"]}}`
	got, err := c.UpdateEnvironment(context.Background(), "env_01", agent.EnvironmentDef{Name: "assistant", Config: json.RawMessage(cfg)})
	if err != nil {
		t.Fatal(err)
	}
	if got != (agent.Environment{ID: "env_01", Name: "assistant"}) {
		t.Errorf("got %#v", got)
	}
	assertJSON(t, reqs()[0].body, `{"name":"assistant","config":`+cfg+`}`)
}

func TestFindAgentByName(t *testing.T) {
	c, _ := stubAPI(t, map[string]string{
		"GET /v1/agents":         `{"data":[{"id":"agent_01","name":"other","version":1},{"id":"agent_02","name":"dup","version":1}],"next_page":"p2"}`,
		"GET /v1/agents?page=p2": `{"data":[{"id":"agent_03","name":"assistant","version":4},{"id":"agent_04","name":"dup","version":2}],"next_page":null}`,
	})
	ctx := context.Background()
	got, ok, err := c.FindAgentByName(ctx, "assistant")
	if err != nil || !ok || got != (agent.AgentRef{ID: "agent_03", Version: 4}) {
		t.Errorf("got %#v, %v, %v", got, ok, err)
	}
	if _, ok, err := c.FindAgentByName(ctx, "missing"); err != nil || ok {
		t.Errorf("missing: ok = %v, err = %v", ok, err)
	}
	if _, _, err := c.FindAgentByName(ctx, "dup"); err == nil {
		t.Error("two agents named dup: no error")
	}
}

func TestCreateAndUpdateAgent(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{
		"POST /v1/agents":          `{"id":"agent_01","version":1}`,
		"POST /v1/agents/agent_01": `{"id":"agent_01","version":2}`,
	})
	ctx := context.Background()
	def := agent.AgentDef{
		Name:   "assistant",
		Model:  "claude-opus-5-5",
		System: "You are helpful.",
		Tools:  []agent.Tool{{Name: "bash", Permission: agent.AlwaysAllow}, {Name: "web_search"}},
	}
	ref, err := c.CreateAgent(ctx, def)
	if err != nil || ref != (agent.AgentRef{ID: "agent_01", Version: 1}) {
		t.Fatalf("CreateAgent = %#v, %v", ref, err)
	}
	tools := `[{"type":"agent_toolset_20260401","default_config":{"enabled":false},"configs":[
	  {"name":"bash","enabled":true,"permission_policy":{"type":"always_allow"}},
	  {"name":"web_search","enabled":true,"permission_policy":{"type":"always_allow"}}]}]`
	assertJSON(t, reqs()[0].body, `{"name":"assistant","model":{"id":"claude-opus-5-5"},"system":"You are helpful.","tools":`+tools+`}`)

	def.System = ""
	ref, err = c.UpdateAgent(ctx, "agent_01", def)
	if err != nil || ref != (agent.AgentRef{ID: "agent_01", Version: 2}) {
		t.Fatalf("UpdateAgent = %#v, %v", ref, err)
	}
	assertJSON(t, reqs()[1].body, `{"name":"assistant","model":{"id":"claude-opus-5-5"},"system":"","tools":`+tools+`}`)
}

func assertJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("body %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want %s: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("body:\n got %s\nwant %s", got, want)
	}
}
