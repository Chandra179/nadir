package server

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"
	"time"

	"nadir/internal/bootstrap/budget"
	"nadir/internal/edge/http"
	"nadir/internal/edge/http/respond"
)

const (
	guestPath   = "/api/v1/auth/guest"
	guestHeader = "X-Nadir-Guest"
	guestTTL    = 15 * time.Minute
	maxGuests   = 16
)

type guestEntry struct {
	workspace
	timer          *time.Timer
	expires        time.Time
	turns, uploads int
}

type guests struct {
	mu      sync.Mutex
	entries map[string]*guestEntry
	open    func(context.Context) (workspace, error)
	ledger  *budget.Ledger
	closing bool
}

func newGuests(ledger *budget.Ledger, open func(context.Context) (workspace, error)) *guests {
	return &guests{entries: make(map[string]*guestEntry), open: open, ledger: ledger}
}

func (g *guests) start(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	if g.closing || len(g.entries) >= maxGuests {
		g.mu.Unlock()
		respond.JSON(w, 429, map[string]string{"error": "Guest workspaces are busy. Try again later."})
		return
	}
	ws, err := g.open(r.Context())
	if err != nil {
		g.mu.Unlock()
		respond.JSON(w, 503, map[string]string{"error": "Guest workspace unavailable"})
		return
	}
	key := rand.Text()
	e := &guestEntry{workspace: ws, expires: time.Now().Add(guestTTL)}
	g.entries[key] = e
	e.timer = time.AfterFunc(guestTTL, func() { g.remove(key, true) })
	g.mu.Unlock()
	respond.JSON(w, 201, map[string]string{"key": key})
}

// A callback may have been queued immediately before an activity reset.
func (g *guests) remove(key string, expiredOnly bool) {
	g.mu.Lock()
	e := g.entries[key]
	if e == nil || (expiredOnly && time.Now().Before(e.expires)) {
		g.mu.Unlock()
		return
	}
	delete(g.entries, key)
	e.timer.Stop()
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = e.drain(ctx)
}

func (g *guests) wrap(private http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == guestPath && r.Method == http.MethodPost {
			g.start(w, r)
			return
		}
		// Never fall back to a signed-in workspace for an expired guest key.
		if _, ok := r.Header[http.CanonicalHeaderKey(guestHeader)]; !ok {
			private.ServeHTTP(w, r)
			return
		}
		key := r.Header.Get(guestHeader)
		if r.URL.Path == guestPath && r.Method == http.MethodDelete {
			g.remove(key, false)
			w.WriteHeader(204)
			return
		}
		g.mu.Lock()
		e := g.entries[key]
		if e == nil || !time.Now().Before(e.expires) {
			g.mu.Unlock()
			respond.JSON(w, 401, map[string]string{"error": "Guest workspace expired"})
			return
		}
		turnRequest := r.URL.Path == api.RouteTurns || r.URL.Path == api.RouteVerifyClaims
		ai := r.Method == http.MethodPost && (turnRequest || r.URL.Path == api.RouteDocuments)
		if ai {
			if turnRequest {
				e.turns++
			} else {
				e.uploads++
			}
			if (turnRequest && e.turns > 20) || (r.URL.Path == api.RouteDocuments && e.uploads > 5) {
				g.mu.Unlock()
				respond.JSON(w, 429, map[string]string{"error": "Guest limit reached. Sign in for a private workspace."})
				return
			}
		}
		e.expires = time.Now().Add(guestTTL)
		e.timer.Reset(guestTTL)
		g.mu.Unlock()
		// One shared allowance prevents reopening a guest page to reset AI costs.
		ctx := budget.WithAccount(r.Context(), "guest", "shared")
		if ai && g.ledger.Check(ctx) != nil {
			respond.JSON(w, 429, map[string]string{"error": "Guest AI allowance unavailable"})
			return
		}
		e.handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (g *guests) drain(ctx context.Context) error {
	g.mu.Lock()
	g.closing = true
	entries := g.entries
	g.entries = nil
	g.mu.Unlock()
	var err error
	for _, e := range entries {
		e.timer.Stop()
		err = errors.Join(err, e.drain(ctx))
	}
	return err
}
