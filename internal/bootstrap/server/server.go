package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/gates"
	"nadir/internal/bootstrap/logging"
	"nadir/internal/bootstrap/middleware"
	"nadir/internal/core/conversation/chat"
	"nadir/internal/edge/http"
	"nadir/internal/providers/memory"
	qdranthistory "nadir/internal/providers/qdrant/history"
)

// Run builds and runs the API HTTP process until ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config) error {
	if err := cfg.ValidateCloudCredentials(); err != nil {
		return err
	}
	log, err := logger.New(cfg.Middleware.Logger.Level)
	if err != nil {
		return fmt.Errorf("create logger: %w", err)
	}
	stopProfiling, err := startProfiling(ctx, cfg.Profiling)
	if err != nil {
		return fmt.Errorf("start profiling: %w", err)
	}
	defer func() {
		if err := stopProfiling(); err != nil {
			log.Warn("stop profiling", slog.Any("error", err))
		}
	}()
	startupCtx, startupCancel := context.WithTimeout(ctx, cfg.HTTP.StartupTimeout)
	defer startupCancel()

	services, err := newProviders(cfg, log)
	if err != nil {
		log.Error("providers init failed", slog.Any("error", err))
		return fmt.Errorf("providers: %w", err)
	}
	defer func() {
		if err := services.close(); err != nil {
			log.Warn("providers close failed", slog.Any("error", err))
		}
	}()

	var handler http.Handler
	var drain func(context.Context) error
	if cfg.Google.Enabled() {
		probes := api.NewRouter(http.NewServeMux(), api.NewDependencies(api.DependenciesConfig{
			Readiness: services.ready.check, ReadinessTimeout: cfg.HTTP.ReadinessTimeout, Log: log,
		}))
		login := newGoogleLogin(cfg.Google)
		private := newPrivateWorkspaces(login.identity, probes, func(ctx context.Context, subject string) (workspace, error) {
			userCfg := scopeWorkspaceConfig(cfg, subject)
			ctx, cancel := context.WithTimeout(ctx, cfg.HTTP.StartupTimeout)
			defer cancel()
			return services.newWorkspace(ctx, &userCfg, true, log)
		}, log)
		private.issuer, private.ledger = googleIssuer, services.budget
		guests := newGuests(services.budget, func(ctx context.Context) (workspace, error) {
			guest := *cfg
			guest.Documents.Paths = nil
			guest.Documents.Mode = config.DocumentsModeUploadOnly
			guest.Ingest = guestIngestConfig(cfg.Ingest)
			guest.Chat.Adaptive = true // Guests can start chatting before uploading any documents.
			guest.Chat.MaxRetainedTurns = min(guest.Chat.MaxRetainedTurns, 4)
			guest.Enrichment.Contextual.Enabled = false
			quiet := slog.New(slog.DiscardHandler)
			return services.serveWorkspace(ctx, &guest, true, quiet, services.guestStorage(&guest, quiet), &memory.History{})
		})
		handler = login.handler(guests.wrap(private))
		drain = func(ctx context.Context) error { return errors.Join(guests.drain(ctx), private.drain(ctx)) }
	} else {
		local, err := services.newWorkspace(startupCtx, cfg, false, log)
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+sessionPath, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"google":false,"authenticated":false}`))
		})
		mux.Handle("/debug/metrics", metricsHandler(services.telemetry))
		mux.Handle("/", local.handler)
		handler, drain = mux, local.drain
	}
	handler = middleware.RequestLog(log)(handler)
	handler = middleware.Timeout(cfg.Middleware.Timeout)(handler)
	handler = middleware.RequestID(handler)
	handler = middleware.Recovery(log)(handler)

	srv := &http.Server{
		Addr:         cfg.HTTP.Addr,
		Handler:      handler,
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	log.Info("http server starting", slog.String("addr", srv.Addr))
	return runHTTPServer(ctx, srv, cfg.HTTP.ShutdownTimeout, srv.ListenAndServe, drain, log)
}

func (services *providers) newWorkspace(ctx context.Context, cfg *config.Config, private bool, log *slog.Logger) (workspace, error) {
	storage, err := services.openStorage(ctx, cfg, log)
	if err != nil {
		return workspace{}, fmt.Errorf("workspace storage: %w", err)
	}
	return services.serveWorkspace(ctx, cfg, private, log, storage, nil)
}

func (services *providers) serveWorkspace(ctx context.Context, cfg *config.Config, private bool, log *slog.Logger, storage *workspaceStorage, guest *memory.History) (workspace, error) {
	chatConfig := chat.DependenciesConfig{
		Adaptive: cfg.Chat.Adaptive, HasDocuments: storage.HasDocuments,
		Searcher:             storage.Searcher,
		Generator:            services.generator,
		Rewriter:             services.rewriter,
		RewriteTurns:         cfg.Rewriter.Turns,
		MaxContextTokens:     cfg.Chat.MaxContextTokens,
		ContextWindowTokens:  cfg.Generator.ContextWindowTokens,
		ReservedOutputTokens: cfg.Generator.MaxOutputTokens,
		EventBuffer:          cfg.Chat.EventBuffer,
		MaxEventLogBytes:     cfg.Chat.MaxEventLogBytes,
		MaxRetainedTurns:     cfg.Chat.MaxRetainedTurns,
		FinishedTurnTTL:      cfg.Chat.FinishedTurnTTL,
		PersistTimeout:       cfg.Chat.PersistTimeout,
		DestructiveGate:      services.gates.AcquireFunc(gates.Destructive),
		Model:                cfg.Generator.Model,
		Telemetry:            services.telemetry,
		Log:                  log,
	}

	apiConfig := api.DependenciesConfig{
		Ingest:                  storage.Ingest,
		DocumentVersions:        storage.DocumentVersions,
		DocumentPreview:         storage.DocumentPreview,
		Reset:                   storage.Reset,
		TopK:                    cfg.Qdrant.TopK,
		MaxTopK:                 cfg.Search.MaxTopK,
		DocumentsPaths:          cfg.Documents.Paths,
		DocumentsIgnorePatterns: cfg.Documents.IgnorePatterns,
		DocumentsMode:           cfg.Documents.Mode,
		HistorySessionPageSize:  cfg.History.SessionPageSize,
		MaxDocumentFileBytes:    cfg.Ingest.MaxFileBytes,
		MaxPDFBytes:             cfg.Ingest.MaxPDFBytes,
		MaxUploadBytes:          cfg.Ingest.MaxUploadBytes,
		UploadReadTimeout:       cfg.HTTP.UploadReadTimeout,
		ReadinessTimeout:        cfg.HTTP.ReadinessTimeout,
		Readiness:               services.ready.check,
		Log:                     log,
	}

	if guest != nil {
		chatConfig.History = guest
		apiConfig.History = guest
	} else if cfg.History.Enabled {
		h, err := qdranthistory.NewDependencies(qdranthistory.DependenciesConfig{
			Clients:      services.clients,
			Collection:   cfg.History.Collection,
			Dimensions:   1,
			TurnPageSize: cfg.History.TurnPageSize,
		})
		if err != nil {
			if private {
				return workspace{}, fmt.Errorf("history init: %w", err)
			}
			log.Error("history init failed", slog.Any("error", err))
		} else if err := h.EnsureCollection(ctx); err != nil {
			if private {
				return workspace{}, fmt.Errorf("history ensure collection: %w", err)
			}
			log.Error("history ensure collection failed", slog.Any("error", err))
		} else {
			// The concrete Adapter satisfies each consumer's narrow, private
			// Interface. No aggregate history Interface is needed here.
			chatConfig.History = h
			apiConfig.History = h
			log.Info("chat history persistence enabled", slog.String("collection", cfg.History.Collection))
		}
	}

	chatService := chat.NewDependencies(chatConfig)

	apiConfig.Chat = chatService
	if v, ok := services.generator.(interface {
		Verify(context.Context, string) (string, error)
	}); ok {
		apiConfig.Verification = v.Verify
	}
	return workspace{
		handler: api.NewRouter(http.NewServeMux(), api.NewDependencies(apiConfig)),
		drain:   chatService.Drain,
	}, nil
}

func guestIngestConfig(c config.IngestConfig) config.IngestConfig {
	c.MaxFileBytes = min(c.MaxFileBytes, 16<<20)
	c.MaxUploadBytes = min(c.MaxUploadBytes, max(c.MaxFileBytes, c.MaxPDFBytes)+1_000_000)
	c.MaxChunksPerFile = min(c.MaxChunksPerFile, memory.MaxGuestChunks)
	c.Workers = 1
	return c
}
