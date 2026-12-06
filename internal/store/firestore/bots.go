package firestore

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

type botDoc struct {
	Name                string     `firestore:"name"`
	Description         string     `firestore:"description"`
	Enabled             bool       `firestore:"enabled"`
	ThreadIdleArchiveMs int64      `firestore:"threadIdleArchiveMs"`
	AgentID             string     `firestore:"agentId"`
	EnvironmentID       string     `firestore:"environmentId"`
	MemoryStoreID       string     `firestore:"memoryStoreId"`
	PinnedVersion       int        `firestore:"pinnedVersion"`
	MemoryEnabled       bool       `firestore:"memoryEnabled"`
	MemoryAccess        string     `firestore:"memoryAccess"`
	MemoryInstructions  string     `firestore:"memoryInstructions"`
	ChannelScope        string     `firestore:"channelScope"`
	UserScope           string     `firestore:"userScope"`
	PromptLanguage      string     `firestore:"promptLanguage"`
	Channels            []listItem `firestore:"channels"`
	Users               []listItem `firestore:"users"`
	Repositories        []repoDoc  `firestore:"repositories"`
	GCP                 *gcpDoc    `firestore:"gcp,omitempty"`
	CreatedAt           time.Time  `firestore:"createdAt"`
	UpdatedAt           time.Time  `firestore:"updatedAt"`
	Deleted             bool       `firestore:"deleted"`
	DeletedAt           *time.Time `firestore:"deletedAt"`
}

type listItem struct {
	ID   string `firestore:"id"`
	Name string `firestore:"name"`
}

type nameDoc struct {
	BotID string `firestore:"botId"`
}

func (d botDoc) bot(id string) store.Bot {
	return store.Bot{
		ID: id, Name: d.Name, Description: d.Description, Enabled: d.Enabled,
		ThreadIdleArchive: time.Duration(d.ThreadIdleArchiveMs) * time.Millisecond,
		AgentID:           d.AgentID, EnvironmentID: d.EnvironmentID, MemoryStoreID: d.MemoryStoreID,
		PinnedVersion: d.PinnedVersion,
		Memory:        store.MemorySettings{Enabled: d.MemoryEnabled, Access: d.MemoryAccess, Instructions: d.MemoryInstructions},
		ChannelScope:  store.Scope(d.ChannelScope), UserScope: store.Scope(d.UserScope),
		PromptLanguage: d.PromptLanguage,
		CreatedAt:      d.CreatedAt, UpdatedAt: d.UpdatedAt,
	}
}

func (s *Store) botRef(id string) *fs.DocumentRef { return s.c.Collection(colBots).Doc(id) }

func (s *Store) nameRef(name string) *fs.DocumentRef {
	return s.c.Collection(colBotNames).Doc(nameKey(name))
}

// liveBot reads the bot in a transaction: ErrNotFound when it is missing or
// deleted.
func liveBot(tx *fs.Transaction, ref *fs.DocumentRef) (botDoc, error) {
	snap, err := tx.Get(ref)
	if notFound(err) {
		return botDoc{}, store.ErrNotFound
	}
	if err != nil {
		return botDoc{}, err
	}
	var d botDoc
	if err := snap.DataTo(&d); err != nil {
		return botDoc{}, err
	}
	if d.Deleted {
		return botDoc{}, store.ErrNotFound
	}
	return d, nil
}

func (s *Store) CreateBot(ctx context.Context, b store.Bot) (store.Bot, error) {
	if !store.ValidBotID(b.ID) || b.Name == "" {
		return store.Bot{}, fmt.Errorf("store: create bot: invalid ID %q or empty name", b.ID)
	}
	now := s.nowMs()
	b.PromptLanguage = cmp.Or(b.PromptLanguage, "en")
	b.Memory = store.MemorySettings{Access: "read_write"}
	b.ChannelScope, b.UserScope = store.ScopeListed, store.ScopeAll
	b.CreatedAt, b.UpdatedAt = now, now
	d := botDoc{
		Name: b.Name, Description: b.Description, Enabled: b.Enabled,
		ThreadIdleArchiveMs: b.ThreadIdleArchive.Milliseconds(),
		MemoryAccess:        b.Memory.Access, ChannelScope: string(b.ChannelScope), UserScope: string(b.UserScope),
		PromptLanguage: b.PromptLanguage, CreatedAt: now, UpdatedAt: now,
		Channels: []listItem{}, Users: []listItem{}, Repositories: []repoDoc{},
	}
	err := s.tx(ctx, fmt.Sprintf("create bot %q", b.Name), func(_ context.Context, tx *fs.Transaction) error {
		if _, err := tx.Get(s.nameRef(b.Name)); err == nil {
			return store.ErrNameTaken
		} else if !notFound(err) {
			return err
		}
		if _, err := tx.Get(s.botRef(b.ID)); err == nil {
			return fmt.Errorf("bot ID %s is taken", b.ID)
		} else if !notFound(err) {
			return err
		}
		if err := tx.Create(s.nameRef(b.Name), nameDoc{BotID: b.ID}); err != nil {
			return err
		}
		return tx.Create(s.botRef(b.ID), d)
	})
	if err != nil {
		return store.Bot{}, err
	}
	return b, nil
}

func (s *Store) GetBot(ctx context.Context, id string) (store.Bot, error) {
	if id == "" {
		return store.Bot{}, fmt.Errorf("store: get bot: %w", store.ErrNotFound)
	}
	snap, err := s.botRef(id).Get(ctx)
	if err != nil {
		return store.Bot{}, wrap("get bot "+id, err)
	}
	var d botDoc
	if err := snap.DataTo(&d); err != nil {
		return store.Bot{}, wrap("get bot "+id, err)
	}
	if d.Deleted {
		return store.Bot{}, fmt.Errorf("store: get bot %s: %w", id, store.ErrNotFound)
	}
	return d.bot(id), nil
}

// ListBots reads every bot, deleted ones too, and sorts in memory: there are
// a handful, and it needs no index.
func (s *Store) ListBots(ctx context.Context) ([]store.Bot, error) {
	snaps, err := s.c.Collection(colBots).Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap("list bots", err)
	}
	var out []store.Bot
	for _, snap := range snaps {
		var d botDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap("list bots", err)
		}
		if !d.Deleted {
			out = append(out, d.bot(snap.Ref.ID))
		}
	}
	slices.SortFunc(out, func(a, b store.Bot) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) UpdateBot(ctx context.Context, b store.Bot) error {
	if b.Name == "" {
		return fmt.Errorf("store: update bot %s: empty name", b.ID)
	}
	if b.ID == "" {
		return fmt.Errorf("store: update bot: %w", store.ErrNotFound)
	}
	ref := s.botRef(b.ID)
	return s.tx(ctx, "update bot "+b.ID, func(_ context.Context, tx *fs.Transaction) error {
		d, err := liveBot(tx, ref)
		if err != nil {
			return err
		}
		renamed := d.Name != b.Name
		if renamed {
			snap, err := tx.Get(s.nameRef(b.Name))
			if err == nil {
				var n nameDoc
				if err := snap.DataTo(&n); err != nil {
					return err
				}
				if n.BotID != b.ID {
					return store.ErrNameTaken
				}
			} else if !notFound(err) {
				return err
			}
			if err := tx.Delete(s.nameRef(d.Name)); err != nil {
				return err
			}
			if err := tx.Set(s.nameRef(b.Name), nameDoc{BotID: b.ID}); err != nil {
				return err
			}
		}
		return tx.Update(ref, []fs.Update{
			{Path: "name", Value: b.Name},
			{Path: "description", Value: b.Description},
			{Path: "enabled", Value: b.Enabled},
			{Path: "threadIdleArchiveMs", Value: b.ThreadIdleArchive.Milliseconds()},
			{Path: "updatedAt", Value: s.nowMs()},
		})
	})
}

func (s *Store) DeleteBot(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("store: delete bot: %w", store.ErrNotFound)
	}
	ref := s.botRef(id)
	return s.tx(ctx, "delete bot "+id, func(_ context.Context, tx *fs.Transaction) error {
		d, err := liveBot(tx, ref)
		if err != nil {
			return err
		}
		slackSnap, err := tx.Get(s.slackRef(id))
		var app slackDoc
		if err == nil {
			if err := slackSnap.DataTo(&app); err != nil {
				return err
			}
		} else if !notFound(err) {
			return err
		}
		now := s.nowMs()
		if err := tx.Update(ref, []fs.Update{
			{Path: "deleted", Value: true},
			{Path: "deletedAt", Value: now},
			{Path: "enabled", Value: false},
			{Path: "channels", Value: []listItem{}},
			{Path: "users", Value: []listItem{}},
			{Path: "repositories", Value: []repoDoc{}},
			{Path: "gcp", Value: fs.Delete},
		}); err != nil {
			return err
		}
		if err := tx.Delete(s.c.Collection(colGCPChecks).Doc(id)); err != nil {
			return err
		}
		if err := tx.Delete(s.nameRef(d.Name)); err != nil {
			return err
		}
		if app.AppID != "" {
			if err := tx.Delete(s.slackAppRef(app.AppID)); err != nil {
				return err
			}
		}
		return tx.Delete(s.slackRef(id))
	})
}

// updateLive applies the updates to a live bot, with updatedAt.
func (s *Store) updateLive(ctx context.Context, op, id string, ups ...fs.Update) error {
	if id == "" {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	ref := s.botRef(id)
	return s.tx(ctx, op, func(_ context.Context, tx *fs.Transaction) error {
		if _, err := liveBot(tx, ref); err != nil {
			return err
		}
		return tx.Update(ref, append(ups, fs.Update{Path: "updatedAt", Value: s.nowMs()}))
	})
}

func (s *Store) SaveResources(ctx context.Context, botID, agentID, environmentID, memoryStoreID string) error {
	var ups []fs.Update
	for path, v := range map[string]string{"agentId": agentID, "environmentId": environmentID, "memoryStoreId": memoryStoreID} {
		if v != "" {
			ups = append(ups, fs.Update{Path: path, Value: v})
		}
	}
	return s.updateLive(ctx, "save resources of bot "+botID, botID, ups...)
}

func (s *Store) SetPinnedVersion(ctx context.Context, botID string, version int) error {
	if version < 0 {
		return fmt.Errorf("store: pin bot %s: version %d", botID, version)
	}
	return s.updateLive(ctx, "pin bot "+botID, botID, fs.Update{Path: "pinnedVersion", Value: version})
}

func (s *Store) SetPromptLanguage(ctx context.Context, botID, lang string) error {
	if lang == "" {
		return fmt.Errorf("store: set prompt language of bot %s: empty", botID)
	}
	return s.updateLive(ctx, "set prompt language of bot "+botID, botID, fs.Update{Path: "promptLanguage", Value: lang})
}

func (s *Store) SetMemory(ctx context.Context, botID string, m store.MemorySettings) error {
	if err := store.CheckMemory(m); err != nil {
		return fmt.Errorf("store: set memory of bot %s: %w", botID, err)
	}
	return s.updateLive(ctx, "set memory of bot "+botID, botID,
		fs.Update{Path: "memoryEnabled", Value: m.Enabled},
		fs.Update{Path: "memoryAccess", Value: m.Access},
		fs.Update{Path: "memoryInstructions", Value: m.Instructions},
	)
}

type agentVersionDoc struct {
	Version       int       `firestore:"version"`
	Summary       string    `firestore:"summary"`
	FixedVersion  int       `firestore:"fixedVersion"`
	FixedLanguage string    `firestore:"fixedLanguage"`
	CreatedAt     time.Time `firestore:"createdAt"`
}

func (s *Store) RecordAgentVersion(ctx context.Context, botID string, v store.AgentVersion) error {
	if botID == "" {
		return fmt.Errorf("store: record agent version: %w", store.ErrNotFound)
	}
	ref := s.botRef(botID).Collection(colAgentVersions).Doc(strconv.Itoa(v.Version))
	return s.tx(ctx, fmt.Sprintf("record version %d of bot %s", v.Version, botID), func(_ context.Context, tx *fs.Transaction) error {
		d := agentVersionDoc{Version: v.Version, Summary: v.Summary, FixedVersion: v.FixedVersion, FixedLanguage: cmp.Or(v.FixedLanguage, "en"), CreatedAt: s.nowMs()}
		snap, err := tx.Get(ref)
		if err == nil {
			var old agentVersionDoc
			if err := snap.DataTo(&old); err != nil {
				return err
			}
			d.CreatedAt = old.CreatedAt
		} else if !notFound(err) {
			return err
		}
		return tx.Set(ref, d)
	})
}

func (s *Store) ListAgentVersions(ctx context.Context, botID string) (map[int]store.AgentVersion, error) {
	out := map[int]store.AgentVersion{}
	if botID == "" {
		return out, nil
	}
	snaps, err := s.botRef(botID).Collection(colAgentVersions).Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap("list agent versions of bot "+botID, err)
	}
	for _, snap := range snaps {
		var d agentVersionDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap("list agent versions of bot "+botID, err)
		}
		out[d.Version] = store.AgentVersion{Version: d.Version, Summary: d.Summary, FixedVersion: d.FixedVersion, FixedLanguage: d.FixedLanguage, CreatedAt: d.CreatedAt}
	}
	return out, nil
}

func (s *Store) SetChannels(ctx context.Context, botID string, scope store.Scope, chs []store.Channel) error {
	items := make([]listItem, len(chs))
	for i, c := range chs {
		items[i] = listItem{ID: c.ID, Name: c.Name}
	}
	return s.replaceList(ctx, "channels", "channelScope", botID, scope, items)
}

func (s *Store) SetUsers(ctx context.Context, botID string, scope store.Scope, users []store.User) error {
	items := make([]listItem, len(users))
	for i, u := range users {
		items[i] = listItem{ID: u.ID, Name: u.Name}
	}
	return s.replaceList(ctx, "users", "userScope", botID, scope, items)
}

// replaceList keeps the list sorted by ID, as ListChannels and ListUsers
// return it.
func (s *Store) replaceList(ctx context.Context, field, scopeField, botID string, scope store.Scope, items []listItem) error {
	op := "set " + field + " of bot " + botID
	if !scope.Valid() {
		return fmt.Errorf("store: %s: scope %q", op, scope)
	}
	items = slices.Clone(items)
	slices.SortFunc(items, func(a, b listItem) int { return cmp.Compare(a.ID, b.ID) })
	for i, it := range items {
		if it.ID == "" {
			return fmt.Errorf("store: %s: empty ID", op)
		}
		if i > 0 && items[i-1].ID == it.ID {
			return fmt.Errorf("store: %s: %s is listed twice", op, it.ID)
		}
	}
	return s.updateLive(ctx, op, botID,
		fs.Update{Path: scopeField, Value: string(scope)},
		fs.Update{Path: field, Value: items},
	)
}

func (s *Store) ListChannels(ctx context.Context, botID string) ([]store.Channel, error) {
	d, err := s.anyBot(ctx, botID)
	if err != nil {
		return nil, wrap("list channels of bot "+botID, err)
	}
	out := make([]store.Channel, len(d.Channels))
	for i, c := range d.Channels {
		out[i] = store.Channel{ID: c.ID, Name: c.Name}
	}
	return out, nil
}

func (s *Store) ListUsers(ctx context.Context, botID string) ([]store.User, error) {
	d, err := s.anyBot(ctx, botID)
	if err != nil {
		return nil, wrap("list users of bot "+botID, err)
	}
	out := make([]store.User, len(d.Users))
	for i, u := range d.Users {
		out[i] = store.User{ID: u.ID, Name: u.Name}
	}
	return out, nil
}

// anyBot reads a bot, deleted or not; a missing one reads as empty, as a
// SQLite query for its rows would.
func (s *Store) anyBot(ctx context.Context, id string) (botDoc, error) {
	if id == "" {
		return botDoc{}, nil
	}
	snap, err := s.botRef(id).Get(ctx)
	if notFound(err) {
		return botDoc{}, nil
	}
	if err != nil {
		return botDoc{}, err
	}
	var d botDoc
	err = snap.DataTo(&d)
	return d, err
}
