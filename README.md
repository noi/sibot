# sibot

sibot = **S**lack **I**ntelligence **Bot**: a Slack bot that talks to Claude Managed Agents.

Mention the bot to start a session in a thread; replies in that thread continue the same session (one session per thread).

## Layout

```
cmd/sibot/              subcommands: run / provision
internal/client/agent/  Managed Agents interface and types (no SDK import)
  claude/               implementation; the only place allowed to import anthropic-sdk-go
  fake/                 in-memory implementation for tests
internal/client/chat/   chat interface and types
  slack/                implementation; the only place allowed to import slack-go/slack
  fake/
```

The depguard rule in `.golangci.yml` enforces the import restriction.

## Development

```sh
go test ./...
golangci-lint run
```
