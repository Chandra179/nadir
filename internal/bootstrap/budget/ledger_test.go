package budget

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	config "nadir/internal/bootstrap/configuration"
)

func TestDailyReservationsPersistAndReset(t *testing.T) {
	cfg := config.AIBudgetConfig{UsageDirectory: t.TempDir(), DailyCallsPerUser: 2, DailyMicroUSD: 31, MaxRequestMicroUSD: 10}
	now := time.Date(2026, 1, 1, 23, 59, 0, 0, time.UTC)
	open := func() *Ledger {
		l, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		l.now = func() time.Time { return now }
		return l
	}
	alice := WithAccount(context.Background(), "issuer", "alice")
	bob := WithAccount(context.Background(), "issuer", "bob")
	l := open()
	if l.Reserve(context.Background()) == nil {
		t.Fatal("accepted unscoped charge")
	}
	if l.Check(alice) != nil || l.Reserve(alice) != nil || l.Reserve(context.WithoutCancel(alice)) != nil {
		t.Fatal("failed to reserve")
	}
	l = open()
	if !errors.Is(l.Reserve(alice), exhausted{}) {
		t.Fatal("per-account quota lost across restart")
	}
	if err := l.Reserve(bob); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(l.Reserve(bob), exhausted{}) {
		t.Fatal("global budget exceeded")
	}
	now = now.Add(time.Minute)
	if err := l.Reserve(alice); err != nil {
		t.Fatal(err)
	}
	now = now.Add(-time.Minute)
	if l.Reserve(bob) == nil {
		t.Fatal("clock rollback reset usage")
	}
	if err := os.WriteFile(l.path(), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(cfg); err == nil {
		t.Fatal("ignored corrupt ledger")
	}
}

func TestConcurrentReservations(t *testing.T) {
	l, err := Open(config.AIBudgetConfig{UsageDirectory: t.TempDir(), DailyCallsPerUser: 30, DailyMicroUSD: 51, MaxRequestMicroUSD: 10})
	if err != nil {
		t.Fatal(err)
	}
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Go(func() {
			if err := l.Reserve(WithAccount(context.Background(), "test", "account")); err == nil {
				admitted.Add(1)
			} else if !errors.Is(err, exhausted{}) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != 5 {
		t.Fatalf("admitted %d, want 5", admitted.Load())
	}
}
