package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"nadir/internal/bootstrap/budget"
	config "nadir/internal/bootstrap/configuration"
	api "nadir/internal/edge/http"
	"nadir/internal/edge/http/respond"
)

func scopeWorkspaceConfig(cfg *config.Config, subject string) config.Config {
	scoped := *cfg
	// Namespace collections by verified identity. Collection names contain
	// neither email addresses nor raw token subjects.
	sum := sha256.Sum256([]byte(googleIssuer + "\x00" + subject))
	suffix := fmt.Sprintf("_user_%x", sum[:16])
	scoped.Qdrant.Collection += suffix
	scoped.SemanticCache.Collection += suffix
	scoped.History.Collection += suffix
	scoped.Documents.Paths = nil
	scoped.Documents.Mode = config.DocumentsModeUploadOnly
	return scoped
}

type workspace struct {
	handler http.Handler
	drain   func(context.Context) error
}

type workspaceEntry struct {
	ready chan struct{}
	workspace
	err error
}

type privateWorkspaces struct {
	issuer   string
	ledger   *budget.Ledger
	identity func(context.Context, string) (string, error)
	probes   http.Handler
	open     func(context.Context, string) (workspace, error)
	log      *slog.Logger

	mu      sync.Mutex
	users   map[string]*workspaceEntry
	closing bool
}

func newPrivateWorkspaces(
	identity func(context.Context, string) (string, error),
	probes http.Handler,
	open func(context.Context, string) (workspace, error),
	log *slog.Logger,
) *privateWorkspaces {
	return &privateWorkspaces{
		identity: identity, probes: probes, open: open, log: log,
		users: make(map[string]*workspaceEntry),
	}
}

func (p *privateWorkspaces) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && (r.URL.Path == api.RouteHealth || r.URL.Path == api.RouteReady) {
		p.probes.ServeHTTP(w, r)
		return
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		respond.JSON(w, http.StatusUnauthorized, map[string]string{"error": "sign-in required"})
		return
	}
	subject, err := p.identity(r.Context(), cookie.Value)
	if err != nil || subject == "" {
		respond.JSON(w, http.StatusUnauthorized, map[string]string{"error": "sign-in required"})
		return
	}
	ctx := budget.WithAccount(r.Context(), p.issuer, subject)
	if r.Method == http.MethodPost && (r.URL.Path == api.RouteDocuments || r.URL.Path == api.RouteTurns || r.URL.Path == api.RouteVerifyClaims) {
		if err := p.ledger.Check(ctx); err != nil {
			var status interface{ HTTPStatus() int }
			if errors.As(err, &status) {
				respond.JSON(w, status.HTTPStatus(), map[string]string{"error": "daily AI quota exhausted until midnight UTC"})
			} else {
				respond.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "AI budget unavailable"})
			}
			return
		}
	}
	r = r.WithContext(ctx)
	user, err := p.get(ctx, subject)
	if err != nil {
		p.log.Warn("private workspace unavailable", slog.Any("error", err))
		respond.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace unavailable"})
		return
	}
	user.handler.ServeHTTP(w, r)
}

func (p *privateWorkspaces) get(ctx context.Context, subject string) (workspace, error) {
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return workspace{}, errors.New("workspaces are shutting down")
	}
	entry, exists := p.users[subject]
	if exists {
		p.mu.Unlock()
		select {
		case <-entry.ready:
			return entry.workspace, entry.err
		case <-ctx.Done():
			return workspace{}, ctx.Err()
		}
	}
	entry = &workspaceEntry{ready: make(chan struct{})}
	p.users[subject] = entry
	p.mu.Unlock()

	entry.workspace, entry.err = p.open(ctx, subject)
	p.mu.Lock()
	close(entry.ready)
	if entry.err != nil {
		delete(p.users, subject)
	}
	p.mu.Unlock()
	return entry.workspace, entry.err
}

func (p *privateWorkspaces) drain(ctx context.Context) error {
	p.mu.Lock()
	p.closing = true
	entries := make([]*workspaceEntry, 0, len(p.users))
	for _, entry := range p.users {
		entries = append(entries, entry)
	}
	p.mu.Unlock()

	results := make(chan error, len(entries))
	for _, entry := range entries {
		go func() {
			select {
			case <-entry.ready:
				if entry.err != nil {
					results <- entry.err
					return
				}
				results <- entry.drain(ctx)
			case <-ctx.Done():
				results <- ctx.Err()
			}
		}()
	}
	var result error
	for range entries {
		result = errors.Join(result, <-results)
	}
	return result
}
