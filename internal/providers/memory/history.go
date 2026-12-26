package memory

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"nadir/internal/core/conversation/history"

	"github.com/google/uuid"
)

type conversation struct {
	session history.Session
	turns   []history.Turn
}

type History struct {
	mu    sync.Mutex
	chats map[string]*conversation
}

var missing = errors.New("unknown guest chat")

func (h *History) create(id, title string) *conversation {
	if h.chats == nil {
		h.chats = make(map[string]*conversation)
	}
	now := time.Now().UTC()
	c := &conversation{session: history.Session{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}}
	h.chats[id] = c
	return c
}

func (h *History) CreateSession(_ context.Context, title string) (history.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.create(uuid.NewString(), title).session, nil
}

func (h *History) AppendTurn(_ context.Context, id string, t history.Turn, title string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.chats[id]
	if c == nil {
		c = h.create(id, title)
	}
	t.ID = uuid.NewString()
	t.SessionID = id
	t.Sequence = len(c.turns)
	t.CreatedAt = time.Now().UTC()
	c.turns = append(c.turns, t)
	c.session.TurnCount = len(c.turns)
	c.session.UpdatedAt = t.CreatedAt
	return nil
}

func (h *History) TruncateSession(_ context.Context, id string, n int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.chats[id]
	if c == nil || n < 0 || n > len(c.turns) {
		return errors.New("invalid edit position")
	}
	c.turns = slices.Delete(c.turns, n, len(c.turns))
	c.session.TurnCount = n
	c.session.UpdatedAt = time.Now().UTC()
	return nil
}

func (h *History) ListSessions(_ context.Context, limit int) ([]history.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]history.Session, 0, len(h.chats))
	for _, c := range h.chats {
		out = append(out, c.session)
	}
	slices.SortFunc(out, func(a, b history.Session) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (h *History) GetSession(_ context.Context, id string) (history.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.chats[id]; c != nil {
		return c.session, nil
	}
	return history.Session{}, missing
}

func (h *History) ListTurns(_ context.Context, id string) ([]history.Turn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.chats[id]; c != nil {
		return slices.Clone(c.turns), nil
	}
	return nil, missing
}

func (h *History) DeleteSession(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.chats, id)
	return nil
}

func (h *History) DeleteAllSessions(context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.chats = nil
	return nil
}
