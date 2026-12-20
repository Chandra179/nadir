package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"nadir/internal/bootstrap/budget"
	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/gates"
	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/rewriting"
	"nadir/internal/core/documents/enrichment"
	"nadir/internal/core/observability"
	"nadir/internal/providers/chatcompletion"
	"nadir/internal/providers/cloudflare"
	"nadir/internal/providers/cloudhttp"
	"nadir/internal/providers/llamaparse"
	"nadir/internal/providers/qdrant/shared"

	qdrant "github.com/qdrant/go-client/qdrant"
)

// All workspaces share the same clients and concurrency limits.
type providers struct {
	budget    *budget.Ledger
	generator generation.Generator
	rewriter  rewriting.Rewriter
	ready     readinessChecks
	clients   qdrantutil.Clients
	gates     *gates.Controller
	telemetry *observability.Recorder
	close     func() error

	embedder  *cloudflare.Embedder
	reranker  *cloudflare.Reranker
	enricher  enrichment.Enricher
	converter interface {
		Convert(context.Context, string, []byte) ([]byte, error)
	}
	cacheWrites *gates.Runner
}

// newProviders opens the shared provider clients and process-wide gates.
func newProviders(cfg *config.Config, log *slog.Logger) (*providers, error) {
	if cfg == nil {
		return nil, fmt.Errorf("server config is required")
	}
	var ledger *budget.Ledger
	if cfg.Production {
		if !cfg.Google.Enabled() {
			return nil, errors.New("production requires Google login")
		}
		var err error
		ledger, err = budget.Open(cfg.AIBudget)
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
		IndexingQueueTimeout: cfg.Gates.Indexing.QueueTimeout,
		Destructive: gates.OperationConfig{
			MaxConcurrent: cfg.Gates.DestructiveOperations.MaxConcurrent,
			QueueTimeout:  cfg.Gates.DestructiveOperations.QueueTimeout,
		},
		Recorder: telemetry,
	})
	embedding := cfg.Embedder
	emb := cloudflare.NewEmbedder(cloudflare.New(config.HostedAddress(embedding.Addr),
		os.Getenv(embedding.APIKeyEnv), embedding.Model, embedding.RequestTimeout).WithPolicy(basePolicy), embedding.Dimensions)
	cacheWrites := gates.NewBackgroundRunner(2, 10*time.Second)
	qdrantHealth := conn.Qdrant()
	services := &providers{
		budget:    ledger,
		clients:   qdrantutil.NewClients(conn.Conn()),
		gates:     operationGates,
		telemetry: telemetry,
		close: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return errors.Join(cacheWrites.Close(ctx), conn.Close())
		},
		embedder:    emb,
		cacheWrites: cacheWrites,
	}
	var contextualProbe, pdfProbe, rerankerProbe func(context.Context) error
	if cfg.Reranker.Enabled {
		ranking := cfg.Reranker
		gate := gates.NewGate(ranking.MaxConcurrent, ranking.QueueTimeout)
		services.reranker = cloudflare.NewReranker(cloudflare.New(config.HostedAddress(ranking.Addr),
			os.Getenv(ranking.APIKeyEnv), ranking.Model, ranking.RequestTimeout).WithPolicy(basePolicy), gate.Acquire)
		rerankerProbe = services.reranker.Check
		log.Info("cloud reranker enabled", slog.String("model", ranking.Model))
	}
	contextual := cfg.Enrichment.Contextual
	if contextual.Enabled {
		client := chatcompletion.New(contextual.Addr, os.Getenv(contextual.APIKeyEnv),
			contextual.Model, cfg.Enrichment.RequestTimeout, 128).WithPolicy(generationPolicy)
		services.enricher, contextualProbe = client, client.Check
	}
	if converter := documentIntake(cfg.PDF, basePolicy); converter != nil {
		services.converter, pdfProbe = converter, converter.Check
	}
	answer := cfg.Generator
	answerClient := chatcompletion.New(answer.Addr, os.Getenv(answer.APIKeyEnv), answer.Model, answer.RequestTimeout, answer.MaxOutputTokens).WithPolicy(generationPolicy)
	if answer.Enabled {
		services.generator = answerClient
		log.Info("hosted answer generation enabled", slog.String("model", answer.Model))
	}

	rewrite := cfg.Rewriter
	rewriteClient := chatcompletion.New(rewrite.Addr, os.Getenv(rewrite.APIKeyEnv), rewrite.Model, rewrite.RequestTimeout, 128).WithPolicy(generationPolicy)
	if rewrite.Enabled && cfg.History.Enabled {
		services.rewriter = rewriteClient
	}

	services.ready = readinessChecks{
		{
			Name: "qdrant",
			Probe: healthProbe(func(ctx context.Context) error {
				_, err := qdrantHealth.HealthCheck(ctx, &qdrant.HealthCheckRequest{})
				return err
			}),
		},
		{Name: "embedding", Probe: hostedModel(cfg.Embedder.Model,
			fmt.Sprintf("configured dimensions=%d", cfg.Embedder.Dimensions), emb.Check)},
		{Name: "generator", Probe: hostedModel(answer.Model, "", answerClient.Check), Disabled: !answer.Enabled},
		{Name: "rewriter", Probe: hostedModel(rewrite.Model, "", rewriteClient.Check),
			Disabled: !rewrite.Enabled || !cfg.History.Enabled},
		{Name: "contextual_enrichment", Probe: hostedModel(contextual.Model, "", contextualProbe),
			Disabled: !contextual.Enabled},
		{Name: "reranker", Probe: hostedModel(cfg.Reranker.Model, "", rerankerProbe), Disabled: !cfg.Reranker.Enabled},
		{Name: "pdf", Disabled: !cfg.PDF.Enabled, Probe: healthProbe(pdfProbe)},
	}
	return services, nil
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

func documentIntake(cfg config.PDFConfig, policy cloudhttp.Policy) interface {
	Convert(context.Context, string, []byte) ([]byte, error)
	Check(context.Context) error
} {
	if !cfg.Enabled {
		return nil
	}
	return llamaparse.New(cfg.Addr, os.Getenv(cfg.APIKeyEnv), cfg.RequestTimeout).WithPolicy(policy)
}
