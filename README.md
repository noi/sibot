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
internal/provision/     reads the definition files and creates or updates the agent and environment
internal/config/        config.yaml
agents/assistant.md     the agent: settings in the front matter, system prompt in the body
environments/assistant.yaml
```

The depguard rules in `.golangci.yml` enforce the import restrictions, including keeping `database/sql` and the SQLite driver inside `internal/store`.

## Provisioning the agent

`sibot provision` creates the agent and environment from `agents/assistant.md` and `environments/assistant.yaml` and records their IDs in the database. `sibot run` only reads those IDs and stops with "run `sibot provision` first" when there are none. Run provision again after editing either file:

```sh
ANTHROPIC_API_KEY=sk-ant-... go run ./cmd/sibot provision
```

- It stores a hash of each parsed definition and calls the API only for the side that changed. A changed agent gets a new version (`UpdateAgent`); a changed environment is updated in place and keeps its ID. Comments and formatting don't count as changes.
- On an update the API keeps environment config fields that the request leaves out, so deleting a key from `environments/assistant.yaml` doesn't reset it. Set the value explicitly instead.
- Without a record in the database (first run, or the database was deleted), it looks the agent and environment up by the `name` in the files and adopts them rather than creating duplicates. It fails if two live agents share the name; archive the extra one in the Console.
- Every tool listed in the agent's front matter runs with `always_allow`: sibot has no approval UI, and a tool waiting for approval would stall the session.

### Configuration

`config.yaml` is optional; `-config path` picks another file. Relative paths in it, and the `agents/` and `environments/` directories, are resolved against the file's directory.

```yaml
db_path: sibot.db   # SQLite database (default sibot.db)
agent: assistant    # uses agents/<agent>.md and environments/<agent>.yaml (default assistant)
```

Secrets come only from the environment: `ANTHROPIC_API_KEY`, and later `SLACK_BOT_TOKEN` and `SLACK_APP_TOKEN`.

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
