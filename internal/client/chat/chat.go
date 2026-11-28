// Package chat はチャットサービス（Slack）を呼ぶ層のインターフェースと自前の型を定義する。
//
// このパッケージは SDK を import しない。slack-go を使った実装は slack/ に、
// テスト用のメモリ上の実装は fake/ に置く。
package chat

import "context"

type MessageRef struct{ ChannelID, TS string }

// Inbound はボットに届いたメッセージ。ThreadTS が空ならスレッドの親メッセージ。
type Inbound struct{ EventID, TeamID, ChannelID, ThreadTS, TS, UserID, Text string }

// RootTS は、このメッセージが属するスレッドの親の TS を返す。
func (m Inbound) RootTS() string {
	if m.ThreadTS != "" {
		return m.ThreadTS
	}
	return m.TS
}

// Handler は受信したメッセージを処理する。実装は呼び出し元をすぐ返すことを期待してよい
// （Slack への応答期限があるため、重い処理は Client 側が goroutine に回す）。
type Handler func(ctx context.Context, m Inbound)

type Client interface {
	// Run は ctx が終わるまでメッセージを受信し、h に渡す。Socket Mode か Events API かは実装しだい。
	Run(ctx context.Context, h Handler) error
	Post(ctx context.Context, channelID, threadTS string, c Content) (MessageRef, error)
	Update(ctx context.Context, ref MessageRef, c Content) error
	UserInfo(ctx context.Context, userID string) (User, error)
}

type Content struct {
	Markdown string // 標準の Markdown。mrkdwn への変換は実装側で行う
	Footer   string // 「考え中…」や Console のトレースへのリンク
}

type User struct {
	ID          string
	Name        string
	DisplayName string
	IsBot       bool
}
