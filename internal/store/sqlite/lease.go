package sqlite

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/noi/sibot/internal/store"
)

func lockPath(dbPath string) string { return dbPath + ".lock" }

// AcquireLease takes an flock on the database's lock file. The kernel drops
// it when the process exits, so the lease is never lost while the process
// lives and a crash leaves nothing to take over. A Memory database can't be
// shared, so its lease always succeeds.
func (s *Store) AcquireLease(context.Context) (store.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leased {
		return nil, store.ErrLocked
	}
	if s.lock == nil && s.path != Memory {
		f, err := lockFile(lockPath(s.path))
		if err != nil {
			if errors.Is(err, store.ErrLocked) {
				return nil, store.ErrLocked
			}
			return nil, fmt.Errorf("store: %s: %w", s.path, err)
		}
		s.lock = f
	}
	s.leased = true
	return &lease{s: s}, nil
}

type lease struct {
	s    *Store
	once sync.Once
}

// Lost is never closed: an flock lasts as long as the process.
func (l *lease) Lost() <-chan struct{} { return nil }

func (l *lease) Release(context.Context) error {
	l.once.Do(func() {
		l.s.mu.Lock()
		defer l.s.mu.Unlock()
		closeLock(l.s.lock)
		l.s.lock = nil
		l.s.leased = false
	})
	return nil
}
