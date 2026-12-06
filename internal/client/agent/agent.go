// Package agent defines the interface to Managed Agents in the app's own terms.
//
// It must not import the SDK: the SDK-backed implementation lives in claude/,
// and an in-memory one for tests in fake/.
package agent

import (
	"context"
	"encoding/json"
	"errors"
)

var (
	ErrNotFound = errors.New("agent: not found")
	// ErrConflict is returned when an update was based on a version that is
	// no longer the current one: someone else changed the resource first.
	ErrConflict = errors.New("agent: changed by someone else")
)

type SessionID string

type AgentRef struct {
	ID      string
	Version int
}

type Client interface {
	CreateSession(ctx context.Context, in CreateSessionInput) (Session, error)
	GetSession(ctx context.Context, id SessionID) (Session, error)
	ArchiveSession(ctx context.Context, id SessionID) error
	// RunTurn hides "open the stream, then send, collect deltas, reconcile with
	// the final message, read the stop reason". The channel closes after
	// TurnEnded or StreamFailed, or when ctx is done.
	RunTurn(ctx context.Context, id SessionID, msg UserMessage) (<-chan Event, error)
	Interrupt(ctx context.Context, id SessionID) error
	ListEvents(ctx context.Context, id SessionID, cursor string) (Page[Event], error)
	// ListSessionResources returns what is mounted in the session.
	ListSessionResources(ctx context.Context, id SessionID) ([]SessionResource, error)
	// UpdateResourceToken replaces a repository resource's token on a
	// running session; that is all that can change once it is mounted.
	UpdateResourceToken(ctx context.Context, id SessionID, resourceID, token string) error
}

// RepoResource is a GitHub repository to clone into a new session. Its
// token never enters the sandbox: a proxy on the API's side adds it to git
// and GitHub API requests for the repository.
type RepoResource struct {
	// URL is https://github.com/owner/name.
	URL   string
	Token string
	// MountPath is empty for /workspace/<name>.
	MountPath string
	// Branch or Commit, or neither for the default branch.
	Branch, Commit string
}

type SessionResource struct {
	ID string
	// Type is "github_repository", "file" or "memory_store".
	Type string
	// URL is set for a repository.
	URL string
}

type CreateSessionInput struct {
	Agent         AgentRef
	EnvironmentID string
	MemoryStoreID string // empty for none
	// MemoryAccess defaults to ReadWrite.
	MemoryAccess MemoryAccess
	// MemoryInstructions tell the agent how to use the store in this
	// session, on top of the store's name and description.
	MemoryInstructions string
	Repositories       []RepoResource
	// VaultIDs are the vaults whose credentials the session may use.
	VaultIDs []string
	Metadata map[string]string
	Title    string
}

type SessionStatus string

const (
	StatusIdle         SessionStatus = "idle"
	StatusRunning      SessionStatus = "running"
	StatusRescheduling SessionStatus = "rescheduling"
	// StatusTerminated sessions accept no more turns.
	StatusTerminated SessionStatus = "terminated"
	StatusArchived   SessionStatus = "archived"
)

type Session struct {
	ID            SessionID
	Agent         AgentRef
	EnvironmentID string
	Status        SessionStatus
	Title         string
	Metadata      map[string]string
}

type UserMessage struct {
	Text string
}

// Page is the last page when NextCursor is empty.
type Page[T any] struct {
	Items      []T
	NextCursor string
}

type Environment struct {
	ID   string
	Name string
	// Config is as the API returned it; ParseNetworking reads the part sibot
	// edits.
	Config json.RawMessage
}

type EnvironmentDef struct {
	Name        string
	Description string
	Metadata    map[string]string
	// Config is passed to the API uninterpreted, since its shape may change during the beta.
	Config json.RawMessage
}

type AgentDef struct {
	Name        string
	Description string
	Metadata    map[string]string
	Model       string
	System      string
	Tools       []Tool
}

type Tool struct {
	Name string
	// Use AlwaysAllow: with no approval UI, an AlwaysAsk tool stalls the session forever.
	Permission ToolPermission
}

type ToolPermission string

const (
	AlwaysAllow ToolPermission = "always_allow"
	AlwaysAsk   ToolPermission = "always_ask"
)

// Event is a sealed sum type. Event types the adapter doesn't know arrive as
// Unknown instead of being dropped.
type Event interface{ isEvent() }

type TextDelta struct{ MessageID, Text string }

// MessageDone is authoritative: if the accumulated TextDeltas disagree with it, it wins.
type MessageDone struct{ MessageID, Text string }

type ToolUse struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type ToolResult struct {
	ToolUseID string
	IsError   bool
	Output    string
}

type TurnEnded struct {
	Reason StopReason
	Usage  Usage
}

// StreamFailed is the last event of a turn whose stream broke before
// TurnEnded. The turn may still be running on the server.
type StreamFailed struct{ Err error }

type Unknown struct {
	Type string
	Raw  json.RawMessage
}

func (TextDelta) isEvent()    {}
func (MessageDone) isEvent()  {}
func (ToolUse) isEvent()      {}
func (ToolResult) isEvent()   {}
func (TurnEnded) isEvent()    {}
func (StreamFailed) isEvent() {}
func (Unknown) isEvent()      {}

type StopReason string

const (
	EndTurn          StopReason = "end_turn"
	RequiresAction   StopReason = "requires_action"
	BudgetReached    StopReason = "budget_reached"
	Refusal          StopReason = "refusal"
	RetriesExhausted StopReason = "retries_exhausted"
	OtherReason      StopReason = "other"
)

// IsReply reports whether the turn's text should be posted as a reply.
// For any other reason the bot posts a warning instead.
func (r StopReason) IsReply() bool { return r == EndTurn }

type Usage struct {
	InputTokens  int
	OutputTokens int
}
