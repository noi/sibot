package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/store"
)

const (
	settingIdle  = "thread_idle_archive_ms"
	settingModel = "default_model"
)

func (s *Store) GetSettings(ctx context.Context) (store.Settings, error) {
	out := store.DefaultSettings()
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return store.Settings{}, fmt.Errorf("store: get settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return store.Settings{}, fmt.Errorf("store: get settings: %w", err)
		}
		switch k {
		case settingIdle:
			var ms int64
			if _, err := fmt.Sscan(v, &ms); err != nil {
				return store.Settings{}, fmt.Errorf("store: get settings: %s = %q: %w", k, v, err)
			}
			out.ThreadIdleArchive = time.Duration(ms) * time.Millisecond
		case settingModel:
			out.DefaultModel = v
		}
	}
	if err := rows.Err(); err != nil {
		return store.Settings{}, fmt.Errorf("store: get settings: %w", err)
	}
	return out, nil
}

func (s *Store) SaveSettings(ctx context.Context, set store.Settings) error {
	if err := store.CheckSettings(set); err != nil {
		return fmt.Errorf("store: save settings: %w", err)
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
