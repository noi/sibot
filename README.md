# sibot

sibot = **S**lack **I**ntelligence **Bot**: a Slack bot that talks to Claude Managed Agents.

Mention the bot to start a session in a thread; later mentions in that thread continue the same session (one session per thread). The bot answers only when mentioned, but it reads the thread, so a mention can refer to what others wrote there, and it reads the Slack messages a mention links to.

## Layout

```
cmd/sibot/              subcommands: run / provision
internal/client/agent/  Managed Agents interface and types (no SDK import)
  claude/               implementation; the only place allowed to import anthropic-sdk-go
  fake/                 in-memory implementation for tests
internal/client/chat/   chat interface and types
  slack/                implementation; the only place allowed to import slack-go/slack
  fake/
internal/bot/           thread mode: mention → session → streamed reply; idle archive
internal/fleet/         runs every enabled bot in the database, each on its own Slack connection
internal/manage/        creates, edits and deletes bots with their agent, environment and memory store
internal/store/         SQLite state: bots, thread ⇄ session, seen event IDs, provision results
internal/secret/        seals the credentials kept in the database with the master key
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

`config.yaml` is optional; `-config path` picks another file. Relative paths in it, and the `agents/` and `environments/` directories, are resolved against the file's directory. Unknown keys are errors.

```yaml
db_path: sibot.db   # SQLite database (default sibot.db)
agent: assistant    # uses agents/<agent>.md and environments/<agent>.yaml (default assistant)

# The only channels the bot answers in. Empty or missing: it answers no one.
allowed_channels:
  - id: C0123456789
    mode: thread    # one session per thread; the only mode so far (default)
# Empty or missing: everyone who can post in an allowed channel.
allowed_users: [U0123456789]
# A thread this long without messages has its session archived (default 72h).
thread_idle_archive: 72h
```

Secrets come only from the environment: `ANTHROPIC_API_KEY`, `SLACK_BOT_TOKEN` and `SLACK_APP_TOKEN`.

## Master key

The credentials sibot keeps in its database (Slack tokens, GitHub App private keys) are sealed with AES-256-GCM under a master key that lives outside the database, so a copy of the database alone doesn't give them away. Each sealed value is bound to its bot and field, and carries the key's ID.

sibot never makes the key itself: on a host whose disk doesn't survive a restart, a key made at startup would replace the old one and leave every stored credential unreadable. Make one once and keep it:

```sh
go run ./cmd/sibot keygen -o ~/.config/sibot/master.key   # a new file, mode 0600; never overwrites
```

Pass it as a file with `SIBOT_MASTER_KEY_FILE` (systemd `LoadCredential`, Docker and Kubernetes secrets are files), or, where a file can't be mounted, the key itself in `SIBOT_MASTER_KEY`. Setting both is an error. `sibot keygen` without `-o` prints a key instead.

## Running the bot

```sh
export ANTHROPIC_API_KEY=sk-ant-... SLACK_BOT_TOKEN=xoxb-... SLACK_APP_TOKEN=xapp-...
go run ./cmd/sibot run
```

It stops on SIGINT or SIGTERM, after telling the threads with an unfinished turn that the answer was cut off.

How thread mode behaves:

- A mention in an allowed channel, from an allowed user, starts a session for the thread (the mention's own thread if it is a root message), and later mentions in the thread continue it. Messages from other channels and users are ignored without a reply.
- Replies without a mention are never answered and start nothing. When the bot is next mentioned in the thread, it reads the thread with `conversations.replies` and sends the agent the messages posted since its last turn there, from anyone, marked as context apart from the mention it answers. A session's first turn gets the whole thread, the bot's own earlier posts included. At most the newest 50 messages and 16,000 characters go along; the agent is told how many were left out. If the thread can't be read, the turn goes ahead with the mention alone and the footer says so. A mention that starts a thread gets no thread context: other messages in the channel aren't read, except the ones a mention links to (below).
- A mention can link to Slack messages elsewhere (Copy link on a message). The bot reads each linked message, or its whole thread when the link is to a thread's root or a reply in one, and sends it to the agent marked with where it came from. It reads a link only when the person who posted it and the bot are both members of the linked channel, and the link is to the same workspace. That channel doesn't have to be in `allowed_channels`: answering there and reading from there are separate. DMs and group DMs are never read, and nor are links in messages that don't mention the bot. A link that isn't read reaches the agent as a note saying why, so it can tell the person; when the person isn't in the channel, or the bot can't see it, the note only says the bot reads channels both are members of. At most 3 links per turn are read (the same link twice counts once), each up to 30 messages and 8,000 characters: a long thread keeps its root and newest replies.
- The reply is posted at once with a "Thinking…" footer and edited as the agent writes. Edits go out at most once every 1.2 s across the whole bot, which keeps `chat.update` under its Tier 3 limit; the newest text is sent, so nothing is lost by skipping edits.
- Only a turn that ends with `end_turn` is posted as an answer, with the token usage in the footer. Any other end (`requires_action`, `budget_reached`, `refusal`, `retries_exhausted`, a lost stream) replaces the text with a warning.
- Mentions that arrive while a turn is running wait and go to the agent together as the next turn.
- Each message reaches the agent wrapped in `<slack_message user_id="…" user_name="…" ts="…">`; context messages also carry `context="true"`, linked ones `linked="true"`, and the bot's own posts `from_you="true"`. A link's messages are wrapped together in `<slack_link url="…" channel_id="…" ts="…">`, with `thread="true"` for a thread and `omitted="N"` when replies were left out. Text that looks like a `slack_message` or `slack_link` tag inside a message is escaped, so a message can't close its own tag.
- After `thread_idle_archive` without a turn the session is archived. The next mention in that thread starts a new session, which gets the thread's messages but not the old session's work (files, tool results). The same happens when the API ends a session (`terminated`); if that's noticed when sending, the bot moves to a new session right away.
- Slack event IDs are remembered for 48 hours so a redelivered event isn't answered twice.

## Slack app setup

Create the app in a sandbox workspace, not your company's. sibot receives events over Socket Mode, so it needs no public URL.

1. **Socket Mode**: turn it on, and create an App-Level Token with the `connections:write` scope (Basic Information → App-Level Tokens). This is `SLACK_APP_TOKEN` (`xapp-…`).
2. **Bot token scopes** (OAuth & Permissions → Scopes → Bot Token Scopes):
   - `app_mentions:read`: receive mentions
   - `chat:write`: post and update replies
   - `users:read`: look up who wrote a message
   - `channels:history`: read the thread when mentioned (`conversations.replies`), and linked messages (`conversations.history`), in public channels (`groups:history` for private ones)
   - `channels:read`: check a linked channel before reading it: whether the bot is in it and which workspace it belongs to (`conversations.info`), and whether the person who posted the link is a member (`conversations.members`), in public channels (`groups:read` for private ones)

   Install the app to get `SLACK_BOT_TOKEN` (`xoxb-…`). Reinstall after changing scopes.

   `conversations.replies`, `conversations.history` and `conversations.info` are Tier 3 methods for an app installed in its own workspace, `conversations.members` Tier 4. Slack limits the history methods much more tightly for apps distributed outside the Marketplace; sibot isn't meant to be distributed that way. The membership check pages through the linked channel's members and stops at the poster, so it costs one call per 1,000 members; a channel of over 20,000 is treated as one the poster isn't in. The bot doesn't ask for any `im:` or `mpim:` scope, so it can't look at DMs or group DMs.
3. **Event subscriptions** (Event Subscriptions → Subscribe to bot events): `app_mention` only. The bot doesn't need the `message.*` events: it reads a thread when it's mentioned. If an older setup subscribed to `message.channels` / `message.groups` / `message.im`, remove them; the bot drops those events, but Slack keeps sending them.
4. Invite the bot to each channel it should answer in (`/invite @sibot`).

Scopes and event subscriptions are configured separately: a scope only allows an event, it doesn't subscribe to it, and without the subscription Slack sends nothing. Likewise the two tokens come from different pages and aren't interchangeable; sibot checks their prefixes on startup.

The bot answers only mentions in channels, in a thread too, and doesn't answer DMs. It ignores messages from bots (including its own), edits and deletions. It isn't subscribed to channel message events; when mentioned it reads the thread with `conversations.replies`, which is why it still needs `channels:history` / `groups:history`.

## Development

```sh
go test ./...
golangci-lint run
```
