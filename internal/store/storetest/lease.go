package storetest

import (
	"context"
	"errors"
	"testing"

	"github.com/noi/sibot/internal/store"
)

func testLease(t *testing.T, open Open) {
	ctx := context.Background()
	a := open(t, Options{})
	b := open(t, Options{})

	la, err := a.AcquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second holder: err = %v, want ErrLocked", err)
	}
	if _, err := a.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("same store twice: err = %v, want ErrLocked", err)
	}
	select {
	case <-la.Lost():
		t.Error("lease lost while held")
	default:
	}
	if err := la.Release(ctx); err != nil {
		t.Fatal(err)
	}
	lb, err := b.AcquireLease(ctx)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	if err := la.Release(ctx); err != nil {
		t.Errorf("release twice: %v", err)
	}
	if _, err := a.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("a stale Release freed b's lease: err = %v", err)
	}
	if err := lb.Release(ctx); err != nil {
		t.Fatal(err)
	}
}
