package claude

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

// Memory store calls must carry their own beta and not the client's.
func TestMemoryStoreBetaHeader(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{
		"POST /v1/memory_stores":                     `{"id":"memstore_01","name":"sibot-memory-x","type":"memory_store"}`,
		"GET /v1/memory_stores":                      `{"data":[{"id":"memstore_00","name":"sibot-memory-x","archived_at":"2026-11-01T00:00:00Z"},{"id":"memstore_01","name":"sibot-memory-x","archived_at":null}],"next_page":null}`,
		"POST /v1/memory_stores/memstore_01/archive": `{"id":"memstore_01","name":"sibot-memory-x"}`,
		"DELETE /v1/memory_stores/memstore_01":       `{"id":"memstore_01","type":"memory_store_deleted"}`,
		"GET /v1/memory_stores/memstore_01/memories": `{"data":[
		  {"type":"memory","path":"/notes.md","content_size_bytes":42,"updated_at":"2026-11-28T10:00:00Z"},
		  {"type":"memory_prefix","path":"/team/"}],"next_page":null}`,
	})
	ctx := context.Background()
	s, err := c.CreateMemoryStore(ctx, agent.MemoryStoreDef{Name: "sibot-memory-x", Description: "alpha", Metadata: map[string]string{"sibot_bot_id": "x"}})
	if err != nil || s.ID != "memstore_01" {
		t.Fatalf("CreateMemoryStore = %+v, %v", s, err)
	}
	assertJSON(t, reqs()[0].body, `{"name":"sibot-memory-x","description":"alpha","metadata":{"sibot_bot_id":"x"}}`)
	found, ok, err := c.FindMemoryStoreByName(ctx, "sibot-memory-x")
	if err != nil || !ok || found.ID != "memstore_01" {
		t.Errorf("FindMemoryStoreByName = %+v, %v, %v; want the live one", found, ok, err)
	}
	ms, err := c.ListMemories(ctx, "memstore_01")
	want := []agent.Memory{{Path: "/notes.md", Size: 42, UpdatedAt: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}}
	if err != nil || !reflect.DeepEqual(ms, want) {
		t.Errorf("ListMemories = %+v, %v", ms, err)
	}
	if err := c.ArchiveMemoryStore(ctx, "memstore_01"); err != nil {
		t.Error(err)
	}
	if err := c.DeleteMemoryStore(ctx, "memstore_01"); err != nil {
		t.Error(err)
	}
	for _, r := range reqs() {
		if r.beta != memoryBetaHeader {
			t.Errorf("%s %s: anthropic-beta = %q, want only %q", r.method, r.path, r.beta, memoryBetaHeader)
		}
	}
}

func TestCreateSessionWithMemoryAccess(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/sessions": sessionJSON})
	_, err := c.CreateSession(context.Background(), agent.CreateSessionInput{
		Agent:              agent.AgentRef{ID: "agent_01"},
		EnvironmentID:      "env_01",
		MemoryStoreID:      "memstore_01",
		MemoryAccess:       agent.ReadOnly,
		MemoryInstructions: "Team conventions.",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, reqs()[0].body, `{
	  "agent": {"id": "agent_01", "type": "agent"},
	  "environment_id": "env_01",
	  "resources": [{"memory_store_id": "memstore_01", "type": "memory_store", "access": "read_only", "instructions": "Team conventions."}]
	}`)
}

func TestListAgentVersions(t *testing.T) {
	c, _ := stubAPI(t, map[string]string{
		"GET /v1/agents/agent_01/versions": `{"data":[
		  {"id":"agent_01","version":1,"model":{"id":"claude-opus-5-5"},"system":"v1","updated_at":"2026-11-01T00:00:00Z",
		   "tools":[{"type":"agent_toolset_20260401","default_config":{"enabled":false},"configs":[{"name":"bash","enabled":true},{"name":"web_search","enabled":false}]}]},
		  {"id":"agent_01","version":2,"model":{"id":"claude-sonnet-5-5"},"system":"v2","updated_at":"2026-11-02T00:00:00Z","tools":[]}
		],"next_page":null}`,
	})
	got, err := c.ListAgentVersions(context.Background(), "agent_01")
	if err != nil {
		t.Fatal(err)
	}
	want := []agent.AgentVersion{
		{Version: 2, CreatedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC), Model: "claude-sonnet-5-5", System: "v2"},
		{Version: 1, CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Model: "claude-opus-5-5", System: "v1", Tools: []string{"bash"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("versions:\n got %+v\nwant %+v", got, want)
	}
}

func TestUpdateAgentConflict(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"conflict_error","message":"version mismatch"}}`)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{APIKey: "test-key", BaseURL: srv.URL})
	_, err := c.UpdateAgent(context.Background(), "agent_01", agent.AgentDef{Name: "a", Model: "m"}, 3)
	if !errors.Is(err, agent.ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
	assertJSON(t, body, `{"name":"a","model":{"id":"m"},"system":"","version":3,"tools":[{"type":"agent_toolset_20260401","default_config":{"enabled":false},"configs":[]}]}`)
}

func TestGetEnvironmentConfig(t *testing.T) {
	c, _ := stubAPI(t, map[string]string{
		"GET /v1/environments/env_01": `{"id":"env_01","name":"sibot-env-x","config":{"type":"cloud","networking":{"type":"limited","allowed_hosts":["api.github.com"],"allow_package_managers":false,"allow_mcp_servers":false}}}`,
	})
	e, err := c.GetEnvironment(context.Background(), "env_01")
	if err != nil {
		t.Fatal(err)
	}
	n, err := agent.ParseNetworking(e.Config)
	if err != nil || n.Type != agent.Limited || !reflect.DeepEqual(n.AllowedHosts, []string{"api.github.com"}) {
		t.Errorf("networking = %+v, %v", n, err)
	}
}
