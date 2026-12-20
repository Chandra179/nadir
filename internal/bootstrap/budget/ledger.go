// Package budget reserves daily AI usage before a hosted provider request.
package budget

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	config "nadir/internal/bootstrap/configuration"
)

type accountKey struct{}

// WithAccount propagates a pseudonymous workspace identity to background work.
func WithAccount(ctx context.Context, issuer, subject string) context.Context {
	return context.WithValue(ctx, accountKey{}, fmt.Sprintf("%x", sha256.Sum256([]byte(issuer+"\x00"+subject))))
}

type exhausted struct{}

func (exhausted) Error() string   { return "daily AI budget exhausted" }
func (exhausted) HTTPStatus() int { return 429 }

type snapshot struct {
	Day   string         `json:"day"`
	Spent int            `json:"reserved_micro_usd"`
	Calls map[string]int `json:"calls"`
}

// Ledger is shared by every workspace in the single API replica.
type Ledger struct {
	mu    sync.Mutex
	cfg   config.AIBudgetConfig
	now   func() time.Time
	state snapshot
}

func Open(cfg config.AIBudgetConfig) (*Ledger, error) {
	if cfg.DailyCallsPerUser <= 0 || cfg.MaxRequestMicroUSD <= 0 || cfg.DailyMicroUSD < cfg.MaxRequestMicroUSD || cfg.UsageDirectory == "" {
		return nil, errors.New("invalid AI budget")
	}
	if err := os.MkdirAll(cfg.UsageDirectory, 0700); err != nil {
		return nil, err
	}
	l := &Ledger{cfg: cfg, now: time.Now}
	b, err := os.ReadFile(l.path())
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &l.state); err != nil {
		return nil, err
	}
	if _, err = time.Parse(time.DateOnly, l.state.Day); err != nil || l.state.Spent <= 0 || len(l.state.Calls) == 0 {
		return nil, errors.New("invalid AI usage snapshot")
	}
	for account, n := range l.state.Calls {
		if account == "" || n <= 0 {
			return nil, errors.New("invalid AI usage record")
		}
	}
	return l, nil
}

func (l *Ledger) path() string { return filepath.Join(l.cfg.UsageDirectory, "usage.json") }

// Check permits an early HTTP 429. Reserve repeats this check atomically per POST.
func (l *Ledger) Check(ctx context.Context) error   { return l.charge(ctx, false) }
func (l *Ledger) Reserve(ctx context.Context) error { return l.charge(ctx, true) }

func (l *Ledger) charge(ctx context.Context, reserve bool) error {
	if l == nil {
		return nil
	} // Local mode.
	account, _ := ctx.Value(accountKey{}).(string)
	if account == "" {
		return errors.New("AI request lacks a verified account")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	day := l.now().UTC().Format(time.DateOnly)
	if day < l.state.Day {
		return errors.New("AI usage clock moved backwards")
	}
	if day != l.state.Day {
		l.state = snapshot{Day: day, Calls: make(map[string]int)}
	}
	if l.state.Calls[account] >= l.cfg.DailyCallsPerUser || l.state.Spent > l.cfg.DailyMicroUSD-l.cfg.MaxRequestMicroUSD {
		return exhausted{}
	}
	if !reserve {
		return nil
	}
	l.state.Spent += l.cfg.MaxRequestMicroUSD
	l.state.Calls[account]++
	// A failed write keeps the reservation in memory and blocks this attempt.
	// Never refund errors, since an upstream provider may have billed the work.
	if err := l.persist(); err != nil {
		return fmt.Errorf("persist AI reservation: %w", err)
	}
	return nil
}

func (l *Ledger) persist() error {
	f, err := os.CreateTemp(l.cfg.UsageDirectory, ".usage-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(l.state)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), l.path()); err != nil {
		return err
	}
	dir, err := os.Open(l.cfg.UsageDirectory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
