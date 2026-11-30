package fake_test

import (
	"context"
	"errors"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/fake"
)

func TestRunTurnEcho(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	s, err := c.CreateSession(ctx, agent.CreateSessionInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := c.RunTurn(ctx, s.ID, agent.UserMessage{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	var done agent.MessageDone
	var end agent.TurnEnded
	for ev := range ch {
		switch e := ev.(type) {
		case agent.MessageDone:
			done = e
		case agent.TurnEnded:
			end = e
		}
	}
	if done.Text != "hello" {
		t.Errorf("MessageDone.Text = %q, want %q", done.Text, "hello")
	}
	if !end.Reason.IsReply() {
		t.Errorf("Reason = %q, want end_turn", end.Reason)
	}
	if got := len(c.Turns()); got != 1 {
		t.Errorf("Turns = %d, want 1", got)
	}
}

func TestArchivedSessionRejectsTurn(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	s, _ := c.CreateSession(ctx, agent.CreateSessionInput{})
	if err := c.ArchiveSession(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunTurn(ctx, s.ID, agent.UserMessage{Text: "x"}); err == nil {
		t.Fatal("RunTurn on archived session succeeded")
	}
}

func TestUnknownSession(t *testing.T) {
	_, err := fake.New().GetSession(context.Background(), "nope")
	if !errors.Is(err, agent.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestAgentsAndEnvironments(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	if _, err := c.CreateEnvironment(ctx, agent.EnvironmentDef{Name: "assistant"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateEnvironment(ctx, agent.EnvironmentDef{Name: "assistant"}); err == nil {
		t.Error("duplicate environment name succeeded")
	}
	if _, ok, _ := c.FindEnvironmentByName(ctx, "assistant"); !ok {
		t.Error("FindEnvironmentByName did not find it")
	}

	ref, _ := c.CreateAgent(ctx, agent.AgentDef{Name: "assistant"})
	if same, _ := c.UpdateAgent(ctx, ref.ID, agent.AgentDef{Name: "assistant"}, 0); same != ref {
		t.Errorf("no-op UpdateAgent = %+v, want %+v", same, ref)
	}
	ref2, err := c.UpdateAgent(ctx, ref.ID, agent.AgentDef{Name: "assistant", System: "new"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ref2.ID != ref.ID || ref2.Version != ref.Version+1 {
		t.Errorf("UpdateAgent = %+v, want same ID and version %d", ref2, ref.Version+1)
	}
	if c.AgentCount() != 1 {
		t.Errorf("AgentCount = %d, want 1", c.AgentCount())
	}
}

func TestUpdateEnvironment(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	env, _ := c.CreateEnvironment(ctx, agent.EnvironmentDef{Name: "a"})
	if _, err := c.CreateEnvironment(ctx, agent.EnvironmentDef{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateEnvironment(ctx, env.ID, agent.EnvironmentDef{Name: "b"}); err == nil {
		t.Error("renaming onto an existing name succeeded")
	}
	got, err := c.UpdateEnvironment(ctx, env.ID, agent.EnvironmentDef{Name: "c"})
	if err != nil || got.ID != env.ID || got.Name != "c" {
		t.Fatalf("UpdateEnvironment = %+v, %v", got, err)
	}
	if found, ok, _ := c.FindEnvironmentByName(ctx, "c"); !ok || found.ID != env.ID {
		t.Errorf("FindEnvironmentByName(c) = %+v, %v", found, ok)
	}
	if _, ok, _ := c.FindEnvironmentByName(ctx, "a"); ok {
		t.Error("old name still found")
	}
	if _, err := c.UpdateEnvironment(ctx, "env_missing", agent.EnvironmentDef{Name: "x"}); !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("missing environment: err = %v, want ErrNotFound", err)
	}
}

func TestFindAgentByName(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	if _, ok, err := c.FindAgentByName(ctx, "a"); ok || err != nil {
		t.Errorf("empty: ok = %v, err = %v", ok, err)
	}
	ref, _ := c.CreateAgent(ctx, agent.AgentDef{Name: "a"})
	ref, _ = c.UpdateAgent(ctx, ref.ID, agent.AgentDef{Name: "a", Model: "m"}, 0)
	if got, ok, err := c.FindAgentByName(ctx, "a"); !ok || err != nil || got != ref {
		t.Errorf("FindAgentByName = %+v, %v, %v; want %+v", got, ok, err, ref)
	}
	_, _ = c.CreateAgent(ctx, agent.AgentDef{Name: "a"})
	if _, _, err := c.FindAgentByName(ctx, "a"); err == nil {
		t.Error("two agents with the same name: no error")
	}
}
