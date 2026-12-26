package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLoadShippedYAML parses the shipped config.yaml (same directory) so a value
// the decoder rejects (e.g. a bare 0 where yaml.v3 expects a duration string like 0s)
// breaks the build's tests instead of server startup.
func TestLoadShippedYAML(t *testing.T) {
	t.Setenv("CHAT_ADAPTIVE", "")
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	cfg, err := Load("config.yaml")
	if err != nil {
		t.Fatalf("Load(config.yaml): %v", err)
	}
	if cfg.Chat.Adaptive {
		t.Fatal("adaptive routing should be opt-in")
	}
	if cfg.Ingest.MaxPDFBytes != 90_000_000 || cfg.Ingest.MaxFileBytes != 16<<20 || cfg.Ingest.MaxUploadBytes != 91_000_000 {
		t.Fatal("expected room for a 90 MB PDF plus multipart headers and a 16 MiB Markdown limit")
	}
	if cfg.HTTP.UploadReadTimeout <= cfg.HTTP.ReadTimeout {
		t.Fatal("uploads need a longer read deadline than ordinary requests")
	}
	if cfg.HTTP.WriteTimeout != 0 {
		t.Fatalf("HTTP.WriteTimeout = %v, want 0 (disabled)", cfg.HTTP.WriteTimeout)
	}
	if cfg.Qdrant.TopK <= 0 || cfg.Embedder.Model == "" {
		t.Fatalf("shipped config must validate into a usable state, got %+v", cfg)
	}
	if cfg.Generator.MaxOutputTokens != 4096 {
		t.Fatalf("shipped generator.max_output_tokens = %d, want 4096", cfg.Generator.MaxOutputTokens)
	}
	if cfg.Documents.Mode != DocumentsModeUploadOnly {
		t.Fatalf("shipped config documents mode = %q, want %q", cfg.Documents.Mode, DocumentsModeUploadOnly)
	}
	if len(cfg.Documents.Paths) != 0 || len(cfg.Documents.IgnorePatterns) != 0 {
		t.Fatalf("shipped config must leave source directories opt-in, got %v", cfg.Documents.Paths)
	}
	if cfg.Embedder.Model != "@cf/google/embeddinggemma-2" || cfg.Embedder.Dimensions != 768 ||
		cfg.Generator.Model != "openai/gpt-oss-20b" || cfg.Chat.MaxContextTokens != 126976 || cfg.Generator.ContextWindowTokens != 131072 ||
		!cfg.Enrichment.Structural || cfg.Search.MaxChunksPerFile != 12 || cfg.Qdrant.TopK != 12 ||
		cfg.Rewriter.Turns != 6 || cfg.Rewriter.Model != "qwen/qwen3.8-27b" || cfg.Reranker.Enabled || cfg.PDF.Enabled {
		t.Fatal("shipped configuration must use hosted model defaults with optional roles off")
	}
	if cfg.Search.Fusion.Enabled || cfg.Search.Fusion.RRFK != 60 || cfg.Search.Fusion.DenseWeight != 1 || cfg.Search.Fusion.BM25Weight != 1 {
		t.Fatalf("shipped config must keep calibrated fusion opt-in with explicit baseline knobs, got %+v", cfg.Search.Fusion)
	}
	if cfg.Reranker.AdaptiveEnabled || cfg.Reranker.AdaptiveMarginThreshold != 0.01 {
		t.Fatal("shipped config must keep adaptive reranking opt-in until release-gated quality evidence exists")
	}
	if cfg.AIBudget.DailyCallsPerUser != 100 || cfg.AIBudget.UsageDirectory != ".local/usage" {
		t.Fatalf("unexpected AI budget defaults: %+v", cfg.AIBudget)
	}
	if cfg.History.SessionPageSize != 50 || cfg.History.TurnPageSize != 500 {
		t.Fatalf("shipped history page sizes = %+v, want 50/500", cfg.History)
	}
	if cfg.Gates.Indexing.QueueTimeout != 5*time.Second || cfg.Gates.DestructiveOperations.MaxConcurrent != 1 {
		t.Fatalf("shipped gate budgets = %+v, want explicit process-wide limits", cfg.Gates)
	}
}

func TestApplyEnvOverrides(t *testing.T) {
	t.Setenv("CHAT_ADAPTIVE", "true")
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("EMBEDDER_MODEL", "@cf/test/embed")
	t.Setenv("EMBEDDER_DIMENSIONS", "768")
	t.Setenv("EMBEDDER_QUERY_PREFIX", "task: search result | query: ")
	t.Setenv("EMBEDDER_DOCUMENT_PREFIX", "title: none | text: ")
	t.Setenv("GENERATOR_MAX_OUTPUT_TOKENS", "256")
	t.Setenv("RERANKER_ENABLED", "false") // explicit false still counts as an env override
	t.Setenv("RERANKER_ADAPTIVE_ENABLED", "true")
	t.Setenv("RERANKER_ADAPTIVE_MARGIN_THRESHOLD", "0.02")
	t.Setenv("SEMANTIC_CACHE_THRESHOLD", "0.95")
	t.Setenv("SEMANTIC_CACHE_COLLECTION", "search_cache_staging")
	t.Setenv("REWRITE_ENABLED", "true")
	t.Setenv("DOCUMENTS_PATHS", "/app/source, /app/extra")
	t.Setenv("DOCUMENTS_MODE", "mirror")
	t.Setenv("FUSION_ENABLED", "true")
	t.Setenv("FUSION_RRF_K", "30")
	t.Setenv("FUSION_DENSE_WEIGHT", "1.5")
	t.Setenv("FUSION_BM25_WEIGHT", "0.75")
	t.Setenv("FUSION_EXACT_MATCH_BOOST", "0.02")
	t.Setenv("FUSION_HEADER_MATCH_BOOST", "0.01")
	t.Setenv("FUSION_MIN_EXACT_TOKENS", "2")
	t.Setenv("FUSION_MIN_HEADER_TOKENS", "1")
	t.Setenv("GENERATOR_REQUEST_TIMEOUT", "90s")
	t.Setenv("REWRITE_API_KEY_ENV", "CUSTOM_REWRITE_KEY")
	t.Setenv("HISTORY_SESSION_PAGE_SIZE", "75")
	t.Setenv("AI_USAGE_DIR", "/var/lib/nadir/usage")
	t.Setenv("GATES_INDEXING_QUEUE_TIMEOUT", "7s")
	t.Setenv("GATES_DESTRUCTIVE_MAX_CONCURRENT", "2")
	t.Setenv("GATES_DESTRUCTIVE_QUEUE_TIMEOUT", "2s")

	var cfg Config
	if err := cfg.applyEnv(); err != nil {
		t.Fatal(err)
	}

	if !cfg.Chat.Adaptive {
		t.Fatal("adaptive override ignored")
	}
	if cfg.Qdrant.URL != "https://qdrant.example" {
		t.Fatalf("Qdrant.Addr = %q, want https://qdrant.example", cfg.Qdrant.URL)
	}
	if cfg.Embedder.Model != "@cf/test/embed" ||
		cfg.Embedder.Dimensions != 768 ||
		cfg.Embedder.QueryPrefix != "task: search result | query: " ||
		cfg.Embedder.DocumentPrefix != "title: none | text: " {
		t.Fatalf("Embedder overrides = %+v, want explicit model, dimensions, and prompts", cfg.Embedder)
	}
	if cfg.Generator.MaxOutputTokens != 256 {
		t.Fatalf("Generator.MaxOutputTokens = %d, want 256", cfg.Generator.MaxOutputTokens)
	}
	if cfg.Reranker.Enabled {
		t.Fatal("Reranker.Enabled = true, want false from RERANKER_ENABLED=false")
	}
	if !cfg.Reranker.AdaptiveEnabled || cfg.Reranker.AdaptiveMarginThreshold != 0.02 {
		t.Fatalf("adaptive reranker overrides = %+v, want enabled and threshold 0.02", cfg.Reranker)
	}
	if cfg.SemanticCache.Threshold != 0.95 {
		t.Fatalf("SemanticCache.Threshold = %v, want 0.95", cfg.SemanticCache.Threshold)
	}
	if cfg.SemanticCache.Collection != "search_cache_staging" {
		t.Fatalf("semantic cache collection = %q, want staging collection", cfg.SemanticCache.Collection)
	}
	if !cfg.Rewriter.Enabled {
		t.Fatal("Rewriter.Enabled = false, want true from REWRITE_ENABLED=true")
	}
	if len(cfg.Documents.Paths) != 2 || cfg.Documents.Paths[0] != "/app/source" || cfg.Documents.Paths[1] != "/app/extra" {
		t.Fatalf("Documents.Paths = %#v, want two trimmed paths", cfg.Documents.Paths)
	}
	if cfg.Documents.Mode != DocumentsModeMirror {
		t.Fatalf("Documents.Mode = %q, want mirror", cfg.Documents.Mode)
	}
	if !cfg.Search.Fusion.Enabled || cfg.Search.Fusion.RRFK != 30 || cfg.Search.Fusion.DenseWeight != 1.5 || cfg.Search.Fusion.BM25Weight != 0.75 ||
		cfg.Search.Fusion.ExactMatchBoost != 0.02 || cfg.Search.Fusion.HeaderMatchBoost != 0.01 || cfg.Search.Fusion.MinExactTokens != 2 {
		t.Fatalf("Fusion overrides = %+v, want explicit calibrated knobs", cfg.Search.Fusion)
	}
	if cfg.Generator.RequestTimeout != 90*time.Second || cfg.Rewriter.APIKeyEnv != "CUSTOM_REWRITE_KEY" {
		t.Fatal("hosted timeout and credential-name overrides were ignored")
	}
	if cfg.AIBudget.UsageDirectory != "/var/lib/nadir/usage" || cfg.Gates.Indexing.QueueTimeout != 7*time.Second {
		t.Fatalf("unexpected usage directory or indexing timeout: %q, %s", cfg.AIBudget.UsageDirectory, cfg.Gates.Indexing.QueueTimeout)
	}
	if cfg.History.SessionPageSize != 75 || cfg.Gates.DestructiveOperations.MaxConcurrent != 2 || cfg.Gates.DestructiveOperations.QueueTimeout != 2*time.Second {
		t.Fatalf("operational overrides = history=%+v gates=%+v", cfg.History, cfg.Gates.DestructiveOperations)
	}
}

func TestApplyEnvRejectsMalformedValues(t *testing.T) {
	for _, tt := range []struct {
		name  string
		env   string
		value string
	}{
		{name: "bool", env: "RERANKER_ENABLED", value: "sometimes"},
		{name: "float", env: "SEMANTIC_CACHE_THRESHOLD", value: "high"},
		{name: "non-finite float", env: "SEMANTIC_CACHE_THRESHOLD", value: "NaN"},
		{name: "int", env: "REWRITE_TURNS", value: "many"},
		{name: "duration", env: "GENERATOR_REQUEST_TIMEOUT", value: "soon"},
		{name: "embedder dimensions", env: "EMBEDDER_DIMENSIONS", value: "wide"},
		{name: "generator max output tokens", env: "GENERATOR_MAX_OUTPUT_TOKENS", value: "many"},
		{name: "adaptive margin", env: "RERANKER_ADAPTIVE_MARGIN_THRESHOLD", value: "wide"},
		{name: "gate timeout", env: "GATES_INDEXING_QUEUE_TIMEOUT", value: "soon"},
		{name: "history page size", env: "HISTORY_SESSION_PAGE_SIZE", value: "many"},
		{name: "hnsw m", env: "QDRANT_HNSW_M", value: "wide"},
		{name: "hnsw ef", env: "QDRANT_HNSW_EF", value: "high"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.env, tt.value)
			var cfg Config
			if err := cfg.applyEnv(); err == nil || !strings.Contains(err.Error(), tt.env) {
				t.Fatalf("applyEnv() error = %v, want malformed %s error", err, tt.env)
			}
		})
	}
}

func TestValidateRejectsInvalidAdaptiveRerankMargin(t *testing.T) {
	cfg := Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
		Reranker: RerankerConfig{AdaptiveMarginThreshold: 1.1},
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "adaptive_margin_threshold") {
		t.Fatalf("Validate() error = %v, want adaptive margin validation error", err)
	}
}

func TestLoadRejectsUnknownYAMLFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("unknown_field: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unknown_field") {
		t.Fatalf("Load() error = %v, want unknown field error", err)
	}
}

func TestIndexingOnlyAcceptsQueueTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("gates:\n  indexing:\n    max_concurrent: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "max_concurrent") {
		t.Fatalf("expected unknown indexing concurrency setting, got %v", err)
	}
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("GATES_INDEXING_QUEUE_TIMEOUT", "-1s")
	if _, err := Load("config.yaml"); err == nil || !strings.Contains(err.Error(), "gates.indexing.queue_timeout") {
		t.Fatalf("expected invalid indexing timeout, got %v", err)
	}
}

func TestValidateCentralizesProductionDefaults(t *testing.T) {
	cfg := Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.HTTP.StartupTimeout != 30*time.Second || cfg.Search.MaxTopK != 50 || cfg.Reranker.CandidateMul != 3 ||
		cfg.Reranker.MaxConcurrent != 1 {
		t.Fatalf("defaults not applied centrally: %+v", cfg)
	}
}

func TestValidateRejectsInvalidDocumentsMode(t *testing.T) {
	cfg := Config{Documents: DocumentsConfig{Mode: "delete-everything"}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "documents.mode") {
		t.Fatalf("Validate() error = %v, want documents mode validation error", err)
	}
}

func TestValidateRequiresRootsForMirroredDocuments(t *testing.T) {
	cfg := Config{Documents: DocumentsConfig{Mode: DocumentsModeMirror}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "documents.paths") {
		t.Fatalf("Validate() error = %v, want mirrored documents path validation error", err)
	}
}

func TestProfilingIsDisabledByDefaultAndLoopbackOnlyWhenEnabled(t *testing.T) {
	cfg := Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Profiling.Enabled || cfg.Profiling.Addr != "127.0.0.1:6063" {
		t.Fatalf("profiling defaults = %+v, want disabled loopback listener", cfg.Profiling)
	}

	cfg.Profiling.Enabled = true
	cfg.Profiling.Addr = "0.0.0.0:6063"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "profiling.addr") {
		t.Fatalf("Validate() error = %v, want public profiling address rejection", err)
	}
}

func TestRewriterRequiresExplicitEndpointWhenEnabled(t *testing.T) {
	cfg := Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
		Rewriter: RewriterConfig{Enabled: true, Model: "rewrite-model"},
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "rewriter.addr") {
		t.Fatal("Validate() succeeded with enabled rewriter and empty address")
	}

	cfg.Rewriter.Addr = "https://rewriter.example/v1"
	cfg.Rewriter.APIKeyEnv = "REWRITE_KEY"
	cfg.Rewriter.Model = ""
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "rewriter.model") {
		t.Fatal("Validate() succeeded with enabled rewriter and empty model")
	}
}

func TestEnabledRolesRequireExplicitConfiguration(t *testing.T) {
	tests := []struct {
		name string
		want string
		edit func(*Config)
	}{
		{
			name: "generator address",
			want: "generator.addr",
			edit: func(c *Config) { c.Generator.Enabled = true; c.Generator.Model = "answer-model" },
		},
		{
			name: "generator model",
			want: "generator.model",
			edit: func(c *Config) {
				c.Generator.Enabled = true
				c.Generator.Addr = "https://generator.example/v1"
				c.Generator.APIKeyEnv = "ANSWER_KEY"
			},
		},
		{
			name: "contextual model",
			want: "enrichment.contextual.model",
			edit: func(c *Config) {
				c.Enrichment.Contextual.Enabled = true
				c.Enrichment.Contextual.Addr = "https://contextual.example/v1"
				c.Enrichment.Contextual.APIKeyEnv = "ENRICH_KEY"
			},
		},
		{
			name: "reranker address",
			want: "reranker.addr",
			edit: func(c *Config) { c.Reranker.Enabled = true; c.Reranker.Model = "reranker-model" },
		},
		{
			name: "reranker model",
			want: "reranker.model",
			edit: func(c *Config) {
				c.Reranker.Enabled = true
				c.Reranker.Addr = "https://reranker.example/ai"
				c.Reranker.APIKeyEnv = "RERANK_KEY"
			},
		},
		{
			name: "history collection",
			want: "history.collection",
			edit: func(c *Config) { c.History.Enabled = true },
		},
		{
			name: "semantic cache collection",
			want: "semantic_cache.collection",
			edit: func(c *Config) { c.SemanticCache.Enabled = true },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{
				Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
				Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
				Chunker:  ChunkerConfig{ChunkSize: 10},
			}
			tt.edit(&cfg)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPDFRequiresAddressWhenEnabled(t *testing.T) {
	cfg := Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
		PDF:      PDFConfig{Enabled: true},
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "pdf.addr") {
		t.Fatal("Validate() succeeded with enabled PDF intake and empty address")
	}
}

func TestQdrantHNSWEnvOverridesAndValidation(t *testing.T) {
	t.Setenv("QDRANT_HNSW_M", "32")
	t.Setenv("QDRANT_HNSW_EF_CONSTRUCT", "200")
	t.Setenv("QDRANT_HNSW_FULL_SCAN_THRESHOLD", "500")
	t.Setenv("QDRANT_INDEXING_THRESHOLD", "100")
	t.Setenv("QDRANT_HNSW_EF", "128")
	cfg := Config{Qdrant: QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1}}
	if err := cfg.applyEnv(); err != nil {
		t.Fatal(err)
	}
	q := cfg.Qdrant
	if q.HnswM != 32 || q.HnswEfConstruct != 200 || q.HnswFullScanThreshold != 500 || q.IndexingThreshold != 100 || q.HnswEf != 128 {
		t.Fatalf("env overrides not applied: %+v", q)
	}

	cfg = Config{
		Qdrant:   QdrantConfig{URL: "https://qdrant.example", Collection: "documents", TopK: 1, HnswEf: -1},
		Embedder: EmbedderConfig{Addr: "https://embedding.example/ai", APIKeyEnv: "EMBED_KEY", Model: "embed", Dimensions: 3},
		Chunker:  ChunkerConfig{ChunkSize: 10},
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "hnsw") {
		t.Fatalf("Validate() error = %v, want negative HNSW rejection", err)
	}
}

func TestLegacyInferenceConfigurationIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, yaml := range []string{"embedder:\n  ollama_addr: http://localhost:11434\n", "inference:\n  profile: local\n", "docling:\n  enabled: true\n"} {
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("legacy YAML accepted: %s", yaml)
		}
	}
	t.Setenv("OLLAMA_ADDR", "http://localhost:11434")
	if _, err := Load("config.yaml"); err == nil || !strings.Contains(err.Error(), "OLLAMA_ADDR") {
		t.Fatalf("legacy environment accepted: %v", err)
	}
}

func TestValidateCloudCredentials(t *testing.T) {
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("QDRANT_API_KEY", "")
	cfg, err := Load("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateCloudCredentials(); err == nil || !strings.Contains(err.Error(), "QDRANT_API_KEY") {
		t.Fatalf("missing database key: %v", err)
	}
	t.Setenv("QDRANT_API_KEY", "database-test-key")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", strings.Repeat("a", 32))
	t.Setenv("CLOUDFLARE_API_TOKEN", "worker-secret")
	t.Setenv("GROQ_API_KEY", "test-key")
	t.Setenv("LLAMA_CLOUD_API_KEY", "")
	if err := cfg.ValidateCloudCredentials(); err != nil {
		t.Fatal(err)
	}
	cfg.PDF.Enabled = true
	if err := cfg.ValidateCloudCredentials(); err == nil || !strings.Contains(err.Error(), "LLAMA_CLOUD_API_KEY") {
		t.Fatalf("enabled PDF role must require its own key: %v", err)
	}
	if got := HostedAddress(cfg.Embedder.Addr); strings.Contains(got, "{") || !strings.Contains(got, strings.Repeat("a", 32)) {
		t.Fatalf("Workers AI account placeholder not resolved: %s", got)
	}
}

func TestHostedQdrantEndpoint(t *testing.T) {
	for _, tc := range []struct {
		url, host string
		port      int
	}{
		{"https://cluster.qdrant.example/", "cluster.qdrant.example", 6334},
		{"https://cluster.qdrant.example:443", "cluster.qdrant.example", 443},
		{"https://[2001:db8::1]:9999", "[2001:db8::1]", 9999},
		{"", "", 0},
		{"cluster.qdrant.example:6334", "", 0},
		{"http://cluster.qdrant.example:6334", "", 0},
		{"https://cluster.qdrant.example:6333", "", 0},
		{"https://cluster.qdrant.example:0", "", 0},
		{"https://cluster.qdrant.example:65536", "", 0},
		{"https://cluster.qdrant.example/collections", "", 0},
		{"https://cluster.qdrant.example?secret=value", "", 0},
		{"https://user:secret@cluster.qdrant.example", "", 0},
	} {
		host, port, err := (QdrantConfig{URL: tc.url}).GRPCEndpoint()
		if (err != nil) != (tc.port == 0) || host != tc.host || port != tc.port {
			t.Errorf("endpoint for %q = (%q, %d, %v), want (%q, %d)", tc.url, host, port, err, tc.host, tc.port)
		}
	}
}

func TestPrivateWorkspacesRequireGoogle(t *testing.T) {
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("GOOGLE_CLIENT_ID", "test-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("GOOGLE_REDIRECT_URI", "https://nadir.chan179.com/api/v1/auth/google/callback")
	t.Setenv("SESSION_SECRET", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	cfg, err := Load("config.yaml")
	if err != nil || !cfg.Google.Enabled() {
		t.Fatalf("Google login: %v", err)
	}
	t.Setenv("DOCUMENTS_PATHS", "/shared")
	if _, err := Load("config.yaml"); err == nil {
		t.Fatal("accepted server-side shared source directories in private workspace mode")
	}
	t.Setenv("DOCUMENTS_PATHS", "")
	t.Setenv("GOOGLE_REDIRECT_URI", "http://example.org"+GoogleCallback)
	if _, err := Load("config.yaml"); err == nil {
		t.Fatal("accepted insecure redirect")
	}
}

func TestProductionRequiresIdentityAndPricedBudget(t *testing.T) {
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("NADIR_PRODUCTION", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	t.Setenv("GOOGLE_REDIRECT_URI", "")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("AI_DAILY_BUDGET_MICRO_USD", "5000000")
	t.Setenv("AI_MAX_REQUEST_MICRO_USD", "1000")
	mustFail := func() {
		t.Helper()
		if _, err := Load("config.yaml"); err == nil {
			t.Fatal("accepted incomplete production configuration")
		}
	}
	mustFail()
	t.Setenv("GOOGLE_CLIENT_ID", "test-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("GOOGLE_REDIRECT_URI", "https://nadir.chan179.com/api/v1/auth/google/callback")
	t.Setenv("SESSION_SECRET", "short")
	mustFail()
	t.Setenv("SESSION_SECRET", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	cfg, err := Load("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Production || !cfg.Google.Enabled() || cfg.Gates.Indexing.QueueTimeout != 5*time.Second || cfg.Gates.Generation.MaxConcurrent != 2 || cfg.AIBudget.DailyCallsPerUser != 100 {
		t.Fatal("unexpected production defaults")
	}
	t.Setenv("AI_MAX_REQUEST_MICRO_USD", "")
	mustFail()
	t.Setenv("AI_MAX_REQUEST_MICRO_USD", "5000001")
	mustFail()
	t.Setenv("AI_MAX_REQUEST_MICRO_USD", "1")
	t.Setenv("AI_DAILY_CALLS_PER_USER", "0")
	mustFail()
}

func TestDemoContextOverrides(t *testing.T) {
	t.Setenv("QDRANT_URL", "https://qdrant.example")
	t.Setenv("CHAT_MAX_CONTEXT_TOKENS", "8192")
	t.Setenv("GENERATOR_CONTEXT_WINDOW_TOKENS", "16384")
	t.Setenv("STRUCTURAL_ENABLED", "false")
	cfg, err := Load("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enrichment.Structural || cfg.Chat.MaxContextTokens != 8192 || cfg.Generator.ContextWindowTokens != 16384 {
		t.Fatal("demo configuration overrides ignored")
	}
	cfg.Generator.ContextWindowTokens = cfg.Generator.MaxOutputTokens
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "context_window_tokens") {
		t.Fatalf("invalid context budget accepted: %v", err)
	}
}
