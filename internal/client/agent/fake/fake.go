// Package fake は agent.Client と agent.Provisioner のメモリ上の実装。
// bot/ や provision/ のテストで、API キーなしに使う。
package fake

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/noi/sibot/internal/client/agent"
)

var (
	_ agent.Client      = (*Client)(nil)
	_ agent.Provisioner = (*Client)(nil)
)

// Responder は1ターン分のイベントを返す。nil なら Echo を使う。
type Responder func(id agent.SessionID, msg agent.UserMessage) []agent.Event

// Echo は受け取った本文をそのまま返すターンを作る。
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

	mu           sync.Mutex
	seq          int
	sessions     map[agent.SessionID]agent.Session
	events       map[agent.SessionID][]agent.Event
	turns        []Turn
	interrupts   []agent.SessionID
	environments map[string]agent.Environment // 名前で引く
	agents       map[string]agent.AgentDef    // ID → 最新の定義
	versions     map[string]int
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
	if s.Status == agent.StatusArchived {
		c.mu.Unlock()
		return nil, fmt.Errorf("session %s is archived", id)
	}
	c.turns = append(c.turns, Turn{Session: id, Message: msg})
	respond := c.Respond
	if respond == nil {
		respond = Echo
	}
	evs := respond(id, msg)
	c.events[id] = append(c.events[id], evs...)
	c.mu.Unlock()

	ch := make(chan agent.Event)
	go func() {
		defer close(ch)
		for _, ev := range evs {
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

// ListEvents はページ分けせず、そのセッションの全イベントを1ページで返す。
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

// CreateEnvironment は本物と同じく、同じ名前があると失敗する。
func (c *Client) CreateEnvironment(_ context.Context, def agent.EnvironmentDef) (agent.Environment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.environments[def.Name]; ok {
		return agent.Environment{}, fmt.Errorf("environment %q already exists (409)", def.Name)
	}
	e := agent.Environment{ID: c.nextID("env"), Name: def.Name}
	c.environments[def.Name] = e
	return e, nil
}

func (c *Client) CreateAgent(_ context.Context, def agent.AgentDef) (agent.AgentRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextID("agent")
	c.agents[id] = def
	c.versions[id] = 1
	return agent.AgentRef{ID: id, Version: 1}, nil
}

func (c *Client) UpdateAgent(_ context.Context, id string, def agent.AgentDef) (agent.AgentRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.agents[id]; !ok {
		return agent.AgentRef{}, fmt.Errorf("agent %s: %w", id, agent.ErrNotFound)
	}
	c.agents[id] = def
	c.versions[id]++
	return agent.AgentRef{ID: id, Version: c.versions[id]}, nil
}

// Turns は送られたメッセージを順に返す。
func (c *Client) Turns() []Turn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Turn(nil), c.turns...)
}

// Interrupts は Interrupt されたセッションを順に返す。
func (c *Client) Interrupts() []agent.SessionID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]agent.SessionID(nil), c.interrupts...)
}

// AgentCount は作られたエージェントの数を返す（重複作成の検出用）。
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
