// Package chat is the HTTP transport for the chat turn lifecycle: start a
// turn (POST /api/v1/turns), observe its event stream (SSE), cancel it.
// It parses requests and maps domain results to JSON — generation ownership,
// persistence and cancellation semantics live in internal/core/conversation/chat
// (ADR 0006).
package chat

import "nadir/internal/core/conversation/chat"

// Config groups the chat transport dependencies.
type Config struct {
	Chat    chat.Chat
	TopK    int
	MaxTopK int
}

// Handlers serves the turn lifecycle endpoints.
type Handlers struct {
	chat    chat.Chat
	topK    int
	maxTopK int
}

// NewHandlers builds the turn handlers.
func NewHandlers(cfg Config) *Handlers {
	if cfg.TopK <= 0 {
		cfg.TopK = 8
	}
	if cfg.MaxTopK <= 0 {
		cfg.MaxTopK = 50
	}
	return &Handlers{chat: cfg.Chat, topK: cfg.TopK, maxTopK: cfg.MaxTopK}
}
