package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/store"
)

// CreateBot adds a bot. b.ID must come from NewBotID; the caller picks it so
// it can name the bot's Claude resources before the bot is saved.
func (s *Store) CreateBot(ctx context.Context, b store.Bot) (store.Bot, error) {
	if !store.ValidBotID(b.ID) || b.Name == "" {
		return store.Bot{}, fmt.Errorf("store: create bot: invalid ID %q or empty name", b.ID)
	}
	now := s.nowMillis()
	if b.PromptLanguage == "" {
		b.PromptLanguage = "en"
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO bots (id, name, description, enabled, thread_idle_archive, prompt_language, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Name, b.Description, b.Enabled, nullDuration(b.ThreadIdleArchive), b.PromptLanguage, now, now)
	if isUnique(err) {
		return store.Bot{}, fmt.Errorf("store: create bot %q: %w", b.Name, store.ErrNameTaken)
	}
	if err != nil {
		return store.Bot{}, fmt.Errorf("store: create bot %q: %w", b.Name, err)
	}
	b.CreatedAt, b.UpdatedAt = fromMillis(now), fromMillis(now)
	b.Memory = store.MemorySettings{Access: "read_write"}
	b.ChannelScope, b.UserScope = store.ScopeListed, store.ScopeAll
	return b, nil
}

// SaveResources records the bot's Claude resources. An empty ID leaves the
// one already saved, so they can be saved one at a time as they are made.
func (s *Store) SaveResources(ctx context.Context, botID, agentID, environmentID, memoryStoreID string) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE bots SET
	agent_id = CASE WHEN ? = '' THEN agent_id ELSE ? END,
	environment_id = CASE WHEN ? = '' THEN environment_id ELSE ? END,
	memory_store_id = CASE WHEN ? = '' THEN memory_store_id ELSE ? END,
	updated_at = ?
WHERE id = ? AND deleted_at IS NULL`,
		agentID, agentID, environmentID, environmentID, memoryStoreID, memoryStoreID, s.nowMillis(), botID)
	return expectOne(res, err, "save resources of bot "+botID)
}

// SetPinnedVersion pins the agent version new sessions use; 0 follows the
// latest.
func (s *Store) SetPinnedVersion(ctx context.Context, botID string, version int) error {
	if version < 0 {
		return fmt.Errorf("store: pin bot %s: version %d", botID, version)
	}
	pinned := sql.NullInt64{Int64: int64(version), Valid: version > 0}
	res, err := s.db.ExecContext(ctx, `UPDATE bots SET pinned_version = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		pinned, s.nowMillis(), botID)
	return expectOne(res, err, "pin bot "+botID)
}

func (s *Store) SetPromptLanguage(ctx context.Context, botID, lang string) error {
	if lang == "" {
		return fmt.Errorf("store: set prompt language of bot %s: empty", botID)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE bots SET prompt_language = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		lang, s.nowMillis(), botID)
	return expectOne(res, err, "set prompt language of bot "+botID)
}

func (s *Store) SetMemory(ctx context.Context, botID string, m store.MemorySettings) error {
	if m.Access != "read_write" && m.Access != "read_only" {
		return fmt.Errorf("store: set memory of bot %s: access %q", botID, m.Access)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE bots SET memory_enabled = ?, memory_access = ?, memory_instructions = ?, updated_at = ?
WHERE id = ? AND deleted_at IS NULL`, m.Enabled, m.Access, m.Instructions, s.nowMillis(), botID)
	return expectOne(res, err, "set memory of bot "+botID)
}

func (s *Store) RecordAgentVersion(ctx context.Context, botID string, v store.AgentVersion) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO agent_versions (bot_id, version, summary, fixed_version, fixed_language, created_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (bot_id, version) DO UPDATE SET
	summary = excluded.summary, fixed_version = excluded.fixed_version, fixed_language = excluded.fixed_language`,
		botID, v.Version, v.Summary, v.FixedVersion, cmp.Or(v.FixedLanguage, "en"), s.nowMillis())
	if err != nil {
		return fmt.Errorf("store: record version %d of bot %s: %w", v.Version, botID, err)
	}
	return nil
}

// ListAgentVersions returns the versions sibot made for the bot, by version.
func (s *Store) ListAgentVersions(ctx context.Context, botID string) (map[int]store.AgentVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, summary, fixed_version, fixed_language, created_at FROM agent_versions WHERE bot_id = ?`, botID)
	if err != nil {
		return nil, fmt.Errorf("store: list agent versions of bot %s: %w", botID, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int]store.AgentVersion{}
	for rows.Next() {
		var (
			v       store.AgentVersion
			created int64
		)
		if err := rows.Scan(&v.Version, &v.Summary, &v.FixedVersion, &v.FixedLanguage, &created); err != nil {
			return nil, fmt.Errorf("store: list agent versions of bot %s: %w", botID, err)
		}
		v.CreatedAt = fromMillis(created)
		out[v.Version] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list agent versions of bot %s: %w", botID, err)
	}
	return out, nil
}

// GetBot returns store.ErrNotFound for a deleted bot.
func (s *Store) GetBot(ctx context.Context, id string) (store.Bot, error) {
	b, err := scanBot(s.db.QueryRowContext(ctx, `
SELECT id, name, description, enabled, thread_idle_archive, created_at, updated_at,
	agent_id, environment_id, memory_store_id, pinned_version, memory_enabled, memory_access, memory_instructions,
	channel_scope, user_scope, prompt_language
FROM bots WHERE id = ? AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return store.Bot{}, fmt.Errorf("store: get bot %s: %w", id, store.ErrNotFound)
	}
	if err != nil {
		return store.Bot{}, fmt.Errorf("store: get bot %s: %w", id, err)
	}
	return b, nil
}

// ListBots returns the bots that aren't deleted, oldest first.
func (s *Store) ListBots(ctx context.Context) ([]store.Bot, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, description, enabled, thread_idle_archive, created_at, updated_at,
	agent_id, environment_id, memory_store_id, pinned_version, memory_enabled, memory_access, memory_instructions,
	channel_scope, user_scope, prompt_language
FROM bots WHERE deleted_at IS NULL ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list bots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.Bot
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list bots: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list bots: %w", err)
	}
	return out, nil
}

// UpdateBot saves the name, description, Enabled and ThreadIdleArchive of b.
func (s *Store) UpdateBot(ctx context.Context, b store.Bot) error {
	if b.Name == "" {
		return fmt.Errorf("store: update bot %s: empty name", b.ID)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE bots SET name = ?, description = ?, enabled = ?, thread_idle_archive = ?, updated_at = ?
WHERE id = ? AND deleted_at IS NULL`,
		b.Name, b.Description, b.Enabled, nullDuration(b.ThreadIdleArchive), s.nowMillis(), b.ID)
	if isUnique(err) {
		return fmt.Errorf("store: update bot %s: %w", b.ID, store.ErrNameTaken)
	}
	return expectOne(res, err, "update bot "+b.ID)
}

// DeleteBot marks the bot deleted and forgets its Slack tokens and access
// lists. Its row stays, with its threads, so what it did can still be looked
// up and its ID is never reused.
func (s *Store) DeleteBot(ctx context.Context, id string) error {
	return s.tx(ctx, "delete bot "+id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE bots SET deleted_at = ?, enabled = 0 WHERE id = ? AND deleted_at IS NULL`,
			s.nowMillis(), id)
		if err := expectOne(res, err, "mark deleted"); err != nil {
			return err
		}
		for _, table := range []string{"bot_slack", "bot_channels", "bot_users", "bot_repositories", "bot_gcp", "bot_gcp_check"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE bot_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func scanBot(r scanner) (store.Bot, error) {
	var (
		b                store.Bot
		idle, pinned     sql.NullInt64
		created, updated int64
	)
	if err := r.Scan(&b.ID, &b.Name, &b.Description, &b.Enabled, &idle, &created, &updated,
		&b.AgentID, &b.EnvironmentID, &b.MemoryStoreID, &pinned, &b.Memory.Enabled, &b.Memory.Access, &b.Memory.Instructions,
		&b.ChannelScope, &b.UserScope, &b.PromptLanguage); err != nil {
		return store.Bot{}, err
	}
	b.PinnedVersion = int(pinned.Int64)
	if idle.Valid {
		b.ThreadIdleArchive = time.Duration(idle.Int64) * time.Millisecond
	}
	b.CreatedAt, b.UpdatedAt = fromMillis(created), fromMillis(updated)
	return b, nil
}

// sealOptional seals a token that may be unset; an unset one is stored
// empty (app_token predates optional tokens and is NOT NULL).
func (s *Store) sealOptional(v, botID, field string) []byte {
	if v == "" {
		return []byte{}
	}
	return s.key.Seal([]byte(v), store.TokenAAD(botID, field))
}

func (s *Store) openOptional(sealed []byte, botID, field string) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	v, err := s.key.Open(sealed, store.TokenAAD(botID, field))
	return string(v), err
}

func (s *Store) SaveSlack(ctx context.Context, botID string, app store.SlackApp, tok store.SlackTokens) error {
	if s.key == nil {
		return fmt.Errorf("store: save Slack tokens of bot %s: %w", botID, store.ErrNoKey)
	}
	if err := store.CheckSlack(app, tok); err != nil {
		return fmt.Errorf("store: save Slack tokens of bot %s: %w", botID, err)
	}
	botTok := s.key.Seal([]byte(tok.BotToken), store.TokenAAD(botID, store.FieldBotToken))
	appTok := s.sealOptional(tok.AppToken, botID, store.FieldAppToken)
	secret := s.sealOptional(tok.SigningSecret, botID, store.FieldSigningSecret)
	err := s.tx(ctx, "save Slack tokens of bot "+botID, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM bots WHERE id = ? AND deleted_at IS NULL`, botID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return store.ErrNotFound
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO bot_slack (bot_id, bot_token, app_token, signing_secret, key_id, team_id, team_name, team_domain,
	bot_user_id, bot_user_name, app_id, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (bot_id) DO UPDATE SET
	bot_token = excluded.bot_token, app_token = excluded.app_token, signing_secret = excluded.signing_secret,
	key_id = excluded.key_id,
	team_id = excluded.team_id, team_name = excluded.team_name, team_domain = excluded.team_domain,
	bot_user_id = excluded.bot_user_id, bot_user_name = excluded.bot_user_name,
	app_id = excluded.app_id, updated_at = excluded.updated_at`,
			botID, botTok, appTok, secret, s.key.ID(), app.TeamID, app.TeamName, app.TeamDomain,
			app.BotUserID, app.BotUserName, app.AppID, s.nowMillis())
		return err
	})
	if isUnique(err) {
		return fmt.Errorf("store: save Slack tokens of bot %s: %w", botID, store.ErrSlackAppTaken)
	}
	return err
}

func (s *Store) GetSlackApp(ctx context.Context, botID string) (store.SlackApp, error) {
	var (
		a       store.SlackApp
		updated int64
	)
	err := s.db.QueryRowContext(ctx, `
SELECT team_id, team_name, team_domain, bot_user_id, bot_user_name, app_id, updated_at,
	length(app_token) > 0, coalesce(length(signing_secret), 0) > 0
FROM bot_slack WHERE bot_id = ?`, botID).
		Scan(&a.TeamID, &a.TeamName, &a.TeamDomain, &a.BotUserID, &a.BotUserName, &a.AppID, &updated, &a.AppTokenSet, &a.SigningSecretSet)
	if errors.Is(err, sql.ErrNoRows) {
		return store.SlackApp{}, fmt.Errorf("store: get Slack app of bot %s: %w", botID, store.ErrNotFound)
	}
	if err != nil {
		return store.SlackApp{}, fmt.Errorf("store: get Slack app of bot %s: %w", botID, err)
	}
	a.UpdatedAt = fromMillis(updated)
	return a, nil
}

func (s *Store) GetSlackTokens(ctx context.Context, botID string) (store.SlackTokens, error) {
	if s.key == nil {
		return store.SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, store.ErrNoKey)
	}
	var botTok, appTok, secret []byte
	err := s.db.QueryRowContext(ctx, `SELECT bot_token, app_token, signing_secret FROM bot_slack WHERE bot_id = ?`, botID).Scan(&botTok, &appTok, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return store.SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, store.ErrNotFound)
	}
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, err)
	}
	b, err := s.key.Open(botTok, store.TokenAAD(botID, store.FieldBotToken))
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack bot token of bot %s: %w", botID, err)
	}
	a, err := s.openOptional(appTok, botID, store.FieldAppToken)
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack app token of bot %s: %w", botID, err)
	}
	sec, err := s.openOptional(secret, botID, store.FieldSigningSecret)
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack signing secret of bot %s: %w", botID, err)
	}
	return store.SlackTokens{BotToken: string(b), AppToken: a, SigningSecret: sec}, nil
}

// SetChannels sets where the bot answers. The list is kept under store.ScopeAll
// too, so switching back to store.ScopeListed brings it back.
func (s *Store) SetChannels(ctx context.Context, botID string, scope store.Scope, chs []store.Channel) error {
	rows := make([][2]string, len(chs))
	for i, c := range chs {
		rows[i] = [2]string{c.ID, c.Name}
	}
	return s.replaceList(ctx, "bot_channels", "channel_id", "channel_scope", botID, scope, rows)
}

func (s *Store) ListChannels(ctx context.Context, botID string) ([]store.Channel, error) {
	rows, err := s.list(ctx, "bot_channels", "channel_id", botID)
	out := make([]store.Channel, len(rows))
	for i, r := range rows {
		out[i] = store.Channel{ID: r[0], Name: r[1]}
	}
	return out, err
}

// SetUsers sets whom the bot answers, as SetChannels does where.
func (s *Store) SetUsers(ctx context.Context, botID string, scope store.Scope, users []store.User) error {
	rows := make([][2]string, len(users))
	for i, u := range users {
		rows[i] = [2]string{u.ID, u.Name}
	}
	return s.replaceList(ctx, "bot_users", "user_id", "user_scope", botID, scope, rows)
}

func (s *Store) ListUsers(ctx context.Context, botID string) ([]store.User, error) {
	rows, err := s.list(ctx, "bot_users", "user_id", botID)
	out := make([]store.User, len(rows))
	for i, r := range rows {
		out[i] = store.User{ID: r[0], Name: r[1]}
	}
	return out, err
}

// table, idCol and scopeCol are constants from this file, never input.
func (s *Store) replaceList(ctx context.Context, table, idCol, scopeCol, botID string, scope store.Scope, rows [][2]string) error {
	if !scope.Valid() {
		return fmt.Errorf("store: set %s of bot %s: scope %q", table, botID, scope)
	}
	return s.tx(ctx, "set "+table+" of bot "+botID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE bots SET `+scopeCol+` = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
			scope, s.nowMillis(), botID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return store.ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE bot_id = ?`, botID); err != nil {
			return err
		}
		for _, r := range rows {
			if r[0] == "" {
				return errors.New("empty ID")
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO `+table+` (bot_id, `+idCol+`, name) VALUES (?, ?, ?)`, botID, r[0], r[1])
			if isUnique(err) {
				return fmt.Errorf("%s is listed twice", r[0])
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) list(ctx context.Context, table, idCol, botID string) ([][2]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+idCol+`, name FROM `+table+` WHERE bot_id = ? ORDER BY `+idCol, botID)
	if err != nil {
		return nil, fmt.Errorf("store: list %s of bot %s: %w", table, botID, err)
	}
	defer func() { _ = rows.Close() }()
	var out [][2]string
	for rows.Next() {
		var r [2]string
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			return nil, fmt.Errorf("store: list %s of bot %s: %w", table, botID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list %s of bot %s: %w", table, botID, err)
	}
	return out, nil
}

func nullDuration(d time.Duration) sql.NullInt64 {
	if d == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: d.Milliseconds(), Valid: true}
}
