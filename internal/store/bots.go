package store

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrNameTaken is returned when another bot already has the name.
	ErrNameTaken = errors.New("store: another bot has this name")
	// ErrSlackAppTaken is returned when another bot already uses the Slack app.
	ErrSlackAppTaken = errors.New("store: another bot uses this Slack app")
	// ErrNoKey is returned by the methods that seal or open secrets when the
	// Store was opened without a master key.
	ErrNoKey = errors.New("store: no master key to seal or open secrets")
)

// NewBotID returns a random (version 4) UUID without hyphens. It is also the
// suffix of the bot's Claude resource names, so it must not change.
func NewBotID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails; it crashes the program instead
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

func validBotID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type Bot struct {
	ID          string
	Name        string
	Description string
	// Enabled is whether the bot should be running; whether it is, is the
	// runner's business.
	Enabled bool
	// ThreadIdleArchive is zero when the bot uses the global default.
	ThreadIdleArchive time.Duration

	// The bot's Claude resources, empty until made. They are saved with
	// SaveResources, not UpdateBot.
	AgentID, EnvironmentID, MemoryStoreID string
	// PinnedVersion is the agent version new sessions use; 0 follows the
	// latest. Saved with SetPinnedVersion.
	PinnedVersion int
	// Memory is saved with SetMemory.
	Memory MemorySettings
	// ChannelScope and UserScope are saved with SetChannels and SetUsers.
	// A new bot answers in no channel and to every user.
	ChannelScope, UserScope Scope
	// PromptLanguage is the language of the bot's prompts ("en", "ja"),
	// set by CreateBot ("en" when empty) and SetPromptLanguage.
	PromptLanguage string

	// Set by the store.
	CreatedAt, UpdatedAt time.Time
}

// Scope says whom a bot answers: everyone, or only those listed. Under
// ScopeListed an empty list means no one.
type Scope string

const (
	ScopeAll    Scope = "all"
	ScopeListed Scope = "listed"
)

func (s Scope) valid() bool { return s == ScopeAll || s == ScopeListed }

// MemorySettings are how the bot's memory store is attached to its sessions. The
// store always exists; only an enabled one is attached.
type MemorySettings struct {
	Enabled bool
	// Access is "read_write" or "read_only".
	Access       string
	Instructions string
}

// CreateBot adds a bot. b.ID must come from NewBotID; the caller picks it so
// it can name the bot's Claude resources before the bot is saved.
func (s *Store) CreateBot(ctx context.Context, b Bot) (Bot, error) {
	if !validBotID(b.ID) || b.Name == "" {
		return Bot{}, fmt.Errorf("store: create bot: invalid ID %q or empty name", b.ID)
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
		return Bot{}, fmt.Errorf("store: create bot %q: %w", b.Name, ErrNameTaken)
	}
	if err != nil {
		return Bot{}, fmt.Errorf("store: create bot %q: %w", b.Name, err)
	}
	b.CreatedAt, b.UpdatedAt = fromMillis(now), fromMillis(now)
	b.Memory = MemorySettings{Access: "read_write"}
	b.ChannelScope, b.UserScope = ScopeListed, ScopeAll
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

func (s *Store) SetMemory(ctx context.Context, botID string, m MemorySettings) error {
	if m.Access != "read_write" && m.Access != "read_only" {
		return fmt.Errorf("store: set memory of bot %s: access %q", botID, m.Access)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE bots SET memory_enabled = ?, memory_access = ?, memory_instructions = ?, updated_at = ?
WHERE id = ? AND deleted_at IS NULL`, m.Enabled, m.Access, m.Instructions, s.nowMillis(), botID)
	return expectOne(res, err, "set memory of bot "+botID)
}

// AgentVersion is a version of a bot's agent that sibot made.
type AgentVersion struct {
	Version int
	Summary string
	// FixedVersion and FixedLanguage are the version and language of
	// sibot's fixed system prompt part the agent version was made with.
	FixedVersion  int
	FixedLanguage string
	// Set by the store.
	CreatedAt time.Time
}

func (s *Store) RecordAgentVersion(ctx context.Context, botID string, v AgentVersion) error {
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
func (s *Store) ListAgentVersions(ctx context.Context, botID string) (map[int]AgentVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, summary, fixed_version, fixed_language, created_at FROM agent_versions WHERE bot_id = ?`, botID)
	if err != nil {
		return nil, fmt.Errorf("store: list agent versions of bot %s: %w", botID, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int]AgentVersion{}
	for rows.Next() {
		var (
			v       AgentVersion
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

// GetBot returns ErrNotFound for a deleted bot.
func (s *Store) GetBot(ctx context.Context, id string) (Bot, error) {
	b, err := scanBot(s.db.QueryRowContext(ctx, `
SELECT id, name, description, enabled, thread_idle_archive, created_at, updated_at,
	agent_id, environment_id, memory_store_id, pinned_version, memory_enabled, memory_access, memory_instructions,
	channel_scope, user_scope, prompt_language
FROM bots WHERE id = ? AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Bot{}, fmt.Errorf("store: get bot %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Bot{}, fmt.Errorf("store: get bot %s: %w", id, err)
	}
	return b, nil
}

// ListBots returns the bots that aren't deleted, oldest first.
func (s *Store) ListBots(ctx context.Context) ([]Bot, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, description, enabled, thread_idle_archive, created_at, updated_at,
	agent_id, environment_id, memory_store_id, pinned_version, memory_enabled, memory_access, memory_instructions,
	channel_scope, user_scope, prompt_language
FROM bots WHERE deleted_at IS NULL ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list bots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Bot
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
func (s *Store) UpdateBot(ctx context.Context, b Bot) error {
	if b.Name == "" {
		return fmt.Errorf("store: update bot %s: empty name", b.ID)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE bots SET name = ?, description = ?, enabled = ?, thread_idle_archive = ?, updated_at = ?
WHERE id = ? AND deleted_at IS NULL`,
		b.Name, b.Description, b.Enabled, nullDuration(b.ThreadIdleArchive), s.nowMillis(), b.ID)
	if isUnique(err) {
		return fmt.Errorf("store: update bot %s: %w", b.ID, ErrNameTaken)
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
		for _, table := range []string{"bot_slack", "bot_channels", "bot_users", "bot_repositories"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE bot_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func scanBot(r scanner) (Bot, error) {
	var (
		b                Bot
		idle, pinned     sql.NullInt64
		created, updated int64
	)
	if err := r.Scan(&b.ID, &b.Name, &b.Description, &b.Enabled, &idle, &created, &updated,
		&b.AgentID, &b.EnvironmentID, &b.MemoryStoreID, &pinned, &b.Memory.Enabled, &b.Memory.Access, &b.Memory.Instructions,
		&b.ChannelScope, &b.UserScope, &b.PromptLanguage); err != nil {
		return Bot{}, err
	}
	b.PinnedVersion = int(pinned.Int64)
	if idle.Valid {
		b.ThreadIdleArchive = time.Duration(idle.Int64) * time.Millisecond
	}
	b.CreatedAt, b.UpdatedAt = fromMillis(created), fromMillis(updated)
	return b, nil
}

// SlackApp is what auth.test said about a bot's Slack app. The tokens are
// kept apart, in SlackTokens, and only the runner reads them.
type SlackApp struct {
	TeamID, TeamName, TeamDomain string
	BotUserID, BotUserName       string
	AppID                        string
	// Set by the store.
	UpdatedAt time.Time
}

type SlackTokens struct {
	BotToken, AppToken string
}

// SaveSlack replaces the bot's Slack app and tokens. The tokens are sealed
// with the master key, bound to the bot and the field, before they are
// written.
func (s *Store) SaveSlack(ctx context.Context, botID string, app SlackApp, tok SlackTokens) error {
	if s.key == nil {
		return fmt.Errorf("store: save Slack tokens of bot %s: %w", botID, ErrNoKey)
	}
	if app.AppID == "" || tok.BotToken == "" || tok.AppToken == "" {
		return fmt.Errorf("store: save Slack tokens of bot %s: app ID and both tokens are required", botID)
	}
	botTok := s.key.Seal([]byte(tok.BotToken), tokenAAD(botID, "slack_bot_token"))
	appTok := s.key.Seal([]byte(tok.AppToken), tokenAAD(botID, "slack_app_token"))
	err := s.tx(ctx, "save Slack tokens of bot "+botID, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM bots WHERE id = ? AND deleted_at IS NULL`, botID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO bot_slack (bot_id, bot_token, app_token, key_id, team_id, team_name, team_domain,
	bot_user_id, bot_user_name, app_id, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (bot_id) DO UPDATE SET
	bot_token = excluded.bot_token, app_token = excluded.app_token, key_id = excluded.key_id,
	team_id = excluded.team_id, team_name = excluded.team_name, team_domain = excluded.team_domain,
	bot_user_id = excluded.bot_user_id, bot_user_name = excluded.bot_user_name,
	app_id = excluded.app_id, updated_at = excluded.updated_at`,
			botID, botTok, appTok, s.key.ID(), app.TeamID, app.TeamName, app.TeamDomain,
			app.BotUserID, app.BotUserName, app.AppID, s.nowMillis())
		return err
	})
	if isUnique(err) {
		return fmt.Errorf("store: save Slack tokens of bot %s: %w", botID, ErrSlackAppTaken)
	}
	return err
}

// GetSlackApp returns ErrNotFound until the bot's tokens are saved.
func (s *Store) GetSlackApp(ctx context.Context, botID string) (SlackApp, error) {
	var (
		a       SlackApp
		updated int64
	)
	err := s.db.QueryRowContext(ctx, `
SELECT team_id, team_name, team_domain, bot_user_id, bot_user_name, app_id, updated_at
FROM bot_slack WHERE bot_id = ?`, botID).
		Scan(&a.TeamID, &a.TeamName, &a.TeamDomain, &a.BotUserID, &a.BotUserName, &a.AppID, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return SlackApp{}, fmt.Errorf("store: get Slack app of bot %s: %w", botID, ErrNotFound)
	}
	if err != nil {
		return SlackApp{}, fmt.Errorf("store: get Slack app of bot %s: %w", botID, err)
	}
	a.UpdatedAt = fromMillis(updated)
	return a, nil
}

// GetSlackTokens opens the bot's sealed tokens. Only the runner needs them:
// the admin API never shows a token.
func (s *Store) GetSlackTokens(ctx context.Context, botID string) (SlackTokens, error) {
	if s.key == nil {
		return SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, ErrNoKey)
	}
	var botTok, appTok []byte
	err := s.db.QueryRowContext(ctx, `SELECT bot_token, app_token FROM bot_slack WHERE bot_id = ?`, botID).Scan(&botTok, &appTok)
	if errors.Is(err, sql.ErrNoRows) {
		return SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, ErrNotFound)
	}
	if err != nil {
		return SlackTokens{}, fmt.Errorf("store: get Slack tokens of bot %s: %w", botID, err)
	}
	b, err := s.key.Open(botTok, tokenAAD(botID, "slack_bot_token"))
	if err != nil {
		return SlackTokens{}, fmt.Errorf("store: open Slack bot token of bot %s: %w", botID, err)
	}
	a, err := s.key.Open(appTok, tokenAAD(botID, "slack_app_token"))
	if err != nil {
		return SlackTokens{}, fmt.Errorf("store: open Slack app token of bot %s: %w", botID, err)
	}
	return SlackTokens{BotToken: string(b), AppToken: string(a)}, nil
}

func tokenAAD(botID, field string) string {
	return "bot/" + botID + "/" + field
}

// Channel is a channel the bot answers in. Name is for display only, as of
// when it was saved.
type Channel struct {
	ID, Name string
}

// User is a user the bot answers. Name is for display only.
type User struct {
	ID, Name string
}

// SetChannels sets where the bot answers. The list is kept under ScopeAll
// too, so switching back to ScopeListed brings it back.
func (s *Store) SetChannels(ctx context.Context, botID string, scope Scope, chs []Channel) error {
	rows := make([][2]string, len(chs))
	for i, c := range chs {
		rows[i] = [2]string{c.ID, c.Name}
	}
	return s.replaceList(ctx, "bot_channels", "channel_id", "channel_scope", botID, scope, rows)
}

func (s *Store) ListChannels(ctx context.Context, botID string) ([]Channel, error) {
	rows, err := s.list(ctx, "bot_channels", "channel_id", botID)
	out := make([]Channel, len(rows))
	for i, r := range rows {
		out[i] = Channel{ID: r[0], Name: r[1]}
	}
	return out, err
}

// SetUsers sets whom the bot answers, as SetChannels does where.
func (s *Store) SetUsers(ctx context.Context, botID string, scope Scope, users []User) error {
	rows := make([][2]string, len(users))
	for i, u := range users {
		rows[i] = [2]string{u.ID, u.Name}
	}
	return s.replaceList(ctx, "bot_users", "user_id", "user_scope", botID, scope, rows)
}

func (s *Store) ListUsers(ctx context.Context, botID string) ([]User, error) {
	rows, err := s.list(ctx, "bot_users", "user_id", botID)
	out := make([]User, len(rows))
	for i, r := range rows {
		out[i] = User{ID: r[0], Name: r[1]}
	}
	return out, err
}

// table, idCol and scopeCol are constants from this file, never input.
func (s *Store) replaceList(ctx context.Context, table, idCol, scopeCol, botID string, scope Scope, rows [][2]string) error {
	if !scope.valid() {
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
			return ErrNotFound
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
