# sibot

sibot = **S**lack **I**ntelligence **Bot**。Slack から Claude Managed Agents と会話するボット。

ボットをメンションするとスレッドでセッションが始まり、同じスレッドでの返信は同じセッションの続きになる（1スレッド1セッション）。

## 構成

```
cmd/sibot/              サブコマンド: run / provision
internal/client/agent/  Managed Agents のインターフェースと自前の型（SDK を import しない）
  anthropic/            実装。anthropic-sdk-go を使ってよいのはここだけ
  fake/                 テスト用のメモリ上の実装
internal/client/chat/   チャットのインターフェースと自前の型
  slack/                実装。slack-go/slack を使ってよいのはここだけ
  fake/
```

SDK の import はアダプタ以外では `.golangci.yml` の depguard で禁止している。

## 開発

```sh
go test ./...
golangci-lint run
```
