package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Settings are the global defaults; each bot can override some of them.
type Settings struct {
	// ThreadIdleArchive is how long a thread stays quiet before its session
	// is archived, for bots that don't set their own.
	ThreadIdleArchive time.Duration
	// DefaultModel is the model a new bot starts with.
	DefaultModel string
}

const (
	DefaultThreadIdleArchive = 72 * time.Hour
	DefaultModel             = "claude-opus-5-5"
	// MinThreadIdleArchive catches a unit typo like "72s".
	MinThreadIdleArchive = time.Minute
)

const (
	settingIdle  = "thread_idle_archive_ms"
	settingModel = "default_model"
)

// GetSettings returns the defaults for what was never saved.
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	out := Settings{ThreadIdleArchive: DefaultThreadIdleArchive, DefaultModel: DefaultModel}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return Settings{}, fmt.Errorf("store: get settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Settings{}, fmt.Errorf("store: get settings: %w", err)
		}
		switch k {
		case settingIdle:
			var ms int64
			if _, err := fmt.Sscan(v, &ms); err != nil {
				return Settings{}, fmt.Errorf("store: get settings: %s = %q: %w", k, v, err)
			}
			out.ThreadIdleArchive = time.Duration(ms) * time.Millisecond
		case settingModel:
			out.DefaultModel = v
		}
	}
	if err := rows.Err(); err != nil {
		return Settings{}, fmt.Errorf("store: get settings: %w", err)
	}
	return out, nil
}

func (s *Store) SaveSettings(ctx context.Context, set Settings) error {
	if set.ThreadIdleArchive < MinThreadIdleArchive {
		return fmt.Errorf("store: save settings: thread_idle_archive %s is shorter than %s", set.ThreadIdleArchive, MinThreadIdleArchive)
	}
	if set.DefaultModel == "" {
		return fmt.Errorf("store: save settings: empty default model")
	}
	return s.tx(ctx, "save settings", func(tx *sql.Tx) error {
		for k, v := range map[string]string{
			settingIdle:  fmt.Sprint(set.ThreadIdleArchive.Milliseconds()),
			settingModel: set.DefaultModel,
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
				return err
			}
		}
		return nil
	})
}
