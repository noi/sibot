package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations[i] takes the schema from version i to i+1; PRAGMA user_version
// holds the current version. Append only: never edit a migration that has
// shipped, since existing databases have already run it.
var migrations = []string{
	// 1: initial schema.
	`
CREATE TABLE threads (
	team_id        TEXT    NOT NULL,
	channel_id     TEXT    NOT NULL,
	root_ts        TEXT    NOT NULL,
	session_id     TEXT    NOT NULL,
	created_at     INTEGER NOT NULL,
	last_active_at INTEGER NOT NULL,
	archived_at    INTEGER,
	PRIMARY KEY (team_id, channel_id, root_ts)
) STRICT;

-- HasActiveThread looks up without the team.
CREATE INDEX threads_by_channel ON threads (channel_id, root_ts);
CREATE INDEX threads_idle ON threads (last_active_at) WHERE archived_at IS NULL;

CREATE TABLE seen_events (
	event_id TEXT    PRIMARY KEY,
	seen_at  INTEGER NOT NULL
) STRICT;

CREATE INDEX seen_events_by_time ON seen_events (seen_at);

CREATE TABLE provisions (
	name             TEXT    PRIMARY KEY,
	agent_id         TEXT    NOT NULL,
	agent_version    INTEGER NOT NULL,
	agent_hash       TEXT    NOT NULL,
	environment_id   TEXT    NOT NULL,
	environment_hash TEXT    NOT NULL,
	updated_at       INTEGER NOT NULL
) STRICT;
`,
	// 2: the newest message the session has seen; the bot no longer looks
	// threads up without the team.
	`
ALTER TABLE threads ADD COLUMN seen_ts TEXT NOT NULL DEFAULT '';
DROP INDEX threads_by_channel;
`,
	// 3: many bots per process. Threads and seen events belong to a bot;
	// the existing ones, from the single bot of config.yaml, get the empty
	// bot ID.
	`
CREATE TABLE bots (
	id                  TEXT    PRIMARY KEY,
	name                TEXT    NOT NULL,
	description         TEXT    NOT NULL DEFAULT '',
	enabled             INTEGER NOT NULL DEFAULT 0,
	-- Milliseconds; NULL inherits the global default.
	thread_idle_archive INTEGER,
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

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT;

CREATE TABLE threads_v3 (
	bot_id         TEXT    NOT NULL,
	team_id        TEXT    NOT NULL,
	channel_id     TEXT    NOT NULL,
	root_ts        TEXT    NOT NULL,
	session_id     TEXT    NOT NULL,
	created_at     INTEGER NOT NULL,
	last_active_at INTEGER NOT NULL,
	archived_at    INTEGER,
	seen_ts        TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (bot_id, team_id, channel_id, root_ts)
) STRICT;
INSERT INTO threads_v3
SELECT '', team_id, channel_id, root_ts, session_id, created_at, last_active_at, archived_at, seen_ts FROM threads;
DROP TABLE threads;
ALTER TABLE threads_v3 RENAME TO threads;
CREATE INDEX threads_idle ON threads (bot_id, last_active_at) WHERE archived_at IS NULL;

CREATE TABLE seen_events_v3 (
	bot_id   TEXT    NOT NULL,
	event_id TEXT    NOT NULL,
	seen_at  INTEGER NOT NULL,
	PRIMARY KEY (bot_id, event_id)
) STRICT;
INSERT INTO seen_events_v3 SELECT '', event_id, seen_at FROM seen_events;
DROP TABLE seen_events;
ALTER TABLE seen_events_v3 RENAME TO seen_events;
CREATE INDEX seen_events_by_time ON seen_events (seen_at);
`,
	// 4: each bot's Claude resources, and the agent versions sibot made.
	`
ALTER TABLE bots ADD COLUMN agent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bots ADD COLUMN environment_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bots ADD COLUMN memory_store_id TEXT NOT NULL DEFAULT '';
-- NULL follows the agent's latest version.
ALTER TABLE bots ADD COLUMN pinned_version INTEGER;
ALTER TABLE bots ADD COLUMN memory_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bots ADD COLUMN memory_access TEXT NOT NULL DEFAULT 'read_write';
ALTER TABLE bots ADD COLUMN memory_instructions TEXT NOT NULL DEFAULT '';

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
`,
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
