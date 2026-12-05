package firestore

import (
	"context"
	"errors"
	"sync"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

// leaseDoc says who runs the bots, until when. A holder that stops renewing
// it (a killed instance) loses it at ExpireAt, and another may take it.
type leaseDoc struct {
	Holder   string    `firestore:"holder"`
	ExpireAt time.Time `firestore:"expireAt"`
}

func (s *Store) leaseRef() *fs.DocumentRef { return s.c.Collection(colLeases).Doc("bots") }

var errHeld = errors.New("held by another")

func (s *Store) AcquireLease(ctx context.Context) (store.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leased {
		return nil, store.ErrLocked
	}
	expire, err := s.claim(ctx)
	if errors.Is(err, errHeld) {
		return nil, store.ErrLocked
	}
	if err != nil {
		return nil, err
	}
	rctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	l := &lease{s: s, lost: make(chan struct{}), stop: stop, done: make(chan struct{})}
	s.leased, s.stop = true, stop
	go l.renew(rctx, expire)
	return l, nil
}

// claim takes the lease or extends this Store's hold on it, and returns
// when it expires.
func (s *Store) claim(ctx context.Context) (time.Time, error) {
	var expire time.Time
	err := s.tx(ctx, "lease", func(_ context.Context, tx *fs.Transaction) error {
		now := s.now()
		snap, err := tx.Get(s.leaseRef())
		if err == nil {
			var d leaseDoc
			if err := snap.DataTo(&d); err != nil {
				return err
			}
			if d.Holder != s.holder && now.Before(d.ExpireAt) {
				return errHeld
			}
		} else if !notFound(err) {
			return err
		}
		expire = now.Add(s.leaseTTL)
		return tx.Set(s.leaseRef(), leaseDoc{Holder: s.holder, ExpireAt: expire})
	})
	return expire, err
}

type lease struct {
	s    *Store
	lost chan struct{}
	stop context.CancelFunc
	done chan struct{}
	once sync.Once
}

func (l *lease) Lost() <-chan struct{} { return l.lost }

// renew extends the lease every third of its TTL. It gives up, and closes
// Lost, when another holder has it, or when it couldn't renew before the
// lease ran out: from then on another process may run the bots.
func (l *lease) renew(ctx context.Context, expire time.Time) {
	defer close(l.done)
	s := l.s
	t := time.NewTicker(s.leaseTTL / 3)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		next, err := s.claim(ctx)
		switch {
		case err == nil:
			expire = next
		case ctx.Err() != nil:
			return
		case errors.Is(err, errHeld):
			s.log.ErrorContext(ctx, "store: another process took the lease")
			close(l.lost)
			return
		default:
			s.log.WarnContext(ctx, "store: renew lease", "err", err)
			if !s.now().Before(expire) {
				close(l.lost)
				return
			}
		}
	}
}

func (l *lease) Release(ctx context.Context) error {
	var err error
	l.once.Do(func() {
		l.stop()
		<-l.done
		s := l.s
		err = s.tx(ctx, "release lease", func(_ context.Context, tx *fs.Transaction) error {
			snap, err := tx.Get(s.leaseRef())
			if notFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			var d leaseDoc
			if err := snap.DataTo(&d); err != nil {
				return err
			}
			if d.Holder != s.holder {
				return nil
			}
			return tx.Delete(s.leaseRef())
		})
		s.mu.Lock()
		s.leased, s.stop = false, nil
		s.mu.Unlock()
	})
	return err
}
