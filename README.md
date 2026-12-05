# sibot

sibot = **S**lack **I**ntelligence **Bot**: Slack bots that talk to Claude Managed Agents.

One sibot runs any number of bots, in one process or as a bot service and an admin service; on Google Cloud the bot service runs on Cloud Run and the admin UI on your own machine. Each bot is its own Slack app, with its own Claude agent, environment and memory store, and is set up in the admin UI that sibot serves.

Mention a bot to start a session in a thread; later mentions in that thread continue the same session (one session per thread). The bot answers only when mentioned, but it reads the thread, so a mention can refer to what others wrote there, and it reads the Slack messages a mention links to.

## Layout

```
cmd/sibot/              subcommands: run / bot / admin / keygen
internal/admin/         the admin API and UI (HTTP: loopback only, or optionally behind IAP on Cloud Run)
internal/fleet/         runs every enabled bot in the database, each on its own Slack connection, following the store
internal/manage/        creates, edits and deletes bots with their agent, environment and memory store
  prompts/              the default prompt and sibot's fixed part of every system prompt
internal/bot/           thread mode: mention → session → streamed reply; idle archive
internal/store/         what sibot keeps (bots, sealed tokens, thread ⇄ session, seen event IDs), as interfaces
  sqlite/               SQLite implementation, for one machine and for tests
  firestore/            Cloud Firestore implementation, for Cloud Run; the only place allowed to import its client
  storetest/            conformance suite every implementation must pass
  backend/              opens the one SIBOT_DB names
internal/secret/        seals the credentials kept in the database with the master key
internal/client/agent/  Managed Agents interface and types (no SDK import)
  claude/               implementation; the only place allowed to import anthropic-sdk-go
  fake/                 in-memory implementation for tests
internal/client/chat/   chat interface and types
  slack/                implementation (Socket Mode or the Events API); the only place allowed to import slack-go/slack
  fake/
internal/client/repo/   code host interface (GitHub Apps, installation tokens)
  github/               implementation, net/http and a hand-signed JWT
  fake/
internal/client/gcp/    Google Cloud: identity tokens for workload identity federation (from the metadata server, or
                        from credentials impersonating a service account) and Secret Manager; the only place allowed
                        to import Google's API clients, apart from the Firestore store's
internal/iap/           verifies Identity-Aware Proxy's signed header, for the optional admin service on Cloud Run
internal/repos/         the GitHub App and the repositories each bot mounts; mints and renews their tokens
web/                    the admin UI (React)
deploy/                 OpenTofu for Google Cloud, and make deploy's script
scripts/                helpers behind make targets
Makefile                every command: make lists them
```

The depguard rules in `.golangci.yml` enforce the import restrictions, including keeping `database/sql` and the SQLite driver inside `internal/store/`.

## Running sibot

```sh
make keygen     # once: a master key in ~/.config/sibot/master.key; see Master key
export ANTHROPIC_API_KEY=sk-ant-... SIBOT_MASTER_KEY_FILE=~/.config/sibot/master.key
make run        # admin UI on http://127.0.0.1:8484
```

`make run` builds the admin UI (`npm ci` only when `web/package-lock.json` changed, then `npm run build`) and `bin/sibot` with it embedded, and runs `bin/sibot run`. sibot reads its settings from the environment, so `SIBOT_DB`, `SIBOT_ADMIN_ADDR` and the rest pass straight through; flags go in `ARGS`, as in `make run ARGS='-db /tmp/try.db'`. `make` alone lists every target.

`sibot run` runs every enabled bot and serves the admin API. It takes `-db url` (or `SIBOT_DB`, default `sibot.db`; see [The database](#the-database)) and `-admin-addr` (or `SIBOT_ADMIN_ADDR`, default `127.0.0.1:8484`). It stops on SIGINT or SIGTERM, after telling the threads with an unfinished turn that the answer was cut off.

Only one sibot may run the bots on a database: Socket Mode spreads an app's events over its connections, and the Events API over whoever answers the URL, so two processes would each answer a share of the messages. A second `sibot run` on the same database stops with an error.

### One process or two

`sibot run` is the bot service and the admin service in one process, for running on one machine. They can also run apart, on one database:

```sh
make bot     # sibot bot: runs the bots; no listener
make admin   # sibot admin: the admin UI and API
```

The two talk only through the database. The admin service saves what should be (a bot enabled or not, its tokens, channels, users and settings) and never touches a running bot; the bot service watches the database and brings the running bots in line within a second or two, reconnecting a bot whose tokens were replaced and applying anything else without reconnecting. It writes each bot's state back (running, starting, error and why), and refreshes it every 30 seconds; the admin UI shows an enabled bot as starting while no fresh report says it runs. Deleting a running bot disables it first and waits up to 30 seconds for it to stop, so its turns can wrap up before its sessions are archived.

`sibot bot` takes the lease (below) before running any bot. While another process holds it, as the old revision does during a deploy, it waits and tries again every 5 seconds; if it loses the lease, it stops the bots and waits again. `sibot run` refuses to start instead.

### The admin UI for the bots on Google Cloud

With the bot service on Cloud Run (see [Deploying to Google Cloud](#deploying-to-google-cloud)), the way to create and edit its bots is the admin UI on your own machine, reading and writing the same Firestore:

```sh
make admin-cloud-login   # once: sign in as sibot-admin
make admin-cloud         # admin UI on http://127.0.0.1:8486
```

`make admin-cloud` runs `sibot admin` with the settings in `deploy/admin.env` (git-ignored; `tofu output -raw admin_env` writes it): the Firestore database, the master key's secret version, the Slack transport and the admin's Anthropic federation rule. It listens on `ADMIN_CLOUD_ADDR` (default `127.0.0.1:8486`, so a local `sibot run` can keep 8484), loopback only as always. Settings in your environment for a local sibot (`SIBOT_MASTER_KEY_FILE`, `ANTHROPIC_API_KEY` and the like) are dropped, so nothing local mixes in.

sibot acts as the `sibot-admin` service account for everything: Firestore, the master key in Secret Manager, and Claude, through workload identity federation under the admin's rule. Its credentials are Application Default Credentials that impersonate it, made by `make admin-cloud-login` (`gcloud auth application-default login --impersonate-service-account=<sibot-admin>`) in a gcloud config of their own (`ADMIN_CLOUD_GCLOUD_CONFIG`, default `~/.config/sibot/gcloud`), so your own ADC, which OpenTofu uses, stay as they are. Your account needs only `roles/iam.serviceAccountTokenCreator` on `sibot-admin` (`local_admins` in `terraform.tfvars`); no key is stored on the machine.

The bot service follows the database, so a bot made or changed here is picked up there within seconds.

### The database

`-db` / `SIBOT_DB` names where sibot keeps its state:

| | |
| --- | --- |
| `sibot.db`, `/data/sibot.db`, `sqlite:///data/sibot.db` | a SQLite file, created if missing: for one machine, and for tests |
| `firestore://<project>`, `firestore://<project>/<database>` | Cloud Firestore in native mode (the `(default)` database unless named), with Application Default Credentials: for running on Cloud Run |

Both keep the same rules (`internal/store`, checked by the conformance suite in `internal/store/storetest`): a bot name is unique among the bots that aren't deleted, a Slack app belongs to one bot, and so on. In Firestore these are documents keyed by the unique value (`botNames`, `slackApps`), written in the same transaction as the bot.

The one process that runs the bots holds a lease. SQLite's is a lock on `<file>.lock`, which the kernel drops when the process exits. Firestore's is the `leases/bots` document, renewed every 10 seconds and taken over 30 seconds after its holder stops renewing it (a killed instance).

Firestore needs these composite indexes (deploy/ creates them), and a TTL policy on `seenEvents.expireAt` so remembered Slack event IDs are deleted after 48 hours:

| Collection | Fields |
| --- | --- |
| `threads` | `botId` ↑, `active` ↑, `lastActiveAt` ↑ |
| `threads` | `botId` ↑, `lastActiveAt` ↓ |
| `seenEvents` | `botId` ↑, `seenAt` ↑ |

### The admin UI is loopback only

There is no login yet, so `-admin-addr` must be a loopback address (`127.0.0.1`, `::1` or `localhost`); anything else is refused. On a remote host, reach it through an SSH tunnel (`ssh -L 8484:127.0.0.1:8484 host`) or Tailscale. Even so, a page on another site open in the same browser could send requests to it, so the server answers only requests whose `Host` is loopback (against DNS rebinding) and accepts changes only as `application/json` from its own origin.

### On Cloud Run: behind Identity-Aware Proxy

On Cloud Run (`K_SERVICE` is set) `sibot bot` and `sibot admin` are two services, and each listens on `$PORT` on every interface; `-admin-addr` and `-slack-addr` don't apply, and `sibot run` refuses to start. The admin service is optional: `make admin-cloud` (above) does the same from your machine, without IAP.

- The admin service is reached only through IAP, enabled on the Cloud Run service itself (no load balancer). Every request must carry IAP's signed JWT in `x-goog-iap-jwt-assertion`: sibot checks its ES256 signature against Google's keys (`https://www.gstatic.com/iap/verify/public_key-jwk`, cached and fetched again for an unknown key), its issuer (`https://cloud.google.com/iap`), its audience, set in `SIBOT_IAP_AUDIENCE` as `/projects/<project number>/locations/<region>/services/<service>`, and its times. The Host must be the service's `*.run.app` URL, and changes must still come as JSON from the same origin. The user's email from the JWT is passed to the handlers (`admin.UserFrom`), for roles and an audit log later, and named in error logs.
- The bot service serves Slack's endpoint (`POST /slack/events`, with the http transport) and `GET /health`, nothing else: never the admin API.

Locally, nothing changes: the admin UI is loopback only, with the Host and Origin checks above.

### Admin API

JSON over HTTP under `/api/` (`internal/admin`), used by the admin UI. Changes must be sent with `Content-Type: application/json`; tokens are accepted but never returned.

| | |
| --- | --- |
| `GET /api/bots`, `POST /api/bots` | list bots (asks the Claude API about each); create one (tokens are checked before anything is made) |
| `GET /api/status` | each bot's running state alone, for polling |
| `GET`, `PATCH`, `DELETE /api/bots/{id}` | read, rename or set the idle archive, delete (`?deleteMemory=true` also deletes the memory store) |
| `POST /api/bots/{id}/start`, `/stop`, `/repair` | run or stop the bot (within seconds: see [One process or two](#one-process-or-two)); finish its Claude resources |
| `PUT /api/bots/{id}/slack`, `POST …/slack/test` | replace the tokens (a running bot reconnects); check the saved ones |
| `PUT /api/bots/{id}/channels`, `/users` | where it answers, and whom: `{"scope": "all" \| "listed", "channels": […]}` (`"users"` for users) |
| `GET /api/bots/{id}/slack/channels`, `…/slack/users` | what the bot's Slack app lists, to pick from: the channels it is a member of, and the workspace's people (no bots, apps or deactivated accounts). Kept for a minute; `?reload=true` lists again once the copy is 10 s old |
| `POST /api/bots/{id}/agent/versions`, `PUT …/agent/pin` | save a version from `baseVersion` (409 if the agent moved on); pin one or follow the latest |
| `PUT /api/bots/{id}/environment/networking`, `PUT …/memory` | network settings; memory on/off, access and instructions |
| `GET /api/threads`, `POST /api/threads/{session}/archive` | sessions by thread, newest first (`?botId=`, `?limit=`); end one |
| `GET`, `PUT /api/settings`; `GET /api/defaults`; `POST /api/slack/verify` | global defaults; what a new bot starts with, and how sibot gets Slack's events (for the manifest); check tokens without saving |
| `GET`, `PUT`, `DELETE /api/github/app`; `PUT …/app/key` | sibot's GitHub App with its installations as GitHub reports them (`null` until one is registered); register or replace it, replace its key, remove it. A key is checked with GitHub before it is saved; another App, or none, is refused (409) while a bot has repositories |
| `PUT /api/bots/{id}/repositories` | the repositories a bot mounts, checked against the App's installations |

Changing networking, deleting a memory store and the GitHub App will be admin-only once there are roles (`admin.AdminOnly`).

### What a new bot starts with

Creating a bot checks its Slack tokens first, then makes `sibot-env-<id>`, `sibot-memory-<id>` and `sibot-agent-<id>` (the ID is a UUID without hyphens; the bot's name is in each description and `sibot_bot_id` in the metadata). A new bot starts with the least it needs:

- stopped, answering in no channel until channels are picked (unless it was made with "all channels the bot is in"), and to every user in its channels (unless it was made with "only these users", which starts with none);
- an environment with `limited` networking and no hosts, no package managers and no MCP servers;
- a memory store that isn't attached to sessions;
- the default model (`claude-opus-5-5`, changeable in the settings) and the tools `bash`, `read`, `write`, `edit`, `glob` and `grep`, each with `always_allow`: sibot has no approval UI, and a tool waiting for approval would stall the session. `web_fetch` and `web_search` are left out while no hosts are allowed: they would return nothing.

If making a resource fails partway, the bot is kept and the admin UI offers to finish it ("repair"), finding resources by name before making them so nothing is made twice.

### The system prompt

A bot's system prompt is its own part, edited in the admin UI, followed by sibot's fixed part (`internal/manage/prompts/fixed-v*.md`): how Slack messages arrive (the `<slack_message>` and `<slack_link>` tags, what is context and what is data), the rules against prompt injection, and Slack's formatting. The fixed part is shown read-only, so editing a bot can't remove those rules. When sibot ships a new fixed part, bots don't change on their own: the admin UI says the fixed part is newer, and the next save brings it in.

The fixed part comes in English and Japanese (`fixed-vN.md`, `fixed-vN.ja.md`), with the same rules; the tag and attribute names stay in English. Which one a bot gets is the bot's own setting, its prompt language: the new bot form picks it (the admin UI's language at the time, by default) along with the starting prompt in that language (`default.md`, `default.ja.md`), and the agent tab can change it, which saves a new version. It never follows the language of whoever is using the admin UI, so another admin's save can't switch the rules the model gets. Bots made before the setting existed are English. Every new fixed part ships in every language.

Each save makes a new agent version, made from the version the edit started from: if the agent changed meanwhile (another save, or an edit in the Console), the save fails instead of overwriting it. sibot remembers the versions it made, so one made in the Console is shown as such, as is one whose prompt no longer ends with a fixed part. A bot can pin a version or follow the latest.

### GitHub repositories

A bot can mount GitHub repositories in its sessions (`github_repository` resources) through sibot's GitHub App, registered in the settings with its App ID and private key (sealed in the database like the Slack tokens; changing the App will be admin-only). There is one App for all bots: install it on every repository any bot may use.

Bots are kept apart by their tokens, not by Apps: each token is limited by GitHub to one repository bound to the bot. Separate Apps per group of bots wouldn't add a boundary, since every App's key would sit in the same database under the same master key. Sharing one App does cost something: every bot shows up on GitHub as the same `[bot]` user, the bots share the installations' rate limits, and the App's permissions are the union of what all bots need (`contents: write` if any bot pushes; each token still asks only for its repository's permission).

- A repository can be bound only if the App is installed on it, and `write` only where the installation may write contents. These are checked with GitHub when the bot is saved.
- The App's key can be replaced at any time. Replacing it with another App, or removing it, waits until no bot has repositories: the bound repositories name the old App's installations.
- Every new session gets one token per repository, limited to that repository and to `contents: read` or `write` (plus `metadata: read`). Before each later turn, and every 45 minutes during a long one, sibot mints new ones and puts them on the running session (`sessions.resources.update`); GitHub's installation tokens last an hour. A repository removed from the bot gets no new token, so a running session loses it within the hour.
- The token never enters the sandbox: an Anthropic-side proxy adds it to git and GitHub API requests for the repository, so the environment needs no allowed host for it. Pull requests need GitHub's MCP server as well, which sibot doesn't set up.
- Repositories are mounted when a session starts; changing a bot's repositories affects new sessions. If the tokens can't be minted (GitHub is down, the App was uninstalled), no session is started, rather than one without its repositories.
- For GitHub Enterprise Server, set `SIBOT_GITHUB_API_URL` (e.g. `https://github.example.com/api/v3`).

The App needs no webhook or callback URL; it needs the repository permissions **Contents** (read, or read and write) and **Metadata** (read), and nothing else.

### Deleting a bot

Deleting a bot stops it and archives its open sessions, its agent and its environment. Its memory store is archived and kept, unless deleting it is asked for. The bot's tokens are forgotten; its threads stay in the database.

## Claude API credentials

sibot leaves finding them to the Anthropic SDK, which takes the first of:

1. `ANTHROPIC_API_KEY` (or `ANTHROPIC_AUTH_TOKEN`): an API key, as for running sibot locally.
2. A profile named by `ANTHROPIC_PROFILE`.
3. Workload identity federation (WIF): `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID` and an identity token in `ANTHROPIC_IDENTITY_TOKEN_FILE` (or `ANTHROPIC_IDENTITY_TOKEN`), optionally `ANTHROPIC_SERVICE_ACCOUNT_ID` and `ANTHROPIC_WORKSPACE_ID` (needed when the rule covers more than one workspace).

With a federation rule set and none of the others, sibot gets the identity token itself: a Google-signed ID token of a service account, with the audience `https://api.anthropic.com` (`SIBOT_ANTHROPIC_AUDIENCE` overrides it) and the `email` claim the rule matches.

- On Cloud Run it asks the metadata server for the service's service account's token (`format=full`).
- Elsewhere, as for `make admin-cloud`, it reads Application Default Credentials, which must impersonate a service account (`gcloud auth application-default login --impersonate-service-account=<email>`), and has the credentials they impersonate from (yours) call IAM Credentials' `generateIdToken` for that account with `includeEmail`. That takes `roles/iam.serviceAccountTokenCreator` on the account. Other ADC, such as your own account's, are refused with that command in the error.

The SDK exchanges the token at `POST /v1/oauth/token` for a short-lived Claude API token and renews it before it expires, asking for a fresh identity token each time. No key is stored anywhere.

An API key takes precedence over federation, so leave `ANTHROPIC_API_KEY` unset where federation should be used. (The SDK version sibot uses skips an empty one, but Anthropic's docs warn that a variable set to an empty string can occupy its slot; unset it rather than empty it.)

The bot service and the admin each have their own federation rule, matching their own service account, so either can be revoked alone; their `ANTHROPIC_FEDERATION_RULE_ID`s differ and the rest is shared. The admin's rule matches `sibot-admin` whether the admin runs on Cloud Run or on your machine impersonating it. In the Claude Console, each rule needs the issuer `https://accounts.google.com`, the audience `https://api.anthropic.com`, the service's service account by both `sub` (its numeric unique ID) and `email` (never a subject prefix), and the scope `workspace:developer`; both rules target the same Anthropic service account in the bots' workspace. Whether every Managed Agents call sibot makes, memory stores included, works under that scope is still to be checked at the first deploy.

## Master key

The credentials sibot keeps in its database (Slack tokens, the GitHub App's private key) are sealed with AES-256-GCM under a master key that lives outside the database, so a copy of the database alone doesn't give them away. Each sealed value is bound to its bot and field, and carries the key's ID.

sibot never makes the key itself: on a host whose disk doesn't survive a restart, a key made at startup would replace the old one and leave every stored credential unreadable. Make one once and keep it:

```sh
make keygen   # sibot keygen -o ~/.config/sibot/master.key: a new file, mode 0600; never overwrites
```

`make keygen SIBOT_MASTER_KEY_FILE=<path>` writes it elsewhere.

Pass it as a file with `SIBOT_MASTER_KEY_FILE` (systemd `LoadCredential`, Docker and Kubernetes secrets are files), or, where a file can't be mounted, the key itself in `SIBOT_MASTER_KEY`. `sibot keygen` without `-o` prints a key instead.

Or keep it only in Secret Manager and name its version in `SIBOT_MASTER_KEY_SECRET` (`projects/<project>/secrets/<secret>/versions/latest`): sibot reads it at startup with Application Default Credentials and keeps it in memory, so the machine has no copy. `make admin-cloud` does this. Exactly one of the three may be set.

## How a bot behaves

- Where a bot answers is either every channel it is a member of, or only the channels listed for it; whom it answers is either everyone in those channels, or only the users listed. Under "only these", an empty list answers no one: removing the last channel or user never opens the bot to everyone. Channels and users are picked from what Slack lists (`users.conversations` for the bot's own channels, `users.list` for people), and the Access tab shows their current names, or the names saved with them when Slack can't be reached.
- A mention in one of the bot's channels, from one of its users, starts a session for the thread (the mention's own thread if it is a root message), and later mentions in the thread continue it. Messages from other channels and users are ignored without a reply.
- Replies without a mention are never answered and start nothing. When the bot is next mentioned in the thread, it reads the thread with `conversations.replies` and sends the agent the messages posted since its last turn there, from anyone, marked as context apart from the mention it answers. A session's first turn gets the whole thread, the bot's own earlier posts included. At most the newest 50 messages and 16,000 characters go along; the agent is told how many were left out. If the thread can't be read, the turn goes ahead with the mention alone and the footer says so. A mention that starts a thread gets no thread context: other messages in the channel aren't read, except the ones a mention links to (below).
- A mention can link to Slack messages elsewhere (Copy link on a message). The bot reads each linked message, or its whole thread when the link is to a thread's root or a reply in one, and sends it to the agent marked with where it came from. It reads a link only when the person who posted it and the bot are both members of the linked channel, and the link is to the same workspace. That channel doesn't have to be one of the bot's: answering there and reading from there are separate. DMs and group DMs are never read, and nor are links in messages that don't mention the bot. A link that isn't read reaches the agent as a note saying why, so it can tell the person; when the person isn't in the channel, or the bot can't see it, the note only says the bot reads channels both are members of. At most 3 links per turn are read (the same link twice counts once), each up to 30 messages and 8,000 characters: a long thread keeps its root and newest replies.
- The reply is posted at once with a "Thinking…" footer and edited as the agent writes. Edits go out at most once every 1.2 s across each bot (each bot is its own app, with its own limits), which keeps `chat.update` under its Tier 3 limit; the newest text is sent, so nothing is lost by skipping edits.
- Only a turn that ends with `end_turn` is posted as an answer, with the token usage in the footer. Any other end (`requires_action`, `budget_reached`, `refusal`, `retries_exhausted`, a lost stream) replaces the text with a warning.
- Mentions that arrive while a turn is running wait and go to the agent together as the next turn.
- Each message reaches the agent wrapped in `<slack_message user_id="…" user_name="…" ts="…">`; context messages also carry `context="true"`, linked ones `linked="true"`, and the bot's own posts `from_you="true"`. A link's messages are wrapped together in `<slack_link url="…" channel_id="…" ts="…">`, with `thread="true"` for a thread and `omitted="N"` when replies were left out. Text that looks like a `slack_message` or `slack_link` tag inside a message is escaped, so a message can't close its own tag.
- After the bot's thread idle archive (or the global default, 72 hours unless changed; at least a minute) without a turn the session is archived. The next mention in that thread starts a new session, which gets the thread's messages but not the old session's work (files, tool results). The same happens when the API ends a session (`terminated`); if that's noticed when sending, the bot moves to a new session right away.
- Slack event IDs are remembered for 48 hours so a redelivered event isn't answered twice.
- Two bots mentioned in the same thread each hold their own session there.

## Slack app setup

Each bot is its own Slack app: an app has one bot user, and its events would be split between two bots. The admin UI refuses a second bot on an app another bot already uses. Its new bot form has a "Create the Slack app" button that opens Slack's create-app page with the bot's manifest filled in, so you only pick the workspace and click Create. The bot's Slack app tab has the same button for recreating the app. The manifest itself is under "Show the manifest", to paste by hand (Create New App → From a manifest).

Create the app in a sandbox workspace, not your company's.

### How sibot gets Slack's events

`SIBOT_SLACK_TRANSPORT` picks it for the whole process, and the admin UI's manifest and token form follow it:

- `socket` (the default): **Socket Mode**. sibot opens a WebSocket to Slack for each bot, so it needs no public URL: right for running sibot on your own machine, or for trying a change against real Slack without a tunnel. Each app needs an app-level token (`xapp-…`).
- `http`: the **Events API**. Slack posts each event to `<SIBOT_PUBLIC_URL>/slack/events`, the bot service's public HTTPS URL: right for Cloud Run, where nothing keeps a WebSocket open between requests. Each app needs its signing secret instead of an app-level token.

Over HTTP, one URL takes every bot's events: sibot finds the bot by the request's `api_app_id`, checks Slack's signature (`X-Slack-Signature`, HMAC-SHA256 of the request under the app's signing secret) and that the request is under 5 minutes old, answers 200 at once and handles the event afterwards, so Slack's 3-second deadline is never at risk. An event for an app whose bot isn't running in this process (stopped, still starting, or this instance doesn't hold the lease) gets a 503, and Slack tries again later with the same event ID, which sibot dedupes as before. Slack's `url_verification` request is answered without a signature check: Slack sends it when the app is created from the manifest, before sibot has the app's signing secret, and answering it only echoes the challenge. `sibot run` and `sibot bot` take these requests on their own listener (`-slack-addr`, or `SIBOT_SLACK_ADDR`, default `127.0.0.1:8485`), which serves `/slack/events` and nothing else; the admin listener is unchanged.

### What the manifest sets up

The manifest sets up everything below except the credentials, which Slack makes you copy or create by hand: the app token under Basic Information → App-Level Tokens (Socket Mode) or the Signing Secret under Basic Information → App Credentials (HTTP), and the bot token by installing the app (Install App).

1. **Receiving events**. Socket Mode: turn it on, and create an App-Level Token with the `connections:write` scope (Basic Information → App-Level Tokens). This is the app token (`xapp-…`). HTTP: Socket Mode is off, and Event Subscriptions' Request URL is `<SIBOT_PUBLIC_URL>/slack/events` (without `SIBOT_PUBLIC_URL`, the admin UI warns that the manifest has none; set it under Event Subscriptions by hand). Copy the Signing Secret.
2. **Bot token scopes** (OAuth & Permissions → Scopes → Bot Token Scopes):
   - `app_mentions:read`: receive mentions
   - `chat:write`: post and update replies
   - `users:read`: look up who wrote a message, and list the workspace's people to pick from (`users.list`, Tier 2)
   - `channels:history`: read the thread when mentioned (`conversations.replies`), and linked messages (`conversations.history`), in public channels (`groups:history` for private ones)
   - `channels:read`: check a linked channel before reading it: whether the bot is in it and which workspace it belongs to (`conversations.info`), and whether the person who posted the link is a member (`conversations.members`), and list the bot's channels to pick from (`users.conversations`), in public channels (`groups:read` for private ones)

   The manifest asks for all of these. `groups:read` is the only one sibot can do without: private channels then aren't offered to pick from, and links to them aren't read.

   Install the app to get the bot token (`xoxb-…`). Reinstall after changing scopes.

   An app made from an older manifest lacks `channels:read` and `groups:read`, so the Access tab can't list its channels (`missing_scope (needed: channels:read)`) and links aren't read. Add both under Bot Token Scopes and reinstall the app (OAuth & Permissions → Reinstall to Workspace); the bot token normally stays the same.

   `conversations.replies`, `conversations.history` and `conversations.info` are Tier 3 methods for an app installed in its own workspace, `conversations.members` Tier 4. Slack limits the history methods much more tightly for apps distributed outside the Marketplace; sibot isn't meant to be distributed that way. The membership check pages through the linked channel's members and stops at the poster, so it costs one call per 1,000 members; a channel of over 20,000 is treated as one the poster isn't in. The bot doesn't ask for any `im:` or `mpim:` scope, so it can't look at DMs or group DMs.
3. **Event subscriptions** (Event Subscriptions → Subscribe to bot events): `app_mention` only. The bot doesn't need the `message.*` events: it reads a thread when it's mentioned. If an older setup subscribed to `message.channels` / `message.groups` / `message.im`, remove them; the bot drops those events, but Slack keeps sending them.
4. Invite the bot to each channel it should answer in (`/invite @<bot>`), and, unless the bot answers in all its channels, pick the channel on its Access tab.

Scopes and event subscriptions are configured separately: a scope only allows an event, it doesn't subscribe to it, and without the subscription Slack sends nothing. Likewise the tokens come from different pages and aren't interchangeable; sibot checks their prefixes, then checks them with Slack (`auth.test` and `bots.info` with the bot token, `apps.connections.open` with the app token) before saving them. Slack has no way to check a signing secret: sibot checks that it looks like one, and a wrong one shows up as the bot's events being rejected (logged as `bad signature`). The tokens and the signing secret are sealed in the database and never shown again. Replacing them takes a new bot token; an app token or signing secret left empty keeps the saved one, so moving a bot from one transport to the other needs only the new credential.

The bot answers only mentions in channels, in a thread too, and doesn't answer DMs. It ignores messages from bots (including its own), edits and deletions. It isn't subscribed to channel message events; when mentioned it reads the thread with `conversations.replies`, which is why it still needs `channels:history` / `groups:history`.

## Deploying to Google Cloud

The bots run on Cloud Run, and you manage them from the admin UI on your own machine:

- **sibot-bot** (`sibot bot`), on Cloud Run from one image (`Dockerfile`: a static binary on distroless, as a non-root user): public, since Slack posts events to it; one instance with CPU always allocated; reads the master key from Secret Manager as a file.
- **The admin UI** (`make admin-cloud`, see [The admin UI for the bots on Google Cloud](#the-admin-ui-for-the-bots-on-google-cloud)): `sibot admin` on your machine as the `sibot-admin` service account.
- Optionally, **sibot-admin** (`sibot admin`) on Cloud Run as well: behind IAP on the service itself, billed per request and scaled to zero. In a project without an organization, IAP's first setup needs its OAuth client made by hand in the console.

State is in Firestore. `deploy/` describes the infrastructure in OpenTofu: the APIs, the image repository, the Firestore database with its TTL policy and indexes, the master key's secret (not its value), a service account each for the bot service and the admin with only Firestore and the master key, who may act as `sibot-admin` (`local_admins`), both Cloud Run services, IAP access, and what `make deploy` needs (a build service account, a bucket for the uploaded source, and the deployers' rights). `.github/workflows/ci.yml` only tests: every pull request and push to `main` (the Firestore tests against the emulator). GitHub has no access to the project; deploys are run by hand with `make deploy`. OpenTofu leaves the services' image to it.

What has to be done by hand, once:

1. **The project.** Create a GCP project with billing, and sign in for OpenTofu: `gcloud auth application-default login`.
2. **The state bucket.** OpenTofu keeps its state in GCS (`backend "gcs"` in `deploy/versions.tf`, prefix `sibot`). The bucket isn't managed by the module, since it must exist before the first `tofu init`. Make it once, in the project's region, with versioning so a bad state write can be undone:

   ```sh
   gcloud storage buckets create gs://<project>-tofu-state --project <project> --location <region> \
     --uniform-bucket-level-access --public-access-prevention
   gcloud storage buckets update gs://<project>-tofu-state --versioning
   ```

   `make tofu-init` passes the bucket's name to `tofu init` from `TF_STATE_BUCKET` (`-backend-config=bucket=<name>`), or else from a git-ignored `deploy/backend.hcl` (`bucket = "<name>"`); no project's name is committed. The state can hold sensitive values, so give access to the bucket only to the people who run `tofu`; not to the services' or the build's service accounts.
3. **What the admin UI needs, the secret, then the rest.** The services mount the master key, so it must have a value before they are made:

   ```sh
   cp deploy/terraform.tfvars.example deploy/terraform.tfvars   # project_id, region, local_admins, deployers
   make tofu-init TF_STATE_BUCKET=<project>-tofu-state
   make tofu-apply-local
   go run ./cmd/sibot keygen | gcloud secrets versions add sibot-master-key --data-file=- --project <project>
   make tofu-apply
   ```

   `make tofu-apply-local` applies only what `make admin-cloud` needs, none of it billed by the hour: the APIs, the Firestore database with its TTL policy and indexes, the master key's secret, the two service accounts, their Firestore and secret access, and `local_admins`' Token Creator on `sibot-admin` (`LOCAL_ADMIN_TARGETS` in the `Makefile` lists the resources; OpenTofu adds what they depend on). `make tofu-apply` then makes the rest: the image repository, the build's account and bucket, and both Cloud Run services with IAP. The bot service bills from the moment it exists, even before the first `make deploy` replaces its placeholder image, so leave this for when you're ready to run the bots. The admin service is made too, but it is scaled to zero and only reachable as one of `admin_members`; leave that empty to use only `make admin-cloud`.

   `make tofu-plan` and `make tofu-apply` run `tofu plan` and `tofu apply` in `deploy/`, with `TOFU_ARGS` added; `tofu apply` shows the plan and asks before changing anything. The key goes from `keygen` straight into Secret Manager; keep no other copy you don't need.
4. **Anthropic workload identity federation.** One federation rule each for the bot service and the admin, so each can be revoked alone. `tofu output anthropic_federation_subjects` lists both service accounts, each by `email` and `sub` (its numeric unique ID).
   1. **The bot's rule.** In the Claude Console, Workload identity → Connect workload → Google Cloud. The wizard makes the issuer (`https://accounts.google.com`), an Anthropic service account and a rule. Give the rule the audience `https://api.anthropic.com`, match the bot service's account by both `sub` and `email`, and target an Anthropic service account in the bots' workspace with the scope `workspace:developer`.
   2. **The admin's rule.** The same, for `sibot-admin`, which both `make admin-cloud` and the optional admin service run as: reuse the Google issuer and the Anthropic service account from the bot's rule rather than making new ones. Anthropic's docs don't spell out the Console path for adding a rule to an existing issuer; if the Console doesn't offer one, make it with the API, `POST /v1/organizations/federation_rules`, which needs an OAuth token with the `org:admin` scope (for example from `ant auth login --scope org:admin`); see [Workload identity federation](https://platform.claude.com/docs/en/manage-claude/workload-identity-federation).
   3. Put the rules' IDs (`bot_rule_id`, `admin_rule_id`), the organization ID and the workspace ID in `anthropic` in `terraform.tfvars` and `make tofu-apply` (or `make tofu-apply-local`) again. A service whose rule ID is left out gets no federation settings, and `admin_env` none for the admin.

   See [Claude API credentials](#claude-api-credentials) and [Anthropic's guide for Google Cloud](https://platform.claude.com/docs/en/build-with-claude/wif-providers/gcp).
5. **The admin UI on your machine.** Write `deploy/admin.env` from the state, add the bot service's URL once it exists (new bots' manifests point Slack at it), sign in as `sibot-admin` and start it:

   ```sh
   tofu -chdir=deploy output -raw admin_env > deploy/admin.env
   echo "SIBOT_PUBLIC_URL=$(tofu -chdir=deploy output -raw bot_url)" >> deploy/admin.env   # after make tofu-apply
   make admin-cloud-login
   make admin-cloud
   ```

   Make `admin.env` again after changing `anthropic` in `terraform.tfvars`. Without `SIBOT_PUBLIC_URL`, the admin UI warns that the manifest names no request URL.
6. **Deploy**, as below.
7. **Slack.** Make the bots in the admin UI (`make admin-cloud`, or the optional admin service at `tofu output admin_url` as one of `admin_members`). New bots' manifests point Slack at `<bot_url>/slack/events` already. An app made for Socket Mode needs moving by hand: under Socket Mode, turn it off; under Event Subscriptions, set the Request URL to `<bot_url>/slack/events` (Slack checks it at once); then paste the app's Signing Secret (Basic Information → App Credentials) with its bot token on the bot's Slack app tab.

Bots made with a local `sibot run` stay in its SQLite file: there is no copy to Firestore, so make them again with `make admin-cloud` (each with its own Slack app, or move the app as in step 7).

### `make deploy`

You need `gcloud`, signed in (`gcloud auth login`) as one of `deployers` in `terraform.tfvars`, and `deploy/deploy.env` (git-ignored), with the project, region, image repository, build service account and source bucket. Make it from the OpenTofu state, or by hand from `deploy/deploy.env.example`:

```sh
(cd deploy && tofu output -raw deploy_env > deploy.env)
```

Then, on an up-to-date `main`:

```sh
make deploy   # runs deploy/deploy.sh
```

It stops with a message unless gcloud has an active account, `deploy.env` sets everything, the working tree is clean (untracked files count), and HEAD is `origin/main` after a fetch, so what ships is what CI tested. `ALLOW_UNPUSHED=1 make deploy` deploys another commit anyway, with a warning.

It then uploads the source (without what `.gcloudignore` leaves out) and has Cloud Build build the `Dockerfile` as the build service account (`deploy/cloudbuild.yaml`), so the image is x86_64 whatever machine you run it on. The image is `<image repository>/sibot:<commit SHA>`, labelled with it (`org.opencontainers.image.revision`). It deploys `sibot-bot`, then `sibot-admin`, sends each one's traffic to the new revision, and prints both URLs.

Deployers can submit builds as the build service account and read logs in the project, upload to the source bucket, and deploy the two services as their own service accounts; nothing else. The build service account can push to the image repository, write logs and read the source bucket.

### Rolling back

Send each service's traffic back to an earlier revision, the admin service first (the reverse of a deploy):

```sh
gcloud run revisions list --service sibot-admin --region <region> --project <project>
gcloud run services update-traffic sibot-admin --to-revisions <revision>=100 --region <region> --project <project>
# and the same for sibot-bot
```

Traffic then stays on that revision until the next `make deploy`, which sends it to the new one. To roll back by code instead, revert on `main` and deploy.

`make logs` prints both services' recent logs (`gcloud run services logs read`, `LOG_LIMIT` entries each, 50 by default), with the project and region from `deploy/deploy.env`.

## Development

```sh
make check            # what CI runs: make web, make lint and make test
make test-firestore   # the Firestore store's tests, against the emulator
make fmt              # go fmt ./... and tofu fmt deploy
make clean            # bin/ and the built UI; never the database, keys or OpenTofu state
```

`make lint` is `go vet ./...`, `golangci-lint run` (set `GOLANGCI_LINT` to use another binary, e.g. `make lint GOLANGCI_LINT=$HOME/go/bin/golangci-lint`) and the admin UI's `npm run typecheck` and `npm run lint`. `make test` is `go test ./...`. CI runs `make check` and `make test-firestore`, so they can't drift apart.

The Firestore store's tests (the conformance suite, and the lease and TTL tests of its own) run against the Firestore emulator, and are skipped unless `FIRESTORE_EMULATOR_HOST` is set. `make test-firestore` (`scripts/test-firestore.sh`) starts the emulator on 127.0.0.1:8681 (`FIRESTORE_EMULATOR_PORT` changes it), runs `go test ./internal/store/...` against it, and stops it however the tests end. It uses gcloud's emulator if `gcloud` is installed, and otherwise the one `firebase-tools` downloads, which you fetch once:

```sh
npx firebase-tools setup:emulators:firestore
```

The emulator needs Java 21 or newer, as `java` on `PATH` or named by `JAVA` (for Homebrew's: `make test-firestore JAVA=/opt/homebrew/opt/openjdk@21/bin/java`).

For UI work, run `make run` and, alongside it, `make dev-web` (`npm run dev` in `web/`); Vite proxies `/api` to `SIBOT_ADMIN_ADDR`, `127.0.0.1:8484` unless set.
