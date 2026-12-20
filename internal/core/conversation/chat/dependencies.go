package chat

import (
	"context"
	"io"
	"sync"
	"time"

	"log/slog"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/conversation/rewriting"
	"nadir/internal/core/observability"
	"nadir/internal/core/retrieval/search"
)

const (
	defaultRewriteTurns    = 4
	defaultMaxContextToken = 2800
)

// historyStore holds the session operations used by chat.
type historyStore interface {
	CreateSession(ctx context.Context, title string) (history.Session, error)
	TruncateSession(ctx context.Context, sessionID string, beforeSequence int) error
	AppendTurn(ctx context.Context, sessionID string, turn history.Turn, firstTurnTitle string) error
	// ListTurns returns a session's turns in sequence order; read when
	// rewriting a follow-up query against prior conversation context.
	ListTurns(ctx context.Context, sessionID string) ([]history.Turn, error)
	DeleteSession(ctx context.Context, sessionID string) error
	DeleteAllSessions(ctx context.Context) error
}

// DependenciesConfig groups everything needed to construct the chat
// service.
type DependenciesConfig struct {
	Adaptive     bool
	HasDocuments func(context.Context) (bool, error)
	Searcher     search.Retriever
	// Generator is optional: when nil, StartTurn ignores Request.Generate.
	Generator generation.Generator
	// History is optional: when nil, no sessions are minted and turns are
	// not persisted.
	History historyStore
	// Rewriter is optional: when set (with History), follow-up turns are
	// rewritten into standalone search queries against the session's recent
	// turns before retrieval. Best-effort — failures fall back to the raw
	// query.
	Rewriter rewriting.Rewriter
	// RewriteTurns caps how many prior turns the rewriter sees
	// (<= 0 → defaultRewriteTurns).
	RewriteTurns int
	// MaxContextTokens budgets the retrieved context inside the prompt
	// (<= 0 → defaultMaxContextToken).
	MaxContextTokens int
	// ContextWindowTokens and ReservedOutputTokens bound the complete model
	// request, using the generator's configured num_ctx and max_output_tokens.
	ContextWindowTokens  int
	ReservedOutputTokens int
	// EventBuffer, MaxEventLogBytes, MaxRetainedTurns, and FinishedTurnTTL
	// bound the in-process replay broker.
	EventBuffer      int
	MaxEventLogBytes int64
	MaxRetainedTurns int
	FinishedTurnTTL  time.Duration
	// PersistTimeout bounds a best-effort history write.
	PersistTimeout time.Duration
	// DestructiveGate bounds edits and history deletion operations.
	DestructiveGate func(context.Context) (func(), error)
	// Model is stamped onto persisted turns for display in history replay.
	Model     string
	Log       *slog.Logger
	Telemetry *observability.Recorder
}

type dependencies struct {
	adaptive             bool
	hasDocuments         func(context.Context) (bool, error)
	searcher             search.Retriever
	generator            generation.Generator
	history              historyStore
	mutations            *historyMutations
	rewriter             rewriting.Rewriter
	rewriteTurns         int
	maxContextTokens     int
	contextWindowTokens  int
	reservedOutputTokens int
	persistTimeout       time.Duration
	broker               *broker
	model                string
	log                  *slog.Logger
	telemetry            *observability.Recorder
	generations          sync.WaitGroup
	persists             sync.WaitGroup
	lifecycleMu          sync.Mutex
	activeStarts         int
	activeDone           chan struct{}
	draining             bool
}

var _ Chat = (*dependencies)(nil)

// NewDependencies constructs the Chat lifecycle over retrieval and optional
// generation, history, and rewriting capabilities.
func NewDependencies(cfg DependenciesConfig) *dependencies {
	rewriteTurns := cfg.RewriteTurns
	if rewriteTurns <= 0 {
		rewriteTurns = defaultRewriteTurns
	}
	maxContextTokens := cfg.MaxContextTokens
	if maxContextTokens <= 0 {
		maxContextTokens = defaultMaxContextToken
	}
	persistTimeout := cfg.PersistTimeout
	if persistTimeout <= 0 {
		persistTimeout = 5 * time.Second
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	activeDone := make(chan struct{})
	close(activeDone)
	return &dependencies{
		adaptive: cfg.Adaptive, hasDocuments: cfg.HasDocuments,
		searcher:             cfg.Searcher,
		generator:            cfg.Generator,
		history:              cfg.History,
		mutations:            newHistoryMutations(cfg.History, cfg.DestructiveGate),
		rewriter:             cfg.Rewriter,
		rewriteTurns:         rewriteTurns,
		maxContextTokens:     maxContextTokens,
		contextWindowTokens:  cfg.ContextWindowTokens,
		reservedOutputTokens: cfg.ReservedOutputTokens,
		persistTimeout:       persistTimeout,
		broker: newBroker(brokerConfig{
			EventBuffer:      cfg.EventBuffer,
			MaxEventLogBytes: cfg.MaxEventLogBytes,
			MaxRetainedTurns: cfg.MaxRetainedTurns,
			FinishedTurnTTL:  cfg.FinishedTurnTTL,
			Log:              log,
		}),
		model:      cfg.Model,
		log:        log,
		telemetry:  cfg.Telemetry,
		activeDone: activeDone,
	}
}
