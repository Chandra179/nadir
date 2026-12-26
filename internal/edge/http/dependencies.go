package api

import (
	"context"
	"io"
	"sync"
	"time"

	"log/slog"

	"nadir/internal/core/conversation/chat"
	conversationhistory "nadir/internal/core/conversation/history"
	"nadir/internal/core/conversation/verification"
	"nadir/internal/core/documents/indexing"
	chatapi "nadir/internal/edge/http/chat"
	historyapi "nadir/internal/edge/http/history"
)

// DependenciesConfig groups everything needed to construct the API
// dependencies.
type DependenciesConfig struct {
	Verification     verification.Judge
	DocumentPreview  func(context.Context, string, string) (string, error)
	Ingest           indexing.Ingest
	Reset            func(context.Context) error
	DocumentVersions func(context.Context) (map[string]string, error)
	// History is optional: when nil, session pages 404, sessions are not
	// minted and the sidebar's chat list is simply empty.
	History                conversationhistory.Reader
	HistorySessionPageSize int
	// Chat runs the chat use-case for the chat UI: start turn, subscribe to
	// its event stream, cancel it.
	Chat                    chat.Chat
	TopK                    int
	MaxTopK                 int
	DocumentsPaths          []string
	DocumentsIgnorePatterns []string
	DocumentsMode           string
	MaxDocumentFileBytes    int64
	MaxPDFBytes             int64
	MaxUploadBytes          int64
	UploadReadTimeout       time.Duration
	Readiness               ReadinessFunc
	ReadinessTimeout        time.Duration
	Log                     *slog.Logger
}

type dependencies struct {
	verification            verification.Judge
	historyReader           conversationhistory.Reader
	documentPreview         func(context.Context, string, string) (string, error)
	ingest                  indexing.Ingest
	reset                   func(context.Context) error
	documentVersions        func(context.Context) (map[string]string, error)
	importMu                sync.RWMutex
	lastImport              *importSummary
	documentsPaths          []string
	documentsIgnorePatterns []string
	documentsMode           string
	maxDocumentFileBytes    int64
	maxPDFBytes             int64
	maxUploadBytes          int64
	uploadReadTimeout       time.Duration
	readiness               ReadinessFunc
	readinessTimeout        time.Duration
	turns                   *chatapi.Handlers
	hist                    *historyapi.Handlers
	log                     *slog.Logger
}

// NewDependencies builds the HTTP transport over the domain capabilities.
func NewDependencies(cfg DependenciesConfig) *dependencies {
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	readinessTimeout := cfg.ReadinessTimeout
	if readinessTimeout <= 0 {
		readinessTimeout = readinessTimeoutDefault
	}
	return &dependencies{
		verification:            cfg.Verification,
		historyReader:           cfg.History,
		documentPreview:         cfg.DocumentPreview,
		ingest:                  cfg.Ingest,
		reset:                   cfg.Reset,
		documentVersions:        cfg.DocumentVersions,
		documentsPaths:          cfg.DocumentsPaths,
		documentsIgnorePatterns: cfg.DocumentsIgnorePatterns,
		documentsMode:           cfg.DocumentsMode,
		maxDocumentFileBytes:    cfg.MaxDocumentFileBytes,
		maxPDFBytes:             cfg.MaxPDFBytes,
		maxUploadBytes:          cfg.MaxUploadBytes,
		uploadReadTimeout:       cfg.UploadReadTimeout,
		readiness:               cfg.Readiness,
		readinessTimeout:        readinessTimeout,
		turns:                   chatapi.NewHandlers(chatapi.Config{Chat: cfg.Chat, TopK: cfg.TopK, MaxTopK: cfg.MaxTopK}),
		hist:                    historyapi.NewHandlers(historyapi.Config{History: cfg.History, Chat: cfg.Chat, SessionPageSize: cfg.HistorySessionPageSize, Log: log}),
		log:                     log,
	}
}
