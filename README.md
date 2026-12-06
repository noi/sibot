# sibot

sibot = **S**lack **I**ntelligence **Bot**: Slack bots that talk to Claude Managed Agents.

One sibot runs any number of bots, in one process or as a bot service and an admin service. Each bot is its own Slack app, with its own Claude agent, environment and memory store, and is set up in the admin UI that sibot serves.

Mention a bot to start a session in a thread; later mentions in that thread continue the same session (one session per thread). The bot answers only when mentioned, but it reads the thread, so a mention can refer to what others wrote there, and it reads the Slack messages a mention links to.

## Layout

```
cmd/sibot/              subcommands: run / bot / admin / keygen
internal/admin/         the admin API and UI (HTTP: loopback only, or behind IAP on Cloud Run)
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
internal/client/gcp/    Google Cloud: the metadata server's tokens, Secret Manager, minting tokens for another
                        service account, and testIamPermissions; the only place allowed to import Google's API
                        clients, apart from the Firestore store's
internal/gcpaccess/     the catalog of Google Cloud services a bot can investigate; each turn's token and the
                        permission check, in the process that runs the bots
internal/iap/           verifies Identity-Aware Proxy's signed header, for the admin service on Cloud Run
internal/repos/         the GitHub App and the repositories each bot mounts; mints and renews their tokens
web/                    the admin UI (React)
deploy/                 OpenTofu for Google Cloud, and the scripts behind make setup, deploy and teardown
  tool/                 what those scripts can't do in shell: read OpenTofu's JSON, call Anthropic's Admin API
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

On Cloud Run (`K_SERVICE` is set) `sibot bot` and `sibot admin` are two services, and each listens on `$PORT` on every interface; `-admin-addr` and `-slack-addr` don't apply, and `sibot run` refuses to start.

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
| `GET`, `PUT /api/bots/{id}/gcp`; `POST …/gcp/check` | the bot's Google Cloud access with the last permission check and the gcloud commands; save it (`{"serviceAccount": …, "services": {"logging": {"enabled": true, "settings": {"projects": […]}}}}`); ask for a check |

Changing networking or Google Cloud access, deleting a memory store and the GitHub App will be admin-only once there are roles (`admin.AdminOnly`).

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

A bot with Google Cloud services on also gets, after the fixed part, a Google Cloud section and one per enabled service, naming the projects in its settings (`fixed-v2-gcp.md`, `fixed-v2-logging.md`, `fixed-v2-bigquery.md`). They belong to the fixed part: turning a service on or off makes a new agent version with or without its section, and a fixed part with every service off reads exactly as version 1.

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

### Google Cloud investigation

A bot can read Cloud Logging and BigQuery to investigate what it is asked about, each service turned on per bot in the admin UI's Google Cloud tab. (Cloud Storage will come the same way: a service is one entry in `internal/gcpaccess`'s catalog.)

How it works, and why the token stays out of the agent's reach:

- Each bot acts as an **investigation service account** of its own, which sibot impersonates (the IAM Credentials API's `generateAccessToken`). sibot stores only its email. Grant it read roles only: whatever the agent is talked into, it can do no more than the account may.
- The bot's **vault** holds one environment-variable credential, `GCP_ACCESS_TOKEN`. The sandbox sees only a placeholder; Anthropic's egress proxy puts the real token in, and only on requests to the hosts of the bot's enabled services (`logging.googleapis.com`, `bigquery.googleapis.com`), which the bot's environment also allows. The agent calls the REST APIs with curl, as the fixed prompt tells it; there are no custom tools, and no gcloud or bq in the sandbox.
- Only the **bot service** mints tokens: right before each turn, a token for the account with the enabled services' scopes, lasting **one hour**. A credential change reaches a session only at its next turn, so the token can't be renewed during a turn: a turn longer than an hour loses access, and the prompt tells the agent to report what it found so far and ask to be mentioned again. There is no time limit on turns otherwise. The admin service never mints a token.
- Several bots may name the same account. The admin UI warns that they see the same data; it isn't an error.

**Setting it up.** IAM is set up by hand: sibot never gets the right to change IAM, and needs nothing more in `deploy/` (the IAM Credentials and Resource Manager APIs are already enabled). Once you enter the account and the projects, the Google Cloud tab shows these commands filled in; in general they are:

```sh
# The account, in any project you like
gcloud iam service-accounts create sibot-investigate --project=SA_PROJECT --display-name="sibot investigation"

# Cloud Logging: on each project whose logs the bot reads
gcloud projects add-iam-policy-binding LOG_PROJECT --member=serviceAccount:sibot-investigate@SA_PROJECT.iam.gserviceaccount.com --role=roles/logging.viewer --condition=None

# BigQuery: jobUser on the project queries run in, dataViewer on each project whose tables it reads
gcloud projects add-iam-policy-binding JOB_PROJECT --member=serviceAccount:sibot-investigate@SA_PROJECT.iam.gserviceaccount.com --role=roles/bigquery.jobUser --condition=None
gcloud projects add-iam-policy-binding DATA_PROJECT --member=serviceAccount:sibot-investigate@SA_PROJECT.iam.gserviceaccount.com --role=roles/bigquery.dataViewer --condition=None

# Let the bot service mint the account's tokens: on this account only, not the whole project
gcloud iam service-accounts add-iam-policy-binding sibot-investigate@SA_PROJECT.iam.gserviceaccount.com --project=SA_PROJECT --member=serviceAccount:sibot-bot@SIBOT_PROJECT.iam.gserviceaccount.com --role=roles/iam.serviceAccountTokenCreator
```

On Cloud Run the bot service runs as `sibot-bot@<sibot project>.iam.gserviceaccount.com`, and the admin service knows it (`SIBOT_BOT_SERVICE_ACCOUNT`), so the last command comes filled in. Locally, sibot impersonates with your Application Default Credentials (`gcloud auth application-default login`), so the member is `user:<your email>`.

Then, in the bot's Google Cloud tab: enter the account, turn on the services, give their projects (Cloud Logging: the projects to read logs in; BigQuery: the job project and the data projects), and save.

**The permission check.** The bot service checks the account with `testIamPermissions` when it starts, when the settings are saved, and when you press "Check again": for each project in a service's settings, the permissions an enabled service needs and the account lacks, and the ones a disabled service would use and the account still holds (with the commands that revoke them). The admin service only asks, through the database, and shows the answer, as it does with each bot's running state. A token that couldn't be minted before a turn shows there too.

**When changes take effect.**

- Turning a service **on** applies to **new threads only**: the environment's allowed hosts and the agent version (with the service's prompt section) are what a session starts with.
- Turning a service **off** takes effect from each thread's **next turn**: its host leaves the credential, or the credential is deleted when every service is off. A turn already running would keep the access it started with until it ends, so turning a service off (or replacing the account) also **stops the bot's running turns**, and each says in its thread that it stopped because Google Cloud access was turned off.

**What BigQuery costs.** The prompt has the agent set `maximumBytesBilled` (10 GB) on every query, and dry-run large ones first. That is an instruction, not a limit the agent can't remove. The real cap is a **custom quota** on the job project: in the Google Cloud console, IAM & Admin → Quotas & system limits, filter for the BigQuery API's "Query usage per day per user", and set it to what a day of investigation may scan (the investigation account is the "user"). Queries over it fail until the next day.

### Deleting a bot

Deleting a bot stops it and archives its open sessions, its agent and its environment, and deletes its vault. Its memory store is archived and kept, unless deleting it is asked for. The bot's tokens and Google Cloud settings are forgotten; its threads stay in the database. The investigation service account and its roles stay: remove them with gcloud if no other bot uses them.

## Claude API credentials

sibot leaves finding them to the Anthropic SDK, which takes the first of:

1. `ANTHROPIC_API_KEY` (or `ANTHROPIC_AUTH_TOKEN`): an API key, as for running sibot locally.
2. A profile named by `ANTHROPIC_PROFILE`.
3. Workload identity federation (WIF): `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID` and an identity token in `ANTHROPIC_IDENTITY_TOKEN_FILE` (or `ANTHROPIC_IDENTITY_TOKEN`), optionally `ANTHROPIC_SERVICE_ACCOUNT_ID` and `ANTHROPIC_WORKSPACE_ID` (needed when the rule covers more than one workspace).

On Cloud Run, with a federation rule set and none of the others, sibot gets the identity token itself: it asks the metadata server for a Google-signed ID token of the service's service account, with the audience `https://api.anthropic.com` (`SIBOT_ANTHROPIC_AUDIENCE` overrides it) and `format=full`, so the token carries the `email` claim the rule matches. The SDK exchanges it at `POST /v1/oauth/token` for a short-lived Claude API token and renews it before it expires, asking for a fresh identity token each time. No key is stored anywhere.

An API key takes precedence over federation, so leave `ANTHROPIC_API_KEY` unset where federation should be used. (The SDK version sibot uses skips an empty one, but Anthropic's docs warn that a variable set to an empty string can occupy its slot; unset it rather than empty it.)

Each Cloud Run service has its own federation rule, matching its own service account, so either can be revoked alone; the services' `ANTHROPIC_FEDERATION_RULE_ID`s differ and the rest is shared. `make setup` makes them through Anthropic's Admin API: each rule has the issuer `https://accounts.google.com`, the audience `https://api.anthropic.com`, the service's service account by both `sub` (its numeric unique ID) and `email` (never a subject prefix), and the scope `workspace:developer`; both rules target the same Anthropic service account, a member of the bots' workspace. Whether every Managed Agents call sibot makes, memory stores included, works under that scope is still to be checked at the first deploy.

## Master key

The credentials sibot keeps in its database (Slack tokens, the GitHub App's private key) are sealed with AES-256-GCM under a master key that lives outside the database, so a copy of the database alone doesn't give them away. Each sealed value is bound to its bot and field, and carries the key's ID.

sibot never makes the key itself: on a host whose disk doesn't survive a restart, a key made at startup would replace the old one and leave every stored credential unreadable. Make one once and keep it:

```sh
make keygen   # sibot keygen -o ~/.config/sibot/master.key: a new file, mode 0600; never overwrites
```

`make keygen SIBOT_MASTER_KEY_FILE=<path>` writes it elsewhere.

Pass it as a file with `SIBOT_MASTER_KEY_FILE` (systemd `LoadCredential`, Docker and Kubernetes secrets are files), or, where a file can't be mounted, the key itself in `SIBOT_MASTER_KEY`. `sibot keygen` without `-o` prints a key instead.

Or keep it only in Secret Manager and name its version in `SIBOT_MASTER_KEY_SECRET` (`projects/<project>/secrets/<secret>/versions/latest`): sibot reads it at startup with Application Default Credentials and keeps it in memory, so the machine has no copy. Exactly one of the three may be set. (The Cloud Run services get the same secret as a mounted file, through `SIBOT_MASTER_KEY_FILE`.)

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

sibot runs on Cloud Run as two services from one image (`Dockerfile`: a static binary on distroless, as a non-root user):

- **sibot-bot** (`sibot bot`): public, since Slack posts events to it; one instance with CPU always allocated; reads the master key from Secret Manager as a file.
- **sibot-admin** (`sibot admin`): behind IAP on the service itself, billed per request and scaled to zero.

State is in Firestore. Two commands set it all up:

```sh
make setup    # once: the project, its base infrastructure and Anthropic federation; asks as it goes
make deploy   # every release: builds the checked-out commit and deploys both services
```

### Before you start

- **Tools:** `gcloud`, `tofu` (OpenTofu), `ant` (Anthropic's CLI) and `go`. `make setup` checks for them and says how to install what is missing; with Homebrew:

  ```sh
  brew install --cask gcloud-cli
  brew install opentofu anthropics/tap/ant go
  ```

- **A Google account** that can create projects, and a billing account (`make setup` links an open one, or waits while you create one).
- **An Anthropic organization** in which you are an admin, and the workspace the bots should use. An individual Console account works too, with a few clicks in the Console instead of the Admin API (see step 7 below).
- This repository, on an up-to-date `main`.

### `make setup`

Run it once. It asks for what it needs, and remembers the answers in `deploy/setup.env` (not committed). Run it again at any time: it skips what is done, so after a failure it picks up where it stopped. In order:

1. **Tools and sign-in.** Checks the tools, and offers to run `gcloud auth login` and `gcloud auth application-default login` (OpenTofu uses the latter) if they haven't been.
2. **Project.** A new project (you choose its ID), or one you have.
3. **Billing.** Lists your open billing accounts and links the one you pick. With none, it opens the console's billing page and waits.
4. **Region.** `asia-northeast1` unless you say otherwise. It holds the services, the images and the Firestore database, whose location can never be changed.
5. **OpenTofu.** Creates the state bucket `<project>-tofu-state` (versioned, uniform bucket-level access, public access prevented), writes `deploy/terraform.tfvars` with you as the only admin and deployer, and runs `tofu init` and `tofu apply`, which shows the plan and waits for `yes`. This makes everything but the two services: the first `make deploy` makes those.
6. **Master key.** If the `sibot-master-key` secret has no value, makes a key with `sibot keygen` and puts it straight into Secret Manager; no other copy is written.
7. **Anthropic workload identity federation**, through Anthropic's Admin API. It asks you to sign in to Anthropic as an organization admin (an Admin API key won't do; it offers to run this):

   ```sh
   ant auth login --profile sibot-setup --scope org:admin
   ```

   Then you pick the bots' workspace, and it reuses the organization's Google issuer (`https://accounts.google.com`) or makes one, makes the Anthropic service account `sibot-<project>` and adds it to the workspace, and makes one federation rule per service, `sibot-<project>-bot` and `sibot-<project>-admin`, each matching its service's Google service account by both `sub` and `email`. It writes the rules' IDs into `deploy/anthropic.auto.tfvars`. See [Claude API credentials](#claude-api-credentials).

   The Admin API serves only organizations, to their admins: an individual Console account must first set up an organization on its [Organization settings](https://platform.claude.com/settings/organization) page. When the API refuses the sign-in, setup says so and offers the alternative: it prints what the two rules need (the issuer, the audience, and each service's `sub` and `email`), you make them on the Claude Console's [Workload identity](https://platform.claude.com/keys/workload-identity) page, and paste their IDs and the organization ID. Copy the values rather than typing them: a rule with a typo in the email is accepted, and fails only when its service first calls Claude (`oauth token request failed (status 401)` in `make logs`). The page's [authentication history](https://platform.claude.com/keys/workload-identity?tab=history) says which check failed; fixing the rule in place needs no redeploy.
8. **Sign-in to the admin UI.** In a project outside an organization, IAP needs an OAuth client of the project's own, which Google lets you make only in the console: see [the IAP clicks](#the-iap-clicks). In an organization there is nothing to do.
9. **`deploy/deploy.env`**, the settings `make deploy` reads.

#### The IAP clicks

`make setup` opens each page and waits:

1. **Branding** (`console.cloud.google.com/auth/branding`): Get started; App name `sibot`; your email as the support email; Audience **External**; your email as the contact; agree; Create.
2. **Audience** (`console.cloud.google.com/auth/audience`): under Test users, add yourself and everyone else in `admin_members`. While the app is in testing, only test users can sign in.
3. **Clients** (`console.cloud.google.com/auth/clients`): Create client, of type **Web application**; copy its ID and secret from the dialog (the secret may not be shown again) and paste the ID into setup.
4. Add the redirect URI setup prints (`https://iap.googleapis.com/v1/oauth/clientIds/<client ID>:handleRedirect`) to the client and save, then paste the secret (not shown).

Setup gives the client to IAP at the project level with `gcloud iap settings set`, through a file only you can read, deleted at once, and checks it with `gcloud iap settings get`. `sibot-admin` uses it once `make deploy` makes it. (The IAP page's own "Auto Generate Credentials" lives in an application's settings, and there is no application before the first deploy.)

### `make deploy`

```sh
make deploy
```

It stops with a message unless gcloud has an active account, `deploy/deploy.env` sets everything, the working tree is clean (untracked files count), and HEAD is `origin/main` after a fetch, so what ships is what CI tested. `ALLOW_UNPUSHED=1 make deploy` deploys another commit anyway, with a warning.

1. **Build.** The image is `<image repository>/sibot:<commit SHA>`. If it exists, the build is skipped; otherwise the source (without what `.gcloudignore` leaves out) goes to Cloud Build, which builds the `Dockerfile` as the build service account (`deploy/cloudbuild.yaml`), so the image is x86_64 whatever machine you run it on, labelled with the commit (`org.opencontainers.image.revision`).
2. **Deploy.** `tofu plan` of the two services and their IAM alone, with the new image. If the plan changes nothing but the services' image (and sends traffic back to the latest revision after a rollback), it is applied at once; if it changes anything else, it shows the plan and asks first. The first deploy creates the services, so it asks. `sibot-bot` is updated before `sibot-admin`, which depends on its URL; a failure in the first stops the second.
3. It prints both URLs. After the first deploy, open the admin UI as one of `admin_members` and create a bot. New bots' manifests point Slack at `<bot_url>/slack/events` already; Slack checks that URL when the app is created, which is why both services ship together.

An app made for Socket Mode needs moving by hand: under Socket Mode, turn it off; under Event Subscriptions, set the Request URL to `<bot_url>/slack/events` (Slack checks it at once); then paste the app's Signing Secret (Basic Information → App Credentials) with its bot token on the bot's Slack app tab. Bots made with a local `sibot run` stay in its SQLite file: there is no copy to Firestore, so make them again in the deployed admin UI.

`make logs` prints both services' recent logs (`gcloud run services logs read`, `LOG_LIMIT` entries each, 50 by default), with the project and region from `deploy/deploy.env`.

### Rolling back

Send each service's traffic back to an earlier revision, the admin service first (the reverse of a deploy):

```sh
gcloud run revisions list --service sibot-admin --region <region> --project <project>
gcloud run services update-traffic sibot-admin --to-revisions <revision>=100 --region <region> --project <project>
# and the same for sibot-bot
```

Traffic stays there until the next `make deploy` (or `make tofu-apply`, which shows it in the plan) sends it back to the latest revision. To roll back by code instead, revert on `main` and deploy; or check out the old commit and run `ALLOW_UNPUSHED=1 make deploy`, which skips the build when that commit's image is still in the repository (it keeps the last 10 images, and any from the last 30 days).

### What it costs

The bot service runs all the time: one instance with 1 vCPU and 512 MiB and its CPU always allocated, billed for every second of the month whether or not anyone mentions a bot. Depending on the region's prices, that is in the order of tens of US dollars a month; see [Cloud Run pricing](https://cloud.google.com/run/pricing). The admin service scales to zero and costs nearly nothing; Firestore's `(default)` database, Secret Manager, Artifact Registry and Cloud Build add little at this size.

### Reference

**What `deploy/` manages**, in OpenTofu: the APIs, the image repository, the Firestore database with its TTL policy and indexes, the master key's secret (not its value), a service account per service with only Firestore and the master key, both services, IAP access, and what `make deploy` needs (a build service account, a bucket for the uploaded source, and the deployers' rights). `.github/workflows/ci.yml` only tests: GitHub has no access to the project.

**The services and the image.** The services exist only once `var.image` is set: `make setup` leaves it empty, and `make deploy` passes the new image to `tofu plan` and then writes the deployed image to `deploy/image.auto.tfvars`, which every later apply reads. `make setup`, `make tofu-plan` and `make tofu-apply` first rewrite that file from the state, so an apply on another machine, or after the file is lost, neither rolls the services back nor deletes them. The services also have `prevent_destroy`, so an apply that would delete them fails instead. IAP access (`roles/iap.httpsResourceAccessor` for `admin_members`) is granted on the project's IAP web resources, of which `sibot-admin` is the only one, so it is in place before the service is.

**Local files**, all in `deploy/` and none committed:

| File | Written by | |
| --- | --- | --- |
| `setup.env` | `make setup` | its answers, and the IDs of what it made at Anthropic |
| `terraform.tfvars` | `make setup`, once | `project_id`, `region`, `admin_members`, `deployers`, `state_bucket`; edit it freely |
| `backend.hcl` | `make setup` | the state bucket, for `tofu init` |
| `anthropic.auto.tfvars` | `make setup` | the services' federation rules and the organization ID |
| `image.auto.tfvars` | `make deploy`, `make setup` | the image the services run |
| `deploy.env` | `make setup` | the project, region, image repository, build service account and source bucket, for `make deploy` |

To deploy from another machine, copy these files, or run `make setup` there and choose the existing project: it finds what exists, and reuses the Anthropic service account and rules by name.

**Deployers** (`deployers` in `terraform.tfvars`) can submit builds as the build service account and read logs, upload to the source bucket, read the image repository, read and write OpenTofu's state, read what the services' plan refers to (a custom role with the project, the enabled APIs, and the master key secret's metadata and IAM, never its value), and update the two services as their own service accounts; nothing else. The build service account can push to the image repository, write logs and read the source bucket. The first deploy creates the services and their IAM, which takes the project's owner; so does anything `make deploy` asks about. The state can hold sensitive values, so the state bucket is for the people who run `tofu` alone, never the services' or the build's service accounts.

**Advanced targets.** `make tofu-plan` and `make tofu-apply` run `tofu plan` and `tofu apply` in `deploy/` with `TOFU_ARGS` added, for changes to the infrastructure outside a deploy; `tofu apply` shows the plan and asks. `make tofu-init` passes the state bucket from `TF_STATE_BUCKET`, or else from `deploy/backend.hcl`. These targets, like `make setup` and `make deploy`, run `tofu` through `deploy/tofu.sh` with `GOOGLE_CLOUD_QUOTA_PROJECT` set to the project, so its API calls are billed there and not to the quota project in your Application Default Credentials, which may name another (or a deleted) project.

**Tearing down.** `make teardown` lists what goes, asks you to type the project ID, deletes the project (Google keeps it for 30 days; `gcloud projects undelete <project>` restores it) and the local files above, and prints the `ant` commands that archive the Anthropic service account and rules. The bots' Claude agents, environments and memory stores stay in the workspace.

## Development

```sh
make check            # what CI runs: make web, make lint, make test and make storybook-build
make test-firestore   # the Firestore store's tests, against the emulator
make fmt              # go fmt ./... and tofu fmt deploy
make storybook        # every admin UI screen on mock data, at http://127.0.0.1:6006
make clean            # bin/, the built UI and Storybook; never the database, keys or OpenTofu state
```

`make lint` is `go vet ./...`, `golangci-lint run` (set `GOLANGCI_LINT` to use another binary, e.g. `make lint GOLANGCI_LINT=$HOME/go/bin/golangci-lint`) and the admin UI's `npm run typecheck` and `npm run lint`. `make test` is `go test ./...`. CI runs `make check` and `make test-firestore`, so they can't drift apart.

The Firestore store's tests (the conformance suite, and the lease and TTL tests of its own) run against the Firestore emulator, and are skipped unless `FIRESTORE_EMULATOR_HOST` is set. `make test-firestore` (`scripts/test-firestore.sh`) starts the emulator on 127.0.0.1:8681 (`FIRESTORE_EMULATOR_PORT` changes it), runs `go test ./internal/store/...` against it, and stops it however the tests end. It uses gcloud's emulator if `gcloud` is installed, and otherwise the one `firebase-tools` downloads, which you fetch once:

```sh
npx firebase-tools setup:emulators:firestore
```

The emulator needs Java. The `firebase-tools` jar takes 21 or newer, as `java` on `PATH` or named by `JAVA` (for Homebrew's: `make test-firestore JAVA=/opt/homebrew/opt/openjdk@21/bin/java`). gcloud's current emulator takes 25 or newer, and only from `PATH` (for Homebrew's latest: `PATH="/opt/homebrew/opt/openjdk/bin:$PATH" make test-firestore`).

For UI work, `make storybook` shows every screen without a running sibot: each story opens the whole admin UI at one page and state (a bot detail tab, an empty list, a load that never finishes, an API error, inputs long enough to break the layout), and [MSW](https://mswjs.io) answers its API calls from made-up data. The toolbar switches between Japanese and English and between light and dark; the viewport button tries phone widths. Saves go to an in-memory copy of the data that the next story starts afresh. `make storybook-build` writes the static Storybook to `web/storybook-static/`, and `make check` runs it so that a story that no longer compiles fails CI; `web/README.md` says where the stories and the mock data live.

To work against a real sibot instead, run `make run` and, alongside it, `make dev-web` (`npm run dev` in `web/`); Vite proxies `/api` to `SIBOT_ADMIN_ADDR`, `127.0.0.1:8484` unless set.
