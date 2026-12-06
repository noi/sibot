package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// migrations[i] takes the schema from version i to i+1; PRAGMA user_version
// holds the current version. Append only: never edit a migration that has
// shipped, since existing databases have already run it.
var migrations = []string{
	// 1: bots and their threads. (Schemas from before many bots per process
	// were dropped rather than migrated: nobody ran them.)
	`
CREATE TABLE bots (
	id                  TEXT    PRIMARY KEY,
	name                TEXT    NOT NULL,
	description         TEXT    NOT NULL DEFAULT '',
	enabled             INTEGER NOT NULL DEFAULT 0,
	-- Milliseconds; NULL inherits the global default.
	thread_idle_archive INTEGER,
	agent_id            TEXT    NOT NULL DEFAULT '',
	environment_id      TEXT    NOT NULL DEFAULT '',
	memory_store_id     TEXT    NOT NULL DEFAULT '',
	-- NULL follows the agent's latest version.
	pinned_version      INTEGER,
	memory_enabled      INTEGER NOT NULL DEFAULT 0,
	memory_access       TEXT    NOT NULL DEFAULT 'read_write',
	memory_instructions TEXT    NOT NULL DEFAULT '',
	created_at          INTEGER NOT NULL,
	updated_at          INTEGER NOT NULL,
	deleted_at          INTEGER
) STRICT;

CREATE UNIQUE INDEX bots_by_name ON bots (name) WHERE deleted_at IS NULL;

-- The tokens are sealed with the master key (internal/secret).
CREATE TABLE bot_slack (
	bot_id        TEXT    PRIMARY KEY REFERENCES bots (id),
	bot_token     BLOB    NOT NULL,
	app_token     BLOB    NOT NULL,
	key_id        TEXT    NOT NULL,
	team_id       TEXT    NOT NULL,
	team_name     TEXT    NOT NULL,
	team_domain   TEXT    NOT NULL,
	bot_user_id   TEXT    NOT NULL,
	bot_user_name TEXT    NOT NULL,
	app_id        TEXT    NOT NULL,
	updated_at    INTEGER NOT NULL
) STRICT;

-- Socket Mode spreads an app's events over its connections, so two bots
-- with one app would each get a share of the other's messages.
CREATE UNIQUE INDEX bot_slack_by_app ON bot_slack (app_id);

CREATE TABLE bot_channels (
	bot_id     TEXT NOT NULL REFERENCES bots (id),
	channel_id TEXT NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	mode       TEXT NOT NULL DEFAULT 'thread',
	PRIMARY KEY (bot_id, channel_id)
) STRICT;

CREATE TABLE bot_users (
	bot_id  TEXT NOT NULL REFERENCES bots (id),
	user_id TEXT NOT NULL,
	name    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (bot_id, user_id)
) STRICT;

-- A version of the bot's agent that isn't listed here was made outside
-- sibot (in the Console).
CREATE TABLE agent_versions (
	bot_id        TEXT    NOT NULL REFERENCES bots (id),
	version       INTEGER NOT NULL,
	summary       TEXT    NOT NULL DEFAULT '',
	fixed_version INTEGER NOT NULL,
	created_at    INTEGER NOT NULL,
	PRIMARY KEY (bot_id, version)
) STRICT;

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT;

-- One bot's session in one Slack thread; two bots mentioned in a thread
-- each have their own.
CREATE TABLE threads (
	bot_id         TEXT    NOT NULL,
	team_id        TEXT    NOT NULL,
	channel_id     TEXT    NOT NULL,
	root_ts        TEXT    NOT NULL,
	session_id     TEXT    NOT NULL,
	started_by     TEXT    NOT NULL DEFAULT '',
	turns          INTEGER NOT NULL DEFAULT 0,
	created_at     INTEGER NOT NULL,
	last_active_at INTEGER NOT NULL,
	archived_at    INTEGER,
	-- The newest message the session has been sent.
	seen_ts        TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (bot_id, team_id, channel_id, root_ts)
) STRICT;

CREATE INDEX threads_idle ON threads (bot_id, last_active_at) WHERE archived_at IS NULL;
CREATE INDEX threads_by_session ON threads (session_id);

CREATE TABLE seen_events (
	bot_id   TEXT    NOT NULL,
	event_id TEXT    NOT NULL,
	seen_at  INTEGER NOT NULL,
	PRIMARY KEY (bot_id, event_id)
) STRICT;

CREATE INDEX seen_events_by_time ON seen_events (seen_at);
`,
	// 2: the GitHub App, and the repositories each bot mounts through it.
	`
-- sibot has one App: bots are kept apart by the tokens minted for each,
-- each limited to one repository. The private key is sealed with the master
-- key (internal/secret).
CREATE TABLE github_app (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	app_id         INTEGER NOT NULL,
	slug           TEXT    NOT NULL,
	private_key    BLOB    NOT NULL,
	key_id         TEXT    NOT NULL,
	key_updated_at INTEGER NOT NULL,
	created_at     INTEGER NOT NULL
) STRICT;

-- installation_id is one of the App's installations.
CREATE TABLE bot_repositories (
	bot_id          TEXT    NOT NULL REFERENCES bots (id),
	id              TEXT    NOT NULL,
	full_name       TEXT    NOT NULL,
	installation_id INTEGER NOT NULL,
	permission      TEXT    NOT NULL,
	branch          TEXT    NOT NULL DEFAULT '',
	commit_sha      TEXT    NOT NULL DEFAULT '',
	mount_path      TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (bot_id, id),
	UNIQUE (bot_id, full_name)
) STRICT;
`,
	// 3: an explicit scope for channels and users, so that removing the last
	// listed one never widens access; and no per-channel mode, which only
	// ever had one value.
	`
ALTER TABLE bot_channels DROP COLUMN mode;

-- 'all' answers in every channel the bot is a member of; 'listed' only in
-- bot_channels, so in none while that is empty. Existing bots keep their
-- list.
ALTER TABLE bots ADD COLUMN channel_scope TEXT NOT NULL DEFAULT 'listed' CHECK (channel_scope IN ('all', 'listed'));

-- Likewise for bot_users. An empty list used to mean everyone, so the bots
-- that have one become 'listed' and the rest stay 'all'.
ALTER TABLE bots ADD COLUMN user_scope TEXT NOT NULL DEFAULT 'all' CHECK (user_scope IN ('all', 'listed'));
UPDATE bots SET user_scope = 'listed' WHERE id IN (SELECT bot_id FROM bot_users);
`,
	// 4: the language of each bot's prompts, which sibot's fixed part comes
	// in. Bots so far were made in English. No CHECK on the values: a new
	// language would need the table rebuilt; internal/manage checks them.
	`
ALTER TABLE bots ADD COLUMN prompt_language TEXT NOT NULL DEFAULT 'en';

-- The language of the fixed part a version was made with, next to its
-- version.
ALTER TABLE agent_versions ADD COLUMN fixed_language TEXT NOT NULL DEFAULT 'en';
`,
	// 5: what the process running the bots reports about each, for the
	// admin UI when it runs in another process; and a counter of the writes
	// running bots depend on, which WatchChanges polls.
	`
CREATE TABLE bot_status (
	bot_id      TEXT    PRIMARY KEY,
	state       TEXT    NOT NULL,
	message     TEXT    NOT NULL DEFAULT '',
	since       INTEGER NOT NULL,
	reported_at INTEGER NOT NULL
) STRICT;

CREATE TABLE changes (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	version INTEGER NOT NULL
) STRICT;
INSERT INTO changes (id, version) VALUES (1, 0);
` + changeTriggers("bots", "bot_slack", "bot_channels", "bot_users", "bot_repositories", "settings", "github_app"),
	// 6: the signing secret that verifies Slack's HTTP requests, sealed like
	// the tokens; NULL until saved. An empty app_token is one not saved:
	// only Socket Mode needs it.
	`
ALTER TABLE bot_slack ADD COLUMN signing_secret BLOB;
`,
	// 7: each bot's Google Cloud access, and what the process running the
	// bots last found about its service account. Check results are kept
	// apart and out of changes, so writing them doesn't wake the watchers.
	`
CREATE TABLE bot_gcp (
	bot_id             TEXT    PRIMARY KEY REFERENCES bots (id),
	service_account    TEXT    NOT NULL DEFAULT '',
	-- JSON: {"<service>": {"Enabled": bool, "Settings": {"<field>": [...]}}}
	services           TEXT    NOT NULL DEFAULT '{}',
	vault_id           TEXT    NOT NULL DEFAULT '',
	credential_id      TEXT    NOT NULL DEFAULT '',
	check_requested_at INTEGER,
	revoked_at         INTEGER,
	updated_at         INTEGER NOT NULL
) STRICT;

CREATE TABLE bot_gcp_check (
	bot_id        TEXT    PRIMARY KEY,
	requested_at  INTEGER,
	checked_at    INTEGER,
	error         TEXT    NOT NULL DEFAULT '',
	-- JSON: [store.GCPFinding]
	findings      TEXT    NOT NULL DEFAULT '[]',
	turn_error    TEXT    NOT NULL DEFAULT '',
	turn_error_at INTEGER
) STRICT;
` + changeTriggers("bot_gcp"),
}

// changeTriggers counts every insert, update and delete on the tables in
// changes.version. Its output is part of migrations 5 and 7, so it must not
// change.
func changeTriggers(tables ...string) string {
	var b strings.Builder
	for _, t := range tables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			fmt.Fprintf(&b, "CREATE TRIGGER %s_%s_changes AFTER %s ON %s BEGIN UPDATE changes SET version = version + 1; END;\n",
				t, strings.ToLower(op), op, t)
		}
	}
	return b.String()
}

func migrate(ctx context.Context, db *sql.DB, migrations []string) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("schema version %d is newer than this sibot knows (%d): run a newer sibot or restore a backup",
			version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		if err := migrateOne(ctx, db, i+1, migrations[i]); err != nil {
			return fmt.Errorf("migrate to schema version %d: %w", i+1, err)
		}
	}
	return nil
}

// user_version is part of the database header, so setting it inside the
// transaction commits or rolls back together with the migration.
func migrateOne(ctx context.Context, db *sql.DB, to int, stmts string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, stmts); err != nil {
		return err
	}
	// PRAGMA takes no bind parameters.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", to)); err != nil {
		return err
	}
	return tx.Commit()
}
