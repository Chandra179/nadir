package server

import (
	"context"
	"fmt"
	"log/slog"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/gates"
	"nadir/internal/core/documents/chunking"
	"nadir/internal/core/documents/indexing"
	"nadir/internal/core/retrieval/cache"
	"nadir/internal/core/retrieval/search"
	"nadir/internal/providers/memory"
	qdrantcache "nadir/internal/providers/qdrant/cache"
	qdrantstore "nadir/internal/providers/qdrant/documents"
)

// workspaceStorage owns the mutable document, retrieval, and cache state for one corpus.
type workspaceStorage struct {
	Searcher         search.Retriever
	Ingest           indexing.Ingest
	Reset            func(context.Context) error
	HasDocuments     func(context.Context) (bool, error)
	DocumentPreview  func(context.Context, string, string) (string, error)
	DocumentVersions func(context.Context) (map[string]string, error)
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

// openStorage opens document and cache collections for one workspace.
func (services *providers) openStorage(ctx context.Context, cfg *config.Config, log *slog.Logger) (*workspaceStorage, error) {
	documentsCollection := vectorCollection(cfg.Qdrant.Collection, cfg.Embedder)
	cacheCollection := vectorCollection(cfg.SemanticCache.Collection, cfg.Embedder)
	log.Info("hosted vector collections", slog.String("documents", documentsCollection),
		slog.String("semantic_cache", cacheCollection))
	store, err := qdrantstore.NewDependencies(qdrantstore.DependenciesConfig{
		Clients:         services.clients,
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

	emb := services.embedder
	if err := store.EnsureCollection(ctx, emb.Dimensions()); err != nil {
		return nil, fmt.Errorf("qdrant ensure collection: %w", err)
	}

	var semanticCache cache.SemanticCache
	if cfg.SemanticCache.Enabled {
		backend, cacheErr := qdrantcache.NewDependencies(qdrantcache.DependenciesConfig{
			Clients:    services.clients,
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
				Telemetry: services.telemetry,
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

	return services.connect(cfg, log, store, semanticCache), nil
}

type documentStore interface {
	DocumentPreview(context.Context, string, string) (string, error)
	GetAllFileSHAs(context.Context) (map[string]string, error)
	HasDocuments(context.Context) (bool, error)
	DeleteAll(context.Context) error
	DeleteDocument(context.Context, string) error
	ReplaceDocument(context.Context, string, string, []indexing.IndexedChunk) error
	HybridSearch(context.Context, []float32, string, int, *search.Filter) (search.HybridSearchResult, error)
	KeywordSearch(context.Context, string, int, *search.Filter) ([]search.SearchCandidate, error)
}

// guestStorage deliberately skips all collection and cache initialization.
func (services *providers) guestStorage(cfg *config.Config, log *slog.Logger) *workspaceStorage {
	return services.connect(cfg, log, &memory.Documents{}, nil)
}

func (services *providers) connect(cfg *config.Config, log *slog.Logger, store documentStore, semanticCache cache.SemanticCache) *workspaceStorage {
	emb := services.embedder
	searchConfig := search.DependenciesConfig{
		Embedder:                emb,
		Store:                   store,
		CandidateMul:            cfg.Reranker.CandidateMul,
		AdaptiveRerank:          cfg.Reranker.AdaptiveEnabled,
		AdaptiveMarginThreshold: cfg.Reranker.AdaptiveMarginThreshold,
		SemanticCache:           semanticCache,
		CacheWrite:              services.cacheWrites.Submit,
		QueryPrefix:             cfg.Embedder.QueryPrefix,
		MaxQueryChars:           cfg.Search.MaxQueryChars,
		MaxFragments:            cfg.Search.MaxFragments,
		MaxConcurrentFragments:  cfg.Search.MaxConcurrentFragments,
		MaxTopK:                 cfg.Search.MaxTopK,
		MaxChunksPerFile:        cfg.Search.MaxChunksPerFile,
		Fusion:                  retrievalFusionConfig(cfg.Search.Fusion),
		Telemetry:               services.telemetry,
		Log:                     log,
	}
	if services.reranker != nil {
		searchConfig.Reranker = services.reranker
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
		Enricher:          services.enricher,
		DocumentConverter: services.converter,
		Reset:             store.DeleteAll,
		ClearCache:        clearCache,
		Gates:             services.gates.AcquireFunc(gates.Indexing),
		DestructiveGate:   services.gates.AcquireFunc(gates.Destructive),
		Telemetry:         services.telemetry,
		ContextualEnabled: cfg.Enrichment.Contextual.Enabled,
		StructuralEnabled: cfg.Enrichment.Structural,
		Retry: indexing.RetryConfig{
			MaxAttempts:     cfg.Ingest.MaxAttempts,
			InitialInterval: cfg.Ingest.InitialInterval,
			MaxInterval:     cfg.Ingest.MaxInterval,
			Multiplier:      cfg.Ingest.Multiplier,
		},
		Workers:          cfg.Ingest.Workers,
		MaxFileBytes:     cfg.Ingest.MaxFileBytes,
		MaxPDFBytes:      cfg.Ingest.MaxPDFBytes,
		EmbedBatchSize:   cfg.Ingest.EmbedBatchSize,
		MaxChunksPerFile: cfg.Ingest.MaxChunksPerFile,
		DocumentPrefix:   cfg.Embedder.DocumentPrefix,
		MaxInputChars:    cfg.Embedder.MaxInputChars,
		Log:              log,
	})

	return &workspaceStorage{
		Searcher: searcher, Ingest: ingestService, Reset: ingestService.DeleteAll,
		HasDocuments:     store.HasDocuments,
		DocumentVersions: store.GetAllFileSHAs,
		DocumentPreview:  store.DocumentPreview,
	}
}
