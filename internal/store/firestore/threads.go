package firestore

import (
	"context"
	"fmt"
	"time"

	fs "cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/store"
)

// threadDoc is one bot's session in one Slack thread. Active mirrors
// ArchivedAt == nil, so the idle query can filter on it.
type threadDoc struct {
	BotID        string     `firestore:"botId"`
	TeamID       string     `firestore:"teamId"`
	ChannelID    string     `firestore:"channelId"`
	RootTS       string     `firestore:"rootTs"`
	SessionID    string     `firestore:"sessionId"`
	StartedBy    string     `firestore:"startedBy"`
	Turns        int        `firestore:"turns"`
	CreatedAt    time.Time  `firestore:"createdAt"`
	LastActiveAt time.Time  `firestore:"lastActiveAt"`
	ArchivedAt   *time.Time `firestore:"archivedAt"`
	Active       bool       `firestore:"active"`
	SeenTS       string     `firestore:"seenTs"`
}

func (d threadDoc) thread() store.Thread {
	t := store.Thread{
		Key:       store.ThreadKey{TeamID: d.TeamID, ChannelID: d.ChannelID, RootTS: d.RootTS},
		SessionID: agent.SessionID(d.SessionID), StartedBy: d.StartedBy, Turns: d.Turns,
		CreatedAt: d.CreatedAt, LastActiveAt: d.LastActiveAt, SeenTS: d.SeenTS,
	}
	if d.ArchivedAt != nil {
		t.ArchivedAt = *d.ArchivedAt
	}
	return t
}

type botStore struct {
	s  *Store
	id string
}

func (s *Store) Bot(id string) store.BotStore { return &botStore{s: s, id: id} }

func (b *botStore) name(key store.ThreadKey) string { return b.id + ":" + key.String() }

func (b *botStore) threadRef(key store.ThreadKey) *fs.DocumentRef {
	return b.s.c.Collection(colThreads).Doc(b.id + ":" + key.TeamID + ":" + key.ChannelID + ":" + key.RootTS)
}

// CreateThread creates the document, or replaces an archived one only if
// it is unchanged since it was read: of racing callers, exactly one wins
// without a transaction to contend on.
func (b *botStore) CreateThread(ctx context.Context, key store.ThreadKey, id agent.SessionID, startedBy string) (store.Thread, error) {
	op := "create thread " + b.name(key)
	now := b.s.nowMs()
	d := threadDoc{
		BotID: b.id, TeamID: key.TeamID, ChannelID: key.ChannelID, RootTS: key.RootTS,
		SessionID: string(id), StartedBy: startedBy, CreatedAt: now, LastActiveAt: now, Active: true,
	}
	ref := b.threadRef(key)
	for {
		_, err := ref.Create(ctx, d)
		if err == nil {
			return d.thread(), nil
		}
		if contended(ctx, err) {
			continue
		}
		if !isCode(err, codes.AlreadyExists) {
			return store.Thread{}, wrap(op, err)
		}
		snap, err := ref.Get(ctx)
		if notFound(err) || contended(ctx, err) {
			continue
		}
		if err != nil {
			return store.Thread{}, wrap(op, err)
		}
		var cur threadDoc
		if err := snap.DataTo(&cur); err != nil {
			return store.Thread{}, wrap(op, err)
		}
		if cur.ArchivedAt == nil {
			return store.Thread{}, fmt.Errorf("store: %s: %w", op, store.ErrThreadActive)
		}
		_, err = ref.Update(ctx, []fs.Update{
			{Path: "sessionId", Value: d.SessionID},
			{Path: "startedBy", Value: d.StartedBy},
			{Path: "turns", Value: 0},
			{Path: "createdAt", Value: now},
			{Path: "lastActiveAt", Value: now},
			{Path: "archivedAt", Value: nil},
			{Path: "active", Value: true},
			{Path: "seenTs", Value: ""},
		}, fs.LastUpdateTime(snap.UpdateTime))
		if err == nil {
			return d.thread(), nil
		}
		if !isCode(err, codes.FailedPrecondition) && !contended(ctx, err) {
			return store.Thread{}, wrap(op, err)
		}
	}
}

func (b *botStore) GetThread(ctx context.Context, key store.ThreadKey) (store.Thread, error) {
	op := "get thread " + b.name(key)
	snap, err := b.threadRef(key).Get(ctx)
	if err != nil {
		return store.Thread{}, wrap(op, err)
	}
	var d threadDoc
	if err := snap.DataTo(&d); err != nil {
		return store.Thread{}, wrap(op, err)
	}
	return d.thread(), nil
}

// update fails with NotFound on a missing thread: Update needs the document
// to exist.
func (b *botStore) update(ctx context.Context, op string, key store.ThreadKey, ups ...fs.Update) error {
	for {
		_, err := b.threadRef(key).Update(ctx, ups)
		if !contended(ctx, err) {
			return wrap(op+" thread "+b.name(key), err)
		}
	}
}

func (b *botStore) TouchThread(ctx context.Context, key store.ThreadKey) error {
	return b.update(ctx, "touch", key, fs.Update{Path: "lastActiveAt", Value: b.s.nowMs()})
}

func (b *botStore) FinishTurn(ctx context.Context, key store.ThreadKey) error {
	return b.update(ctx, "finish turn in", key,
		fs.Update{Path: "lastActiveAt", Value: b.s.nowMs()},
		fs.Update{Path: "turns", Value: fs.Increment(1)},
	)
}

func (b *botStore) MarkThreadSeen(ctx context.Context, key store.ThreadKey, ts string) error {
	return b.update(ctx, "mark seen", key, fs.Update{Path: "seenTs", Value: ts})
}

// MarkThreadArchived writes only over the version it read, so of two
// racing marks the second sees the first and keeps its time.
func (b *botStore) MarkThreadArchived(ctx context.Context, key store.ThreadKey) error {
	op := "mark archived thread " + b.name(key)
	ref := b.threadRef(key)
	for {
		snap, err := ref.Get(ctx)
		if contended(ctx, err) {
			continue
		}
		if err != nil {
			return wrap(op, err)
		}
		var d threadDoc
		if err := snap.DataTo(&d); err != nil {
			return wrap(op, err)
		}
		if d.ArchivedAt != nil {
			return nil
		}
		_, err = ref.Update(ctx, []fs.Update{
			{Path: "archivedAt", Value: b.s.nowMs()},
			{Path: "active", Value: false},
		}, fs.LastUpdateTime(snap.UpdateTime))
		if !isCode(err, codes.FailedPrecondition) && !contended(ctx, err) {
			return wrap(op, err)
		}
	}
}

func (b *botStore) ListIdleThreads(ctx context.Context, idle time.Duration) ([]store.Thread, error) {
	cutoff := b.s.nowMs().Add(-idle)
	return b.list(ctx, "list idle threads", b.s.c.Collection(colThreads).
		Where("botId", "==", b.id).Where("active", "==", true).Where("lastActiveAt", "<=", cutoff).
		OrderBy("lastActiveAt", fs.Asc))
}

func (b *botStore) ListActiveThreads(ctx context.Context) ([]store.Thread, error) {
	return b.list(ctx, "list active threads", b.s.c.Collection(colThreads).
		Where("botId", "==", b.id).Where("active", "==", true).
		OrderBy("lastActiveAt", fs.Asc))
}

func (b *botStore) list(ctx context.Context, op string, q fs.Query) ([]store.Thread, error) {
	snaps, err := q.Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap(op, err)
	}
	var out []store.Thread
	for _, snap := range snaps {
		var d threadDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap(op, err)
		}
		out = append(out, d.thread())
	}
	return out, nil
}

func (s *Store) ListThreads(ctx context.Context, botID string, limit int) ([]store.BotThread, error) {
	q := s.c.Collection(colThreads).Query
	if botID != "" {
		q = q.Where("botId", "==", botID)
	}
	snaps, err := q.OrderBy("lastActiveAt", fs.Desc).Limit(limit).Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap("list threads", err)
	}
	var out []store.BotThread
	for _, snap := range snaps {
		var d threadDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap("list threads", err)
		}
		out = append(out, store.BotThread{BotID: d.BotID, Thread: d.thread()})
	}
	return out, nil
}

func (s *Store) FindThread(ctx context.Context, id agent.SessionID) (store.BotThread, error) {
	op := fmt.Sprintf("find thread of session %s", id)
	snaps, err := s.c.Collection(colThreads).Where("sessionId", "==", string(id)).Limit(1).Documents(ctx).GetAll()
	if err != nil {
		return store.BotThread{}, wrap(op, err)
	}
	if len(snaps) == 0 {
		return store.BotThread{}, fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	var d threadDoc
	if err := snaps[0].DataTo(&d); err != nil {
		return store.BotThread{}, wrap(op, err)
	}
	return store.BotThread{BotID: d.BotID, Thread: d.thread()}, nil
}
