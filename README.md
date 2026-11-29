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
internal/store/         SQLite state: thread ⇄ session, seen event IDs, provision results
```

The depguard rules in `.golangci.yml` enforce the import restrictions, including keeping `database/sql` and the SQLite driver inside `internal/store`.

## Slack app setup

Create the app in a sandbox workspace, not your company's. sibot receives events over Socket Mode, so it needs no public URL.

1. **Socket Mode**: turn it on, and create an App-Level Token with the `connections:write` scope (Basic Information → App-Level Tokens). This is `SLACK_APP_TOKEN` (`xapp-…`).
2. **Bot token scopes** (OAuth & Permissions → Scopes → Bot Token Scopes):
   - `app_mentions:read`: receive mentions
   - `chat:write`: post and update replies
   - `users:read`: look up who wrote a message
   - `channels:history`: receive thread replies in public channels (`groups:history` for private ones)

   Install the app to get `SLACK_BOT_TOKEN` (`xoxb-…`). Reinstall after changing scopes.
3. **Event subscriptions** (Event Subscriptions → Subscribe to bot events): `app_mention` and `message.channels` (`message.groups` for private channels).
4. Invite the bot to each channel it should answer in (`/invite @sibot`).

Scopes and event subscriptions are configured separately: a scope only allows an event, it doesn't subscribe to it, and without the subscription Slack sends nothing. Likewise the two tokens come from different pages and aren't interchangeable; sibot checks their prefixes on startup.

The bot answers mentions, and replies without a mention in threads it is already part of. It ignores messages from bots (including its own), edits and deletions. DMs aren't supported yet.

## Development

```sh
go test ./...
golangci-lint run
```
