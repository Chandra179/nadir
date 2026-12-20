// Package runtime builds the shared infrastructure graph used by executable
// entry points. It owns wiring, not domain policy or HTTP lifecycle.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"nadir/internal/bootstrap/budget"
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
	"nadir/internal/providers/cloudhttp"
	"nadir/internal/providers/memory"
	qdrantcache "nadir/internal/providers/qdrant/cache"
	qdrantstore "nadir/internal/providers/qdrant/documents"
	"nadir/internal/providers/qdrant/shared"

	qdrant "github.com/qdrant/go-client/qdrant"
	"log/slog"
)

// Workspace owns the mutable document, retrieval, and cache state for one corpus.
type Workspace struct {
	Searcher         search.Retriever
	Ingest           indexing.Ingest
	Reset            func(context.Context) error
	HasDocuments     func(context.Context) (bool, error)
	DocumentVersions func(context.Context) (map[string]string, error)
}

// Runtime shares provider clients and process-wide limits between workspaces.
type Runtime struct {
	Budget           *budget.Ledger
	GenerationPolicy cloudhttp.Policy
	Clients          qdrantutil.Clients
	Gates            *gates.Controller
	Telemetry        *observability.Recorder
	QdrantHealth     func(context.Context) error
	EmbeddingProbe   func(context.Context) error
	RerankerProbe    func(context.Context) error
	PDFProbe         func(context.Context) error
	ContextualProbe  func(context.Context) error
	Close            func() error

	embedder  *cloudflare.Embedder
	reranker  *cloudflare.Reranker
	enricher  enrichment.Enricher
	converter interface {
		Convert(context.Context, string, []byte) ([]byte, error)
	}
	cacheWrites *gates.Runner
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

// NewDependencies opens the shared provider clients and process-wide gates.
func NewDependencies(cfg *config.Config, log *slog.Logger) (*Runtime, error) {
	if cfg == nil {
		return nil, fmt.Errorf("runtime config is required")
	}
	var ledger *budget.Ledger
	if cfg.Production {
		if !cfg.Google.Enabled() {
			return nil, errors.New("production requires Google login")
		}
		var err error
		ledger, err = budget.Open(cfg.Budget)
		if err != nil {
			return nil, fmt.Errorf("AI budget: %w", err)
		}
	}
	basePolicy := cloudhttp.Policy{Reserve: ledger.Reserve}
	generationPolicy := basePolicy
	generationPolicy.Acquire = gates.NewGate(cfg.Gates.Generation.MaxConcurrent, cfg.Gates.Generation.QueueTimeout).Acquire
	database, err := qdrantClientConfig(cfg.Qdrant)
	if err != nil {
		return nil, err
	}
	conn, err := qdrant.NewGrpcClient(database)
	if err != nil {
		return nil, fmt.Errorf("qdrant dial: %w", err)
	}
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
	embedding := cfg.Embedder
	emb := cloudflare.NewEmbedder(cloudflare.New(config.HostedAddress(embedding.Addr),
		os.Getenv(embedding.APIKeyEnv), embedding.Model, embedding.RequestTimeout).WithPolicy(basePolicy), embedding.Dimensions)
	cacheWrites := gates.NewBackgroundRunner(2, 10*time.Second)
	qdrantHealth := conn.Qdrant()
	rt := &Runtime{
		Budget:           ledger,
		GenerationPolicy: generationPolicy,
		Clients:          qdrantutil.NewClients(conn.Conn()),
		Gates:            operationGates,
		Telemetry:        telemetry,
		QdrantHealth: func(ctx context.Context) error {
			_, err := qdrantHealth.HealthCheck(ctx, &qdrant.HealthCheckRequest{})
			return err
		},
		EmbeddingProbe: emb.Check,
		Close: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return errors.Join(cacheWrites.Close(ctx), conn.Close())
		},
		embedder:    emb,
		cacheWrites: cacheWrites,
	}
	if cfg.Reranker.Enabled {
		ranking := cfg.Reranker
		gate := gates.NewGate(ranking.MaxConcurrent, ranking.QueueTimeout)
		rt.reranker = cloudflare.NewReranker(cloudflare.New(config.HostedAddress(ranking.Addr),
			os.Getenv(ranking.APIKeyEnv), ranking.Model, ranking.RequestTimeout).WithPolicy(basePolicy), gate.Acquire)
		rt.RerankerProbe = rt.reranker.Check
		log.Info("cloud reranker enabled", slog.String("model", ranking.Model))
	}
	if cfg.Enrichment.Contextual.Enabled {
		contextual := cfg.Enrichment.Contextual
		client := chatcompletion.New(contextual.Addr, os.Getenv(contextual.APIKeyEnv),
			contextual.Model, cfg.Enrichment.RequestTimeout, 128).WithPolicy(generationPolicy)
		rt.enricher, rt.ContextualProbe = client, client.Check
	}
	if converter := documentIntake(cfg.PDF, basePolicy); converter != nil {
		rt.converter, rt.PDFProbe = converter, converter.Check
	}
	return rt, nil
}

// NewWorkspace opens document and cache collections for one workspace.
func (rt *Runtime) NewWorkspace(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Workspace, error) {
	documentsCollection := vectorCollection(cfg.Qdrant.Collection, cfg.Embedder)
	cacheCollection := vectorCollection(cfg.SemanticCache.Collection, cfg.Embedder)
	log.Info("hosted vector collections", slog.String("documents", documentsCollection),
		slog.String("semantic_cache", cacheCollection))
	store, err := qdrantstore.NewDependencies(qdrantstore.DependenciesConfig{
		Clients:         rt.Clients,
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

	emb := rt.embedder
	if err := store.EnsureCollection(ctx, emb.Dimensions()); err != nil {
		return nil, fmt.Errorf("qdrant ensure collection: %w", err)
	}

	var semanticCache cache.SemanticCache
	if cfg.SemanticCache.Enabled {
		backend, cacheErr := qdrantcache.NewDependencies(qdrantcache.DependenciesConfig{
			Clients:    rt.Clients,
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
				Telemetry: rt.Telemetry,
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

	return rt.connect(cfg, log, store, semanticCache), nil
}

type documentStore interface {
	GetAllFileSHAs(context.Context) (map[string]string, error)
	HasDocuments(context.Context) (bool, error)
	DeleteAll(context.Context) error
	DeleteDocument(context.Context, string) error
	ReplaceDocument(context.Context, string, string, []indexing.IndexedChunk) error
	HybridSearch(context.Context, []float32, string, int, *search.Filter) (search.HybridSearchResult, error)
	KeywordSearch(context.Context, string, int, *search.Filter) ([]search.SearchCandidate, error)
}

// NewGuestWorkspace deliberately skips all collection and cache initialization.
func (rt *Runtime) NewGuestWorkspace(cfg *config.Config, log *slog.Logger) *Workspace {
	return rt.connect(cfg, log, &memory.Documents{}, nil)
}

func (rt *Runtime) connect(cfg *config.Config, log *slog.Logger, store documentStore, semanticCache cache.SemanticCache) *Workspace {
	emb := rt.embedder
	searchConfig := search.DependenciesConfig{
		Embedder:                emb,
		Store:                   store,
		CandidateMul:            cfg.Reranker.CandidateMul,
		AdaptiveRerank:          cfg.Reranker.AdaptiveEnabled,
		AdaptiveMarginThreshold: cfg.Reranker.AdaptiveMarginThreshold,
		SemanticCache:           semanticCache,
		CacheWrite:              rt.cacheWrites.Submit,
		QueryPrefix:             cfg.Embedder.QueryPrefix,
		MaxQueryChars:           cfg.Search.MaxQueryChars,
		MaxFragments:            cfg.Search.MaxFragments,
		MaxConcurrentFragments:  cfg.Search.MaxConcurrentFragments,
		MaxTopK:                 cfg.Search.MaxTopK,
		MaxChunksPerFile:        cfg.Search.MaxChunksPerFile,
		Fusion:                  retrievalFusionConfig(cfg.Search.Fusion),
		Telemetry:               rt.Telemetry,
		Log:                     log,
	}
	if rt.reranker != nil {
		searchConfig.Reranker = rt.reranker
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
		Enricher:          rt.enricher,
		DocumentConverter: rt.converter,
		Reset:             store.DeleteAll,
		ClearCache:        clearCache,
		Gates:             rt.Gates.AcquireFunc(gates.Indexing),
		DestructiveGate:   rt.Gates.AcquireFunc(gates.Destructive),
		Telemetry:         rt.Telemetry,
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

	return &Workspace{
		Searcher: searcher, Ingest: ingestService, Reset: ingestService.DeleteAll,
		HasDocuments:     store.HasDocuments,
		DocumentVersions: store.GetAllFileSHAs,
	}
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
