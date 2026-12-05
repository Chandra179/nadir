// Package runtime builds the shared infrastructure graph used by executable
// entry points. It owns wiring, not domain policy or HTTP lifecycle.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/gates"
	"nadir/internal/core/documents/chunking"
	"nadir/internal/core/documents/enrichment"
	"nadir/internal/core/documents/indexing"
	"nadir/internal/core/observability"
	"nadir/internal/core/retrieval/cache"
	"nadir/internal/core/retrieval/search"
	"nadir/internal/providers/chatcompletion"
	"nadir/internal/providers/cloudflare"
	qdrantcache "nadir/internal/providers/qdrant/cache"
	qdrantstore "nadir/internal/providers/qdrant/documents"
	"nadir/internal/providers/qdrant/shared"

	qdrant "github.com/qdrant/go-client/qdrant"
	"log/slog"
)

// Runtime is the shared retrieval and indexing graph. Function fields are
// deliberately narrow Seams: callers receive capabilities without depending
// on adapter implementations or storage lifecycle details.
type Runtime struct {
	Clients          qdrantutil.Clients
	Gates            *gates.Controller
	Telemetry        *observability.Recorder
	Searcher         search.Retriever
	Ingest           indexing.Ingest
	Reset            func(context.Context) error
	DocumentVersions func(context.Context) (map[string]string, error)
	QdrantHealth     func(context.Context) error
	EmbeddingProbe   func(context.Context) error
	RerankerProbe    func(context.Context) error
	PDFProbe         func(context.Context) error
	ContextualProbe  func(context.Context) error
	Close            func() error
}

func retrievalFusionConfig(cfg config.FusionConfig) search.FusionConfig {
	profiles := make(map[search.QueryType]search.FusionProfile, len(cfg.Profiles))
	for name, profile := range cfg.Profiles {
		profiles[search.QueryType(name)] = search.FusionProfile{
			DenseWeight:      profile.DenseWeight,
			BM25Weight:       profile.BM25Weight,
			ExactMatchBoost:  profile.ExactMatchBoost,
			HeaderMatchBoost: profile.HeaderMatchBoost,
			MinExactTokens:   profile.MinExactTokens,
			MinHeaderTokens:  profile.MinHeaderTokens,
		}
	}
	return search.FusionConfig{
		Enabled:          cfg.Enabled,
		RRFK:             cfg.RRFK,
		DenseWeight:      cfg.DenseWeight,
		BM25Weight:       cfg.BM25Weight,
		ExactMatchBoost:  cfg.ExactMatchBoost,
		HeaderMatchBoost: cfg.HeaderMatchBoost,
		MinExactTokens:   cfg.MinExactTokens,
		MinHeaderTokens:  cfg.MinHeaderTokens,
		Profiles:         profiles,
	}
}

// NewDependencies builds the shared Qdrant, embedding, indexing, cache, and
// retrieval graph and validates its collections before returning. The caller
// owns the returned Runtime and must call Close when its process exits.
func NewDependencies(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Runtime, error) {
	if cfg == nil {
		return nil, fmt.Errorf("runtime config is required")
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	database, err := qdrantClientConfig(cfg.Qdrant)
	if err != nil {
		return nil, err
	}
	conn, err := qdrant.NewGrpcClient(database)
	if err != nil {
		return nil, fmt.Errorf("qdrant dial: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = conn.Close()
		}
	}()

	clients := qdrantutil.NewClients(conn.Conn())
	telemetry := observability.NewRecorder()
	operationGates := gates.New(gates.Config{
		Indexing: gates.OperationConfig{
			MaxConcurrent: cfg.Gates.Indexing.MaxConcurrent,
			QueueTimeout:  cfg.Gates.Indexing.QueueTimeout,
		},
		Destructive: gates.OperationConfig{
			MaxConcurrent: cfg.Gates.Destructive.MaxConcurrent,
			QueueTimeout:  cfg.Gates.Destructive.QueueTimeout,
		},
		Recorder: telemetry,
	})
	documentsCollection := vectorCollection(cfg.Qdrant.Collection, cfg.Embedder)
	cacheCollection := vectorCollection(cfg.SemanticCache.Collection, cfg.Embedder)
	log.Info("hosted vector collections", slog.String("documents", documentsCollection),
		slog.String("semantic_cache", cacheCollection))
	qdrantHealth := conn.Qdrant()
	store, err := qdrantstore.NewDependencies(qdrantstore.DependenciesConfig{
		Clients:         clients,
		Collection:      documentsCollection,
		PrefetchMul:     cfg.Qdrant.PrefetchMul,
		AdaptiveSignals: cfg.Reranker.AdaptiveEnabled || cfg.Search.Fusion.Enabled,
		HNSW: qdrantstore.HNSWConfig{
			M:                 cfg.Qdrant.HnswM,
			EfConstruct:       cfg.Qdrant.HnswEfConstruct,
			FullScanThreshold: cfg.Qdrant.HnswFullScanThreshold,
			IndexingThreshold: cfg.Qdrant.IndexingThreshold,
			Ef:                cfg.Qdrant.HnswEf,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("qdrant store init: %w", err)
	}

	embeddingConfig := cfg.Embedder
	emb := cloudflare.NewEmbedder(cloudflare.New(config.HostedAddress(embeddingConfig.Addr),
		os.Getenv(embeddingConfig.APIKeyEnv), embeddingConfig.Model, embeddingConfig.RequestTimeout),
		embeddingConfig.Dimensions)
	if err := store.EnsureCollection(ctx, emb.Dimensions()); err != nil {
		return nil, fmt.Errorf("qdrant ensure collection: %w", err)
	}

	var semanticCache cache.SemanticCache
	if cfg.SemanticCache.Enabled {
		backend, cacheErr := qdrantcache.NewDependencies(qdrantcache.DependenciesConfig{
			Clients:    clients,
			Collection: cacheCollection,
		})
		if cacheErr != nil {
			log.Error("semantic cache backend init failed", slog.Any("error", cacheErr))
		} else if cacheErr = backend.EnsureCollection(ctx, emb.Dimensions()); cacheErr != nil {
			log.Error("semantic cache ensure collection failed", slog.Any("error", cacheErr))
		} else {
			candidate, candidateErr := cache.NewDependencies(cache.DependenciesConfig{
				Backend:   backend,
				Threshold: cfg.SemanticCache.Threshold,
				TTL:       cfg.SemanticCache.TTL,
				Telemetry: telemetry,
				Version:   cachePolicyVersion(cfg),
			})
			if candidateErr != nil {
				log.Error("semantic cache init failed", slog.Any("error", candidateErr))
			} else {
				semanticCache = candidate
				log.Info("semantic cache enabled",
					slog.String("collection", cacheCollection),
					slog.Float64("threshold", float64(cfg.SemanticCache.Threshold)))
			}
		}
	}

	cacheWrites := gates.NewBackgroundRunner(2, 10*time.Second)
	defer func() {
		if !closed {
			_ = cacheWrites.Close(context.Background())
		}
	}()
	var rerankerProbe func(context.Context) error
	searchConfig := search.DependenciesConfig{
		Embedder:                emb,
		Store:                   store,
		CandidateMul:            cfg.Reranker.CandidateMul,
		AdaptiveRerank:          cfg.Reranker.AdaptiveEnabled,
		AdaptiveMarginThreshold: cfg.Reranker.AdaptiveMarginThreshold,
		SemanticCache:           semanticCache,
		CacheWrite:              cacheWrites.Submit,
		QueryPrefix:             cfg.Embedder.QueryPrefix,
		MaxQueryChars:           cfg.Search.MaxQueryChars,
		MaxFragments:            cfg.Search.MaxFragments,
		MaxConcurrentFragments:  cfg.Search.MaxConcurrentFragments,
		MaxTopK:                 cfg.Search.MaxTopK,
		MaxChunksPerFile:        cfg.Search.MaxChunksPerFile,
		Fusion:                  retrievalFusionConfig(cfg.Search.Fusion),
		Telemetry:               telemetry,
		Log:                     log,
	}
	if cfg.Reranker.Enabled {
		ranking := cfg.Reranker
		gate := gates.NewGate(ranking.MaxConcurrent, ranking.QueueTimeout)
		ranker := cloudflare.NewReranker(cloudflare.New(config.HostedAddress(ranking.Addr),
			os.Getenv(ranking.APIKeyEnv), ranking.Model, ranking.RequestTimeout), gate.Acquire)
		searchConfig.Reranker = ranker
		rerankerProbe = ranker.Check
		log.Info("cloud reranker enabled", slog.String("model", ranking.Model))
	}

	searcher := search.NewDependencies(searchConfig)

	chunker := chunking.NewDependencies(chunking.DependenciesConfig{
		Provider:     cfg.Chunker.Provider,
		ChunkSize:    cfg.Chunker.ChunkSize,
		ChunkOverlap: cfg.Chunker.ChunkOverlap,
		WindowSize:   cfg.Chunker.WindowSize,
	})
	if cfg.Chunker.Provider == chunking.ProviderSentenceWindow {
		log.Info("sentence-window chunker enabled", slog.Int("window_size", cfg.Chunker.WindowSize))
	}

	var enricher enrichment.Enricher
	var contextualProbe func(context.Context) error
	if cfg.Enrichment.Contextual.Enabled {
		contextual := cfg.Enrichment.Contextual
		client := chatcompletion.New(contextual.Addr, os.Getenv(contextual.APIKeyEnv),
			contextual.Model, cfg.Enrichment.RequestTimeout, 128)
		enricher, contextualProbe = client, client.Check
	}

	converter := documentIntake(cfg.PDF)
	var pdfProbe func(context.Context) error
	if converter != nil {
		pdfProbe = converter.Check
	}

	lifecycle := indexing.NewDocumentLifecycle()
	var clearCache func(context.Context) error
	if semanticCache != nil {
		clearCache = semanticCache.Clear
	}
	ingestService := indexing.NewDependencies(indexing.DependenciesConfig{
		Chunker:           chunker,
		Embedder:          emb,
		Store:             store,
		Coordinator:       lifecycle,
		CacheInvalidator:  semanticCache,
		Enricher:          enricher,
		DocumentConverter: converter,
		Reset:             store.DeleteAll,
		ClearCache:        clearCache,
		Gates:             operationGates.AcquireFunc(gates.Indexing),
		DestructiveGate:   operationGates.AcquireFunc(gates.Destructive),
		Telemetry:         telemetry,
		ContextualEnabled: cfg.Enrichment.Contextual.Enabled,
		Retry: indexing.RetryConfig{
			MaxAttempts:     cfg.Ingest.MaxAttempts,
			InitialInterval: cfg.Ingest.InitialInterval,
			MaxInterval:     cfg.Ingest.MaxInterval,
			Multiplier:      cfg.Ingest.Multiplier,
		},
		Workers:          cfg.Ingest.Workers,
		MaxFileBytes:     cfg.Ingest.MaxFileBytes,
		EmbedBatchSize:   cfg.Ingest.EmbedBatchSize,
		MaxChunksPerFile: cfg.Ingest.MaxChunksPerFile,
		DocumentPrefix:   cfg.Embedder.DocumentPrefix,
		MaxInputChars:    cfg.Embedder.MaxInputChars,
		Log:              log,
	})

	var closeOnce sync.Once
	var closeErr error
	closeRuntime := func() error {
		closeOnce.Do(func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			backgroundErr := cacheWrites.Close(shutdownCtx)
			closeErr = errors.Join(backgroundErr, conn.Close())
		})
		return closeErr
	}
	closed = true
	return &Runtime{
		Clients:          clients,
		Gates:            operationGates,
		Telemetry:        telemetry,
		Searcher:         searcher,
		Ingest:           ingestService,
		Reset:            ingestService.DeleteAll,
		DocumentVersions: store.GetAllFileSHAs,
		QdrantHealth: func(ctx context.Context) error {
			_, err := qdrantHealth.HealthCheck(ctx, &qdrant.HealthCheckRequest{})
			return err
		},
		EmbeddingProbe:  emb.Check,
		RerankerProbe:   rerankerProbe,
		PDFProbe:        pdfProbe,
		ContextualProbe: contextualProbe,
		Close:           closeRuntime,
	}, nil
}

func qdrantClientConfig(cfg config.QdrantConfig) (*qdrant.Config, error) {
	host, port, err := cfg.GRPCEndpoint()
	if err != nil {
		return nil, err
	}
	return &qdrant.Config{
		Host: host, Port: port, UseTLS: true, APIKey: os.Getenv("QDRANT_API_KEY"),
		SkipCompatibilityCheck: true, KeepAliveTime: -1,
	}, nil
}
