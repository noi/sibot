// Package firestore keeps sibot's state (store.Store) in Cloud Firestore
// (native mode), for running sibot as more than one process: the bot and
// admin services on Cloud Run share it. It is the only package allowed to
// import the Firestore client.
//
// What SQLite enforces with constraints is rebuilt here with documents
// keyed by the unique value (a bot name, a Slack app ID) written in the same
// transaction as the record they guard; see each collection below.
package firestore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	fs "cloud.google.com/go/firestore"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
)

var _ store.Store = (*Store)(nil)

// The collections. Indexes the queries need are in deploy/ (and listed in
// the README); the emulator doesn't need them.
const (
	// bots/{botID}: a bot, with its channel, user and repository lists and
	// its Google Cloud access.
	// Deleted bots stay, marked deleted.
	colBots = "bots"
	// bots/{botID}/agentVersions/{version}
	colAgentVersions = "agentVersions"
	// botNames/{sha256(name)}: {botId}, one per live bot.
	colBotNames = "botNames"
	// slack/{botID}: the bot's Slack app and sealed tokens.
	colSlack = "slack"
	// slackApps/{appID}: {botId}, one per live bot with tokens.
	colSlackApps = "slackApps"
	// threads/{botID}:{team}:{channel}:{root}
	colThreads = "threads"
	// seenEvents/{botID}:{eventID}, deleted by a TTL policy on expireAt.
	colSeenEvents = "seenEvents"
	// gcpChecks/{botID}: what the process running the bots found about the
	// bot's service account; apart from bots/, as botStatus/ is.
	colGCPChecks = "gcpChecks"
	// config/settings and config/githubApp
	colConfig = "config"
	// leases/bots: who runs the bots.
	colLeases = "leases"
)

type Config struct {
	ProjectID string
	// DatabaseID defaults to "(default)".
	DatabaseID string
	// Now defaults to time.Now.
	Now    func() time.Time
	Logger *slog.Logger
	// Key seals and opens the secrets kept in the database. Without it the
	// store works, but the methods that need it return store.ErrNoKey.
	Key *secret.Key
	// LeaseTTL is how long a lease lasts without renewal (DefaultLeaseTTL
	// when zero). The holder renews it every third of that.
	LeaseTTL time.Duration
	// ClientOptions are passed to the Firestore client (tests use none: the
	// client finds FIRESTORE_EMULATOR_HOST itself).
	ClientOptions []option.ClientOption
}

// DefaultLeaseTTL bounds how long the bots stay down after their process
// dies without releasing the lease (an instance killed mid-deploy).
const DefaultLeaseTTL = 30 * time.Second

type Store struct {
	c        *fs.Client
	now      func() time.Time
	log      *slog.Logger
	key      *secret.Key
	leaseTTL time.Duration
	// holder names this Store in the lease.
	holder string

	mu     sync.Mutex
	leased bool
	// stop ends the lease's renewal; Close calls it without releasing, as
	// a crash would.
	stop context.CancelFunc
}

func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.ProjectID == "" {
		return nil, errors.New("store: firestore: empty project ID")
	}
	if cfg.DatabaseID == "" {
		cfg.DatabaseID = fs.DefaultDatabaseID
	}
	c, err := fs.NewClientWithDatabase(ctx, cfg.ProjectID, cfg.DatabaseID, cfg.ClientOptions...)
	if err != nil {
		return nil, fmt.Errorf("store: firestore %s/%s: %w", cfg.ProjectID, cfg.DatabaseID, err)
	}
	s := &Store{c: c, now: cfg.Now, log: cfg.Logger, key: cfg.Key, leaseTTL: cfg.LeaseTTL, holder: randomID()}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.leaseTTL <= 0 {
		s.leaseTTL = DefaultLeaseTTL
	}
	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	if s.stop != nil {
		s.stop()
	}
	s.mu.Unlock()
	return s.c.Close()
}

// nowMs is the store's clock at the millisecond precision SQLite keeps,
// so both backends hand back the same times.
func (s *Store) nowMs() time.Time {
	return time.UnixMilli(s.now().UnixMilli())
}

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func nameKey(name string) string {
	h := sha256.Sum256([]byte(name))
	return hex.EncodeToString(h[:])
}

func isCode(err error, c codes.Code) bool {
	return status.Code(err) == c
}

func notFound(err error) bool { return isCode(err, codes.NotFound) }

// contended reports a write that lost to another on the same document
// (Aborted), after waiting a moment so the caller can try again. Single
// writes contend too: Firestore locks a document for each.
func contended(ctx context.Context, err error) bool {
	if !isCode(err, codes.Aborted) {
		return false
	}
	var b [1]byte
	_, _ = rand.Read(b[:])
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Duration(10+int(b[0])%40) * time.Millisecond):
		return true
	}
}

// wrap names the operation, and turns Firestore's NotFound into
// store.ErrNotFound.
func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	if notFound(err) && !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	return fmt.Errorf("store: %s: %w", op, err)
}

func (s *Store) tx(ctx context.Context, op string, fn func(context.Context, *fs.Transaction) error) error {
	return wrap(op, s.c.RunTransaction(ctx, fn, fs.MaxAttempts(10)))
}
