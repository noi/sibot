// Package agent は Managed Agents を呼ぶ層のインターフェースと自前の型を定義する。
//
// このパッケージは SDK を import しない。SDK を使った実装は anthropic/ に、
// テスト用のメモリ上の実装は fake/ に置く。
package agent

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrNotFound は指定したセッションなどが存在しないときに返す。
var ErrNotFound = errors.New("agent: not found")

type SessionID string

// AgentRef はエージェントの特定のバージョンを指す。
type AgentRef struct {
	ID      string
	Version int
}

// Client はボットが毎ターン使う操作。
type Client interface {
	CreateSession(ctx context.Context, in CreateSessionInput) (Session, error)
	GetSession(ctx context.Context, id SessionID) (Session, error)
	ArchiveSession(ctx context.Context, id SessionID) error
	// RunTurn はメッセージを1つ送り、そのターンのイベントを流す。
	// 「ストリームを開く→送る→断片を受ける→確定版と突き合わせる→終了理由を読む」をこの中に隠す。
	// チャネルは TurnEnded を送った後、またはエラーで閉じる。
	RunTurn(ctx context.Context, id SessionID, msg UserMessage) (<-chan Event, error)
	Interrupt(ctx context.Context, id SessionID) error
	ListEvents(ctx context.Context, id SessionID, cursor string) (Page[Event], error)
}

// Provisioner は sibot provision だけが使う操作。
type Provisioner interface {
	FindEnvironmentByName(ctx context.Context, name string) (Environment, bool, error)
	CreateEnvironment(ctx context.Context, def EnvironmentDef) (Environment, error)
	CreateAgent(ctx context.Context, def AgentDef) (AgentRef, error)
	// UpdateAgent は新しいバージョンを作り、その参照を返す。
	UpdateAgent(ctx context.Context, id string, def AgentDef) (AgentRef, error)
}

type CreateSessionInput struct {
	Agent         AgentRef
	EnvironmentID string
	MemoryStoreID string // 空ならなし
	Metadata      map[string]string
	Title         string
}

type SessionStatus string

const (
	StatusIdle     SessionStatus = "idle"
	StatusRunning  SessionStatus = "running"
	StatusArchived SessionStatus = "archived"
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

// Page は一覧系の戻り値。NextCursor が空なら最後のページ。
type Page[T any] struct {
	Items      []T
	NextCursor string
}

type Environment struct {
	ID   string
	Name string
}

// EnvironmentDef は environments/*.yaml から読んだ環境の定義。
type EnvironmentDef struct {
	Name string
	// Config は API に渡す環境設定の本体。形が beta の間に変わりうるので、
	// ここでは解釈せずにそのまま運ぶ。
	Config json.RawMessage
}

// AgentDef は agents/*.md から読んだエージェントの定義。
type AgentDef struct {
	Name   string
	Model  string
	System string // システムプロンプト（md の本文）
	Tools  []Tool
}

type Tool struct {
	Name string
	// Permission は常に always_allow にする想定（承認画面がないため）。
	Permission ToolPermission
}

type ToolPermission string

const (
	AlwaysAllow ToolPermission = "always_allow"
	AlwaysAsk   ToolPermission = "always_ask"
)

// Event はターン中に届くイベント。知らないものは Unknown で返し、落とさない。
type Event interface{ isEvent() }

// TextDelta は逐次表示用の断片。
type TextDelta struct{ MessageID, Text string }

// MessageDone は確定した本文。TextDelta と食い違ったらこちらが正。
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

type Unknown struct {
	Type string
	Raw  json.RawMessage
}

func (TextDelta) isEvent()   {}
func (MessageDone) isEvent() {}
func (ToolUse) isEvent()     {}
func (ToolResult) isEvent()  {}
func (TurnEnded) isEvent()   {}
func (Unknown) isEvent()     {}

type StopReason string

const (
	EndTurn          StopReason = "end_turn"
	RequiresAction   StopReason = "requires_action"
	BudgetReached    StopReason = "budget_reached"
	Refusal          StopReason = "refusal"
	RetriesExhausted StopReason = "retries_exhausted"
	OtherReason      StopReason = "other"
)

// IsReply は、この終了理由のときに返信として投稿してよいかを返す。
// それ以外の理由では警告を投稿する。
func (r StopReason) IsReply() bool { return r == EndTurn }

type Usage struct {
	InputTokens  int
	OutputTokens int
}
