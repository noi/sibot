// Package fake is an in-memory agent.Client and agent.Resources, so tests
// of bot/, manage/ and the admin API run without an API key.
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
	_ agent.Client    = (*Client)(nil)
	_ agent.Resources = (*Client)(nil)
	_ agent.Vaults    = (*Client)(nil)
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
	inputs         map[agent.SessionID]agent.CreateSessionInput
	resources      map[agent.SessionID][]agent.SessionResource
	tokens         map[string]string            // by resource ID
	environments   map[string]agent.Environment // live ones, by name
	envDefs        map[string]agent.EnvironmentDef
	archivedEnvs   map[string]bool
	agents         map[string]agent.AgentDef
	versions       map[string]int
	history        map[string][]agent.AgentVersion // newest first
	archivedAgents map[string]bool
	stores         map[string]agent.MemoryStoreDef
	archivedStores map[string]bool
	memories       map[string][]agent.Memory
	vaults         map[string]*Vault
	// failCreate makes the next create of this kind (see FailNextCreate)
	// fail.
	failCreate map[string]error
}

func New() *Client {
	return &Client{
		sessions:       map[agent.SessionID]agent.Session{},
		events:         map[agent.SessionID][]agent.Event{},
		inputs:         map[agent.SessionID]agent.CreateSessionInput{},
		resources:      map[agent.SessionID][]agent.SessionResource{},
		tokens:         map[string]string{},
		environments:   map[string]agent.Environment{},
		envDefs:        map[string]agent.EnvironmentDef{},
		archivedEnvs:   map[string]bool{},
		agents:         map[string]agent.AgentDef{},
		versions:       map[string]int{},
		history:        map[string][]agent.AgentVersion{},
		archivedAgents: map[string]bool{},
		stores:         map[string]agent.MemoryStoreDef{},
		archivedStores: map[string]bool{},
		memories:       map[string][]agent.Memory{},
		vaults:         map[string]*Vault{},
		failCreate:     map[string]error{},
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
	c.inputs[s.ID] = in
	if in.MemoryStoreID != "" {
		c.resources[s.ID] = append(c.resources[s.ID], agent.SessionResource{ID: c.nextID("sesrsc"), Type: "memory_store"})
	}
	for _, r := range in.Repositories {
		id := c.nextID("sesrsc")
		c.resources[s.ID] = append(c.resources[s.ID], agent.SessionResource{ID: id, Type: "github_repository", URL: r.URL})
		c.tokens[id] = r.Token
	}
	return s, nil
}

func (c *Client) ListSessionResources(_ context.Context, id agent.SessionID) ([]agent.SessionResource, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[id]; !ok {
		return nil, fmt.Errorf("session %s: %w", id, agent.ErrNotFound)
	}
	return append([]agent.SessionResource(nil), c.resources[id]...), nil
}

func (c *Client) UpdateResourceToken(_ context.Context, id agent.SessionID, resourceID, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.resources[id] {
		if r.ID == resourceID && r.Type == "github_repository" {
			c.tokens[resourceID] = token
			return nil
		}
	}
	return fmt.Errorf("resource %s of session %s: %w", resourceID, id, agent.ErrNotFound)
}

// RepoTokens are the current tokens of the session's repositories, by URL.
func (c *Client) RepoTokens(id agent.SessionID) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{}
	for _, r := range c.resources[id] {
		if r.Type == "github_repository" {
			out[r.URL] = c.tokens[r.ID]
		}
	}
	return out
}

// SessionInput is what the session was created with.
func (c *Client) SessionInput(id agent.SessionID) agent.CreateSessionInput {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inputs[id]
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
	e, ok := c.environments[name]
	return e, ok, nil
}

// CreateEnvironment fails on a duplicate name, as the real API does (409).
func (c *Client) CreateEnvironment(_ context.Context, def agent.EnvironmentDef) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.takeFailure("environment"); err != nil {
		return agent.Environment{}, err
	}
	if _, ok := c.environments[def.Name]; ok {
		return agent.Environment{}, fmt.Errorf("environment %q already exists (409)", def.Name)
	}
	e := agent.Environment{ID: c.nextID("env"), Name: def.Name, Config: def.Config}
	c.environments[def.Name] = e
	c.envDefs[e.ID] = def
	return e, nil
}

func (c *Client) UpdateEnvironment(_ context.Context, id string, def agent.EnvironmentDef) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, e := range c.environments {
		if e.ID != id {
			continue
		}
		if other, ok := c.environments[def.Name]; ok && other.ID != id {
			return agent.Environment{}, fmt.Errorf("environment %q already exists (409)", def.Name)
		}
		delete(c.environments, name)
		e.Name = def.Name
		if len(def.Config) > 0 {
			e.Config = def.Config
		}
		c.environments[def.Name] = e
		c.envDefs[id] = def
		return e, nil
	}
	return agent.Environment{}, fmt.Errorf("environment %s: %w", id, agent.ErrNotFound)
}

func (c *Client) GetEnvironment(_ context.Context, id string) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.environments {
		if e.ID == id {
			return e, nil
		}
	}
	return agent.Environment{}, fmt.Errorf("environment %s: %w", id, agent.ErrNotFound)
}

// ArchiveEnvironment frees the name, as an archived environment doesn't
// show in the list.
func (c *Client) ArchiveEnvironment(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, e := range c.environments {
		if e.ID == id {
			delete(c.environments, name)
			c.archivedEnvs[id] = true
			return nil
		}
	}
	if c.archivedEnvs[id] {
		return nil
	}
	return fmt.Errorf("environment %s: %w", id, agent.ErrNotFound)
}

// EnvironmentDef is what the environment was last created or updated with.
func (c *Client) EnvironmentDef(id string) (agent.EnvironmentDef, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def, ok := c.envDefs[id]
	return def, ok
}

func (c *Client) EnvironmentArchived(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.archivedEnvs[id]
}

func (c *Client) FindAgentByName(_ context.Context, name string) (agent.AgentRef, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var found []agent.AgentRef
	for id, def := range c.agents {
		if def.Name == name && !c.archivedAgents[id] {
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
	if err := c.takeFailure("agent"); err != nil {
		return agent.AgentRef{}, err
	}
	id := c.nextID("agent")
	c.agents[id] = def
	c.versions[id] = 1
	c.history[id] = []agent.AgentVersion{toVersion(1, def)}
	return agent.AgentRef{ID: id, Version: 1}, nil
}

func (c *Client) UpdateAgent(_ context.Context, id string, def agent.AgentDef, base int) (agent.AgentRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, ok := c.agents[id]
	if !ok {
		return agent.AgentRef{}, fmt.Errorf("agent %s: %w", id, agent.ErrNotFound)
	}
	if base > 0 && base != c.versions[id] {
		return agent.AgentRef{}, fmt.Errorf("agent %s is at version %d, not %d: %w", id, c.versions[id], base, agent.ErrConflict)
	}
	// Like the API, an update that changes nothing makes no new version.
	if reflect.DeepEqual(cur, def) {
		return agent.AgentRef{ID: id, Version: c.versions[id]}, nil
	}
	return c.newVersionLocked(id, def), nil
}

func (c *Client) newVersionLocked(id string, def agent.AgentDef) agent.AgentRef {
	c.agents[id] = def
	c.versions[id]++
	c.history[id] = append([]agent.AgentVersion{toVersion(c.versions[id], def)}, c.history[id]...)
	return agent.AgentRef{ID: id, Version: c.versions[id]}
}

// EditOutside makes a new version of the agent as someone editing it in the
// Console would.
func (c *Client) EditOutside(id string, edit func(*agent.AgentDef)) agent.AgentRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	def := c.agents[id]
	def.Tools = append([]agent.Tool(nil), def.Tools...)
	edit(&def)
	return c.newVersionLocked(id, def)
}

func toVersion(v int, def agent.AgentDef) agent.AgentVersion {
	out := agent.AgentVersion{Version: v, Model: def.Model, System: def.System}
	for _, t := range def.Tools {
		out.Tools = append(out.Tools, t.Name)
	}
	return out
}

func (c *Client) ListAgentVersions(_ context.Context, id string) ([]agent.AgentVersion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.history[id]
	if !ok {
		return nil, fmt.Errorf("agent %s: %w", id, agent.ErrNotFound)
	}
	return append([]agent.AgentVersion(nil), h...), nil
}

func (c *Client) ArchiveAgent(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.agents[id]; !ok {
		return fmt.Errorf("agent %s: %w", id, agent.ErrNotFound)
	}
	c.archivedAgents[id] = true
	return nil
}

func (c *Client) AgentArchived(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.archivedAgents[id]
}

func (c *Client) FindMemoryStoreByName(_ context.Context, name string) (agent.MemoryStore, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, def := range c.stores {
		if def.Name == name && !c.archivedStores[id] {
			return agent.MemoryStore{ID: id, Name: name}, true, nil
		}
	}
	return agent.MemoryStore{}, false, nil
}

func (c *Client) CreateMemoryStore(_ context.Context, def agent.MemoryStoreDef) (agent.MemoryStore, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.takeFailure("memory store"); err != nil {
		return agent.MemoryStore{}, err
	}
	id := c.nextID("memstore")
	c.stores[id] = def
	return agent.MemoryStore{ID: id, Name: def.Name}, nil
}

func (c *Client) ArchiveMemoryStore(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.stores[id]; !ok {
		return fmt.Errorf("memory store %s: %w", id, agent.ErrNotFound)
	}
	c.archivedStores[id] = true
	return nil
}

func (c *Client) DeleteMemoryStore(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.stores[id]; !ok {
		return fmt.Errorf("memory store %s: %w", id, agent.ErrNotFound)
	}
	delete(c.stores, id)
	delete(c.memories, id)
	return nil
}

func (c *Client) ListMemories(_ context.Context, storeID string) ([]agent.Memory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.stores[storeID]; !ok {
		return nil, fmt.Errorf("memory store %s: %w", storeID, agent.ErrNotFound)
	}
	return append([]agent.Memory(nil), c.memories[storeID]...), nil
}

// SetMemories sets what ListMemories returns for the store.
func (c *Client) SetMemories(storeID string, ms []agent.Memory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memories[storeID] = ms
}

// MemoryStore reports the store's definition and whether it is archived;
// ok is false once it is deleted.
func (c *Client) MemoryStore(id string) (def agent.MemoryStoreDef, archived, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def, ok = c.stores[id]
	return def, c.archivedStores[id], ok
}

// FailNextCreate makes the next create of kind ("environment", "agent",
// "memory store", "vault" or "credential") fail with err.
func (c *Client) FailNextCreate(kind string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failCreate[kind] = err
}

func (c *Client) takeFailure(kind string) error {
	err := c.failCreate[kind]
	delete(c.failCreate, kind)
	return err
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

// Agent returns the definition the agent's latest version was made from.
func (c *Client) Agent(id string) (agent.AgentDef, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def, ok := c.agents[id]
	return def, c.versions[id], ok
}

// EnvironmentCount lets tests catch duplicate environments.
func (c *Client) EnvironmentCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.environments)
}

// AgentCount lets tests catch duplicate agents.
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
