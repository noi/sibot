package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/store"
)

func (s *Store) GetGCP(ctx context.Context, botID string) (store.GCP, error) {
	if _, err := s.GetBot(ctx, botID); err != nil {
		return store.GCP{}, fmt.Errorf("store: get GCP of bot %s: %w", botID, err)
	}
	g, err := scanGCP(s.db.QueryRowContext(ctx, gcpSelect+` WHERE g.bot_id = ?`, botID), nil)
	if errors.Is(err, sql.ErrNoRows) {
		return store.GCP{}, nil
	}
	if err != nil {
		return store.GCP{}, fmt.Errorf("store: get GCP of bot %s: %w", botID, err)
	}
	return g, nil
}

const gcpSelect = `
SELECT g.service_account, g.services, g.vault_id, g.credential_id, g.check_requested_at, g.revoked_at, g.updated_at, g.bot_id
FROM bot_gcp g JOIN bots b ON b.id = g.bot_id AND b.deleted_at IS NULL`

func (s *Store) ListGCP(ctx context.Context) (map[string]store.GCP, error) {
	rows, err := s.db.QueryContext(ctx, gcpSelect)
	if err != nil {
		return nil, fmt.Errorf("store: list GCP: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]store.GCP{}
	for rows.Next() {
		var id string
		g, err := scanGCP(rows, &id)
		if err != nil {
			return nil, fmt.Errorf("store: list GCP: %w", err)
		}
		out[id] = g
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list GCP: %w", err)
	}
	return out, nil
}

func scanGCP(r scanner, id *string) (store.GCP, error) {
	var (
		g                  store.GCP
		services           string
		requested, revoked sql.NullInt64
		updated            int64
		botID              string
	)
	if err := r.Scan(&g.ServiceAccount, &services, &g.VaultID, &g.CredentialID, &requested, &revoked, &updated, &botID); err != nil {
		return store.GCP{}, err
	}
	if err := json.Unmarshal([]byte(services), &g.Services); err != nil {
		return store.GCP{}, fmt.Errorf("services: %w", err)
	}
	if len(g.Services) == 0 {
		g.Services = nil
	}
	g.CheckRequestedAt = nullTime(requested)
	g.RevokedAt = nullTime(revoked)
	g.UpdatedAt = fromMillis(updated)
	if id != nil {
		*id = botID
	}
	return g, nil
}

// upsertGCP writes the columns set assigns (as "col = ?" with args) to the
// bot's row, making it if needed, once the bot is known to be live.
func (s *Store) upsertGCP(ctx context.Context, op, botID string, cols []string, args ...any) error {
	return s.tx(ctx, op, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM bots WHERE id = ? AND deleted_at IS NULL`, botID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.nowMillis()
		if _, err := tx.ExecContext(ctx, `INSERT INTO bot_gcp (bot_id, updated_at) VALUES (?, ?) ON CONFLICT (bot_id) DO NOTHING`, botID, now); err != nil {
			return err
		}
		set := "updated_at = ?"
		for _, c := range cols {
			set += ", " + c + " = ?"
		}
		_, err = tx.ExecContext(ctx, `UPDATE bot_gcp SET `+set+` WHERE bot_id = ?`, append(append([]any{now}, args...), botID)...)
		return err
	})
}

func (s *Store) SaveGCPSettings(ctx context.Context, botID string, set store.GCPSettings, revoke bool) error {
	services := set.Services
	if services == nil {
		services = map[string]store.GCPService{}
	}
	data, err := json.Marshal(services)
	if err != nil {
		return fmt.Errorf("store: save GCP settings of bot %s: %w", botID, err)
	}
	now := s.nowMillis()
	cols := []string{"service_account", "services", "check_requested_at"}
	args := []any{set.ServiceAccount, string(data), now}
	if revoke {
		cols = append(cols, "revoked_at")
		args = append(args, now)
	}
	return s.upsertGCP(ctx, "save GCP settings of bot "+botID, botID, cols, args...)
}

func (s *Store) SaveGCPResources(ctx context.Context, botID, vaultID, credentialID string) error {
	return s.upsertGCP(ctx, "save GCP resources of bot "+botID, botID, []string{"vault_id", "credential_id"}, vaultID, credentialID)
}

func (s *Store) RequestGCPCheck(ctx context.Context, botID string) error {
	return s.upsertGCP(ctx, "request GCP check of bot "+botID, botID, []string{"check_requested_at"}, s.nowMillis())
}

// checkRow upserts the bot's check row with set, once the bot is known to
// be live.
func (s *Store) checkRow(ctx context.Context, op, botID, set string, args ...any) error {
	return s.tx(ctx, op, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM bots WHERE id = ? AND deleted_at IS NULL`, botID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO bot_gcp_check (bot_id) VALUES (?) ON CONFLICT (bot_id) DO NOTHING`, botID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE bot_gcp_check SET `+set+` WHERE bot_id = ?`, append(args, botID)...)
		return err
	})
}

func (s *Store) SaveGCPCheck(ctx context.Context, botID string, c store.GCPCheck) error {
	findings := c.Findings
	if findings == nil {
		findings = []store.GCPFinding{}
	}
	data, err := json.Marshal(findings)
	if err != nil {
		return fmt.Errorf("store: save GCP check of bot %s: %w", botID, err)
	}
	return s.checkRow(ctx, "save GCP check of bot "+botID, botID,
		`requested_at = ?, checked_at = ?, error = ?, findings = ?`,
		millisOrNull(c.RequestedAt), s.nowMillis(), c.Error, string(data))
}

func (s *Store) SaveGCPTurnError(ctx context.Context, botID, msg string) error {
	at := sql.NullInt64{}
	if msg != "" {
		at = sql.NullInt64{Int64: s.nowMillis(), Valid: true}
	}
	return s.checkRow(ctx, "save GCP turn error of bot "+botID, botID, `turn_error = ?, turn_error_at = ?`, msg, at)
}

func (s *Store) GetGCPCheck(ctx context.Context, botID string) (store.GCPCheck, error) {
	var (
		c                          store.GCPCheck
		requested, checked, turnAt sql.NullInt64
		findings                   string
	)
	err := s.db.QueryRowContext(ctx, `
SELECT requested_at, checked_at, error, findings, turn_error, turn_error_at FROM bot_gcp_check WHERE bot_id = ?`, botID).
		Scan(&requested, &checked, &c.Error, &findings, &c.TurnError, &turnAt)
	if errors.Is(err, sql.ErrNoRows) {
		return store.GCPCheck{}, nil
	}
	if err != nil {
		return store.GCPCheck{}, fmt.Errorf("store: get GCP check of bot %s: %w", botID, err)
	}
	if err := json.Unmarshal([]byte(findings), &c.Findings); err != nil {
		return store.GCPCheck{}, fmt.Errorf("store: get GCP check of bot %s: findings: %w", botID, err)
	}
	if len(c.Findings) == 0 {
		c.Findings = nil
	}
	c.RequestedAt, c.CheckedAt, c.TurnErrorAt = nullTime(requested), nullTime(checked), nullTime(turnAt)
	return c, nil
}

func nullTime(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return fromMillis(v.Int64)
}

func millisOrNull(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixMilli(), Valid: true}
}
