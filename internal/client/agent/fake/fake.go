// Package fake is an in-memory agent.Client and agent.Provisioner, so tests
// of bot/ and provision/ run without an API key.
package fake

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"sync"

	"github.com/noi/sibot/internal/client/agent"
)

var (
	_ agent.Client      = (*Client)(nil)
	_ agent.Provisioner = (*Client)(nil)
)

// Responder scripts one turn. A nil Responder means Echo. It runs inside
// RunTurn without the client's lock held, so it may block to hold a turn open.
type Responder func(id agent.SessionID, msg agent.UserMessage) []agent.Event

func Echo(_ agent.SessionID, msg agent.UserMessage) []agent.Event {
	return []agent.Event{
		agent.TextDelta{MessageID: "m", Text: msg.Text},
		agent.MessageDone{MessageID: "m", Text: msg.Text},
		agent.TurnEnded{Reason: agent.EndTurn},
	}
}

type Turn struct {
	Session agent.SessionID
	Message agent.UserMessage
}

type Client struct {
	Respond Responder

	mu             sync.Mutex
	seq            int
	sessions       map[agent.SessionID]agent.Session
	events         map[agent.SessionID][]agent.Event
	turns          []Turn
	interrupts     []agent.SessionID
	environments   map[string]agent.Environment // by name
	agents         map[string]agent.AgentDef
	versions       map[string]int
	provisionCalls []string
}

func New() *Client {
	return &Client{
		sessions:     map[agent.SessionID]agent.Session{},
		events:       map[agent.SessionID][]agent.Event{},
		environments: map[string]agent.Environment{},
		agents:       map[string]agent.AgentDef{},
		versions:     map[string]int{},
	}
}

func (c *Client) nextID(prefix string) string {
	c.seq++
	return prefix + "_" + strconv.Itoa(c.seq)
}

func (c *Client) CreateSession(_ context.Context, in agent.CreateSessionInput) (agent.Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := agent.Session{
		ID:            agent.SessionID(c.nextID("sess")),
		Agent:         in.Agent,
		EnvironmentID: in.EnvironmentID,
		Status:        agent.StatusIdle,
		Title:         in.Title,
		Metadata:      cloneMap(in.Metadata),
	}
	c.sessions[s.ID] = s
	return s, nil
}

func (c *Client) GetSession(_ context.Context, id agent.SessionID) (agent.Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[id]
	if !ok {
		return agent.Session{}, fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	return s, nil
}

func (c *Client) ArchiveSession(_ context.Context, id agent.SessionID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[id]
	if !ok {
		return fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	s.Status = agent.StatusArchived
	c.sessions[id] = s
	return nil
}

func (c *Client) RunTurn(ctx context.Context, id agent.SessionID, msg agent.UserMessage) (<-chan agent.Event, error) {
	c.mu.Lock()
	s, ok := c.sessions[id]
	if !ok {
		c.mu.Unlock()
		return nil, fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	if s.Status == agent.StatusArchived || s.Status == agent.StatusTerminated {
		c.mu.Unlock()
		return nil, fmt.Errorf("session %s is %s", id, s.Status)
	}
	c.turns = append(c.turns, Turn{Session: id, Message: msg})
	respond := c.Respond
	if respond == nil {
		respond = Echo
	}
	c.mu.Unlock()

	// Unlocked, so a Responder can block to hold a turn open.
	evs := respond(id, msg)
	c.mu.Lock()
	c.events[id] = append(c.events[id], evs...)
	c.mu.Unlock()

	ch := make(chan agent.Event)
	go func() {
		defer close(ch)
		for _, ev := range evs {
			// Checked first: select picks at random when both cases are ready.
			if ctx.Err() != nil {
				return
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func (c *Client) Interrupt(_ context.Context, id agent.SessionID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[id]; !ok {
		return fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	c.interrupts = append(c.interrupts, id)
	return nil
}

// ListEvents returns every event in a single page.
func (c *Client) ListEvents(_ context.Context, id agent.SessionID, _ string) (agent.Page[agent.Event], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[id]; !ok {
		return agent.Page[agent.Event]{}, fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	return agent.Page[agent.Event]{Items: append([]agent.Event(nil), c.events[id]...)}, nil
}

func (c *Client) FindEnvironmentByName(_ context.Context, name string) (agent.Environment, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "FindEnvironmentByName")
	e, ok := c.environments[name]
	return e, ok, nil
}

// CreateEnvironment fails on a duplicate name, as the real API does (409).
func (c *Client) CreateEnvironment(_ context.Context, def agent.EnvironmentDef) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "CreateEnvironment")
	if _, ok := c.environments[def.Name]; ok {
		return agent.Environment{}, fmt.Errorf("environment %q already exists (409)", def.Name)
	}
	e := agent.Environment{ID: c.nextID("env"), Name: def.Name}
	c.environments[def.Name] = e
	return e, nil
}

func (c *Client) UpdateEnvironment(_ context.Context, id string, def agent.EnvironmentDef) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "UpdateEnvironment")
	for name, e := range c.environments {
		if e.ID != id {
			continue
		}
		if other, ok := c.environments[def.Name]; ok && other.ID != id {
			return agent.Environment{}, fmt.Errorf("environment %q already exists (409)", def.Name)
		}
		delete(c.environments, name)
		e.Name = def.Name
		c.environments[def.Name] = e
		return e, nil
	}
	return agent.Environment{}, fmt.Errorf("environment %s: %w", id, agent.ErrNotFound)
}

func (c *Client) FindAgentByName(_ context.Context, name string) (agent.AgentRef, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "FindAgentByName")
	var found []agent.AgentRef
	for id, def := range c.agents {
		if def.Name == name {
			found = append(found, agent.AgentRef{ID: id, Version: c.versions[id]})
		}
	}
	switch len(found) {
	case 0:
		return agent.AgentRef{}, false, nil
	case 1:
		return found[0], true, nil
	default:
		return agent.AgentRef{}, false, fmt.Errorf("%d agents named %q", len(found), name)
	}
}

func (c *Client) CreateAgent(_ context.Context, def agent.AgentDef) (agent.AgentRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "CreateAgent")
	id := c.nextID("agent")
	c.agents[id] = def
	c.versions[id] = 1
	return agent.AgentRef{ID: id, Version: 1}, nil
}

func (c *Client) UpdateAgent(_ context.Context, id string, def agent.AgentDef) (agent.AgentRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.provisionCalls = append(c.provisionCalls, "UpdateAgent")
	cur, ok := c.agents[id]
	if !ok {
		return agent.AgentRef{}, fmt.Errorf("agent %s: %w", id, agent.ErrNotFound)
	}
	// Like the API, an update that changes nothing makes no new version.
	if reflect.DeepEqual(cur, def) {
		return agent.AgentRef{ID: id, Version: c.versions[id]}, nil
	}
	c.agents[id] = def
	c.versions[id]++
	return agent.AgentRef{ID: id, Version: c.versions[id]}, nil
}

// SetSessionStatus changes a session's status as the server would, e.g. to
// StatusTerminated.
func (c *Client) SetSessionStatus(id agent.SessionID, status agent.SessionStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sessions[id]; ok {
		s.Status = status
		c.sessions[id] = s
	}
}

func (c *Client) Turns() []Turn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Turn(nil), c.turns...)
}

func (c *Client) Interrupts() []agent.SessionID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]agent.SessionID(nil), c.interrupts...)
}

// ProvisionCalls lists the Provisioner methods called so far, in order, so
// tests can check that an unchanged definition costs no API calls.
func (c *Client) ProvisionCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.provisionCalls...)
}

// Agent returns the definition the agent's latest version was made from.
func (c *Client) Agent(id string) (agent.AgentDef, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def, ok := c.agents[id]
	return def, c.versions[id], ok
}

// EnvironmentCount lets provision tests catch duplicate environments.
func (c *Client) EnvironmentCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.environments)
}

// AgentCount lets provision tests catch duplicate agents.
func (c *Client) AgentCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.agents)
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
