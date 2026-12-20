package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/gates"
	"nadir/internal/bootstrap/httpmiddleware"
	"nadir/internal/bootstrap/logging"
	"nadir/internal/bootstrap/readiness"
	"nadir/internal/bootstrap/runtime"
	"nadir/internal/core/conversation/chat"
	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/rewriting"
	"nadir/internal/edge/http"
	"nadir/internal/providers/chatcompletion"
	"nadir/internal/providers/memory"
	qdranthistory "nadir/internal/providers/qdrant/history"

	"log/slog"
)

// Server builds and runs the API HTTP process until ctx is cancelled.
func Server(ctx context.Context, cfg *config.Config) error {
	if err := cfg.ValidateCloudCredentials(); err != nil {
		return err
	}
	log, err := logger.New(cfg.Middleware.Logger.Level)
	if err != nil {
		return fmt.Errorf("create logger: %w", err)
	}
	startupCtx, startupCancel := context.WithTimeout(ctx, cfg.HTTP.StartupTimeout)
	defer startupCancel()

	deps := middleware.NewDependencies(middleware.DependenciesConfig{
		Logger: log,
	})

	graph, err := runtime.NewDependencies(cfg, log)
	if err != nil {
		log.Error("shared runtime init failed", slog.Any("error", err))
		return fmt.Errorf("shared runtime: %w", err)
	}
	defer func() {
		if err := graph.Close(); err != nil {
			log.Warn("shared runtime close failed", slog.Any("error", err))
		}
	}()

	answer := cfg.Generator
	answerClient := chatcompletion.New(answer.Addr, os.Getenv(answer.APIKeyEnv), answer.Model, answer.RequestTimeout, answer.MaxOutputTokens).WithPolicy(graph.GenerationPolicy)
	var gen generation.Generator
	if answer.Enabled {
		gen = answerClient
		log.Info("hosted answer generation enabled", slog.String("model", answer.Model))
	}

	rewrite := cfg.Rewriter
	rewriteClient := chatcompletion.New(rewrite.Addr, os.Getenv(rewrite.APIKeyEnv), rewrite.Model, rewrite.RequestTimeout, 128).WithPolicy(graph.GenerationPolicy)
	var rewriter rewriting.Rewriter
	if rewrite.Enabled && cfg.History.Enabled {
		rewriter = rewriteClient
	}
	contextual := cfg.Enrichment.Contextual

	readinessChecker := readiness.NewDependencies(readiness.DependenciesConfig{Dependencies: []readiness.Dependency{
		{
			Name:  "qdrant",
			Probe: readiness.HealthProbe(graph.QdrantHealth),
		},
		{Name: "embedding", Probe: hostedModel(cfg.Embedder.Model,
			fmt.Sprintf("configured dimensions=%d", cfg.Embedder.Dimensions), graph.EmbeddingProbe)},
		{Name: "generator", Probe: hostedModel(answer.Model, "", answerClient.Check), Disabled: !answer.Enabled},
		{Name: "rewriter", Probe: hostedModel(rewrite.Model, "", rewriteClient.Check),
			Disabled: !rewrite.Enabled || !cfg.History.Enabled},
		{Name: "contextual_enrichment", Probe: hostedModel(contextual.Model, "", graph.ContextualProbe),
			Disabled: !contextual.Enabled},
		{Name: "reranker", Probe: hostedModel(cfg.Reranker.Model, "", graph.RerankerProbe), Disabled: !cfg.Reranker.Enabled},
		{Name: "pdf", Disabled: !cfg.PDF.Enabled, Probe: readiness.HealthProbe(graph.PDFProbe)},
	}})
	ready := func(ctx context.Context) api.ReadinessReport {
		report := readinessChecker.Check(ctx)
		checks := make(map[string]api.ReadinessCheck, len(report.Checks))
		for name, check := range report.Checks {
			checks[name] = api.ReadinessCheck{
				Ready:   check.Ready,
				Model:   check.Model,
				Error:   check.Error,
				Details: check.Details,
			}
		}
		return api.ReadinessReport{Ready: report.Ready, Checks: checks}
	}
	var handler http.Handler
	var drain func(context.Context) error
	if cfg.Google.Enabled() {
		probes := api.NewRouter(http.NewServeMux(), api.NewDependencies(api.DependenciesConfig{
			Readiness: ready, ReadinessTimeout: cfg.HTTP.ReadinessTimeout, Log: log,
		}))
		login := newGoogleLogin(cfg.Google)
		private := newPrivateWorkspaces(login.identity, probes, func(ctx context.Context, subject string) (workspace, error) {
			userCfg := scopeWorkspaceConfig(cfg, subject)
			ctx, cancel := context.WithTimeout(ctx, cfg.HTTP.StartupTimeout)
			defer cancel()
			return newWorkspace(ctx, &userCfg, graph, gen, rewriter, ready, true, log)
		}, log)
		private.issuer, private.ledger = googleIssuer, graph.Budget
		guests := newGuests(graph.Budget, func(ctx context.Context) (workspace, error) {
			guest := *cfg
			guest.Documents.Paths = nil
			guest.Documents.Mode = config.DocumentsModeUploadOnly
			// Allow one PDF plus multipart headers while bounding guest memory.
			guest.Ingest.MaxUploadBytes = min(guest.Ingest.MaxUploadBytes, max(4<<20, guest.Ingest.MaxPDFBytes+1_000_000))
			guest.Ingest.MaxFileBytes = min(guest.Ingest.MaxFileBytes, 4<<20)
			guest.Ingest.MaxChunksPerFile = min(guest.Ingest.MaxChunksPerFile, 256)
			guest.Ingest.Workers = 1
			guest.Chat.Adaptive = true // Guests can start chatting before uploading any documents.
			guest.Chat.MaxRetainedTurns = min(guest.Chat.MaxRetainedTurns, 4)
			guest.Enrichment.Contextual.Enabled = false
			quiet := slog.New(slog.DiscardHandler)
			return serveWorkspace(ctx, &guest, graph, gen, rewriter, ready, true, quiet, graph.NewGuestWorkspace(&guest, quiet), &memory.History{})
		})
		handler = login.handler(guests.wrap(private))
		drain = func(ctx context.Context) error { return errors.Join(guests.drain(ctx), private.drain(ctx)) }
	} else {
		local, err := newWorkspace(startupCtx, cfg, graph, gen, rewriter, ready, false, log)
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+sessionPath, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"google":false,"authenticated":false}`))
		})
		mux.Handle("/debug/metrics", metricsHandler(graph.Telemetry))
		mux.Handle("/", local.handler)
		handler, drain = mux, local.drain
	}
	handler = deps.RequestLog(handler)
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

func newWorkspace(ctx context.Context, cfg *config.Config, graph *runtime.Runtime, gen generation.Generator,
	rewriter rewriting.Rewriter, ready func(context.Context) api.ReadinessReport, private bool, log *slog.Logger) (workspace, error) {
	storage, err := graph.NewWorkspace(ctx, cfg, log)
	if err != nil {
		return workspace{}, fmt.Errorf("workspace storage: %w", err)
	}
	return serveWorkspace(ctx, cfg, graph, gen, rewriter, ready, private, log, storage, nil)
}
func serveWorkspace(ctx context.Context, cfg *config.Config, graph *runtime.Runtime, gen generation.Generator,
	rewriter rewriting.Rewriter, ready func(context.Context) api.ReadinessReport, private bool, log *slog.Logger, storage *runtime.Workspace, guest *memory.History) (workspace, error) {
	chatConfig := chat.DependenciesConfig{
		Adaptive: cfg.Chat.Adaptive, HasDocuments: storage.HasDocuments,
		Searcher:             storage.Searcher,
		Generator:            gen,
		Rewriter:             rewriter,
		RewriteTurns:         cfg.Rewriter.Turns,
		MaxContextTokens:     cfg.Chat.MaxContextTokens,
		ContextWindowTokens:  cfg.Generator.ContextWindowTokens,
		ReservedOutputTokens: cfg.Generator.MaxOutputTokens,
		EventBuffer:          cfg.Chat.EventBuffer,
		MaxEventLogBytes:     cfg.Chat.MaxEventLogBytes,
		MaxRetainedTurns:     cfg.Chat.MaxRetainedTurns,
		FinishedTurnTTL:      cfg.Chat.FinishedTurnTTL,
		PersistTimeout:       cfg.Chat.PersistTimeout,
		DestructiveGate:      graph.Gates.AcquireFunc(gates.Destructive),
		Model:                cfg.Generator.Model,
		Telemetry:            graph.Telemetry,
		Log:                  log,
	}

	apiConfig := api.DependenciesConfig{
		Ingest:                  storage.Ingest,
		DocumentVersions:        storage.DocumentVersions,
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
		Readiness:               ready,
		Log:                     log,
	}

	if guest != nil {
		chatConfig.History = guest
		apiConfig.History = guest
	} else if cfg.History.Enabled {
		h, err := qdranthistory.NewDependencies(qdranthistory.DependenciesConfig{
			Clients:      graph.Clients,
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
	return workspace{
		handler: api.NewRouter(http.NewServeMux(), api.NewDependencies(apiConfig)),
		drain:   chatService.Drain,
	}, nil
}
