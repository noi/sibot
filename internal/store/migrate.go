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
