// Package config loads, validates, and normalizes application configuration.
package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the complete application configuration loaded from YAML and
// environment overrides.
type Config struct {
	Production    bool                `yaml:"production"`
	AIBudget      AIBudgetConfig      `yaml:"ai_budget"`
	HTTP          HTTPConfig          `yaml:"http"`
	Google        GoogleConfig        `yaml:"-"`
	Profiling     ProfilingConfig     `yaml:"profiling"`
	Middleware    MiddlewareConfig    `yaml:"middleware"`
	Documents     DocumentsConfig     `yaml:"documents"`
	Ingest        IngestConfig        `yaml:"ingest"`
	Qdrant        QdrantConfig        `yaml:"qdrant"`
	Embedder      EmbedderConfig      `yaml:"embedder"`
	Chunker       ChunkerConfig       `yaml:"chunker"`
	Search        SearchConfig        `yaml:"search"`
	Reranker      RerankerConfig      `yaml:"reranker"`
	Gates         GatesConfig         `yaml:"gates"`
	SemanticCache SemanticCacheConfig `yaml:"semantic_cache"`
	Generator     GeneratorConfig     `yaml:"generator"`
	Chat          ChatConfig          `yaml:"chat"`
	Rewriter      RewriterConfig      `yaml:"rewriter"`
	History       HistoryConfig       `yaml:"history"`
	Enrichment    EnrichmentConfig    `yaml:"enrichment"`
	PDF           PDFConfig           `yaml:"pdf"`
}

// AIBudgetConfig reserves an operator-supplied worst-case price per provider POST.
type AIBudgetConfig struct {
	DailyCallsPerUser  int    `yaml:"daily_calls_per_user"`
	DailyMicroUSD      int    `yaml:"daily_micro_usd"`
	MaxRequestMicroUSD int    `yaml:"max_request_micro_usd"`
	UsageDirectory     string `yaml:"usage_directory"`
}

// ChatConfig tunes the chat use-case (ADR 0006): prompt assembly and the
// streaming turn lifecycle.
type ChatConfig struct {
	Adaptive         bool          `yaml:"adaptive"`
	MaxContextTokens int           `yaml:"max_context_tokens"` // token budget for retrieved chunks in the prompt (default 126976)
	EventBuffer      int           `yaml:"event_buffer"`
	MaxEventLogBytes int64         `yaml:"max_event_log_bytes"`
	MaxRetainedTurns int           `yaml:"max_retained_turns"`
	FinishedTurnTTL  time.Duration `yaml:"finished_turn_ttl"`
	PersistTimeout   time.Duration `yaml:"persist_timeout"`
}

// HTTPConfig controls the API listener and its request/server timeouts.
type HTTPConfig struct {
	Addr              string        `yaml:"addr"`
	ReadTimeout       time.Duration `yaml:"read_timeout"`
	UploadReadTimeout time.Duration `yaml:"upload_read_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	StartupTimeout    time.Duration `yaml:"startup_timeout"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
	ReadinessTimeout  time.Duration `yaml:"readiness_timeout"`
}

const GoogleCallback = "/api/v1/auth/google/callback"

type GoogleConfig struct {
	ClientID, ClientSecret, RedirectURI, SessionSecret string
}

func (c GoogleConfig) Enabled() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.RedirectURI != "" && len(c.SessionSecret) >= 32
}

// ProfilingConfig controls the optional local pprof listener. Profiling is
// disabled by default and, when enabled, must bind to loopback so diagnostic
// endpoints are not exposed as part of the API surface.
type ProfilingConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

// MiddlewareConfig controls cross-cutting HTTP middleware.
type MiddlewareConfig struct {
	Timeout time.Duration `yaml:"timeout"`
	Logger  LoggerConfig  `yaml:"logger"`
}

// LoggerConfig controls structured log output.
type LoggerConfig struct {
	Level string `yaml:"level"`
}

// DocumentsConfig points to one or more local directories of text files.
type DocumentsConfig struct {
	Paths          []string `yaml:"paths"`
	IgnorePatterns []string `yaml:"ignore_patterns"`
	Mode           string   `yaml:"mode"` // upload-only | mirror
}

const (
	DocumentsModeUploadOnly = "upload-only"
	DocumentsModeMirror     = "mirror"
)

// PDFConfig controls optional PDF document intake through LlamaParse.
type PDFConfig struct {
	APIKeyEnv      string        `yaml:"api_key_env"`
	Enabled        bool          `yaml:"enabled"`
	Addr           string        `yaml:"addr"`
	RequestTimeout time.Duration `yaml:"request_timeout"`
}

// QdrantConfig identifies the Qdrant collection and retrieval defaults.
type QdrantConfig struct {
	URL         string `yaml:"url"`
	Collection  string `yaml:"collection"`
	TopK        int    `yaml:"top_k"`
	PrefetchMul int    `yaml:"prefetch_mul"` // store-level candidate multiplier for hybrid search legs (default 5)

	// HNSW tuning for the documents collection. Zero keeps Qdrant's server
	// default. Build parameters apply only to collections created after the
	// change (first start or a reset); HnswEf applies to every query.
	HnswM                 int `yaml:"hnsw_m"`                   // graph degree per node
	HnswEfConstruct       int `yaml:"hnsw_ef_construct"`        // candidate list size while building
	HnswFullScanThreshold int `yaml:"hnsw_full_scan_threshold"` // KB; filtered segments below this scan exactly
	IndexingThreshold     int `yaml:"indexing_threshold"`       // KB; a segment is HNSW-indexed once it exceeds this
	HnswEf                int `yaml:"hnsw_ef"`                  // candidate list size at query time
}

// EmbedderConfig selects the embedding provider and vector contract.
type EmbedderConfig struct {
	Addr           string        `yaml:"addr"`
	APIKeyEnv      string        `yaml:"api_key_env"`
	Model          string        `yaml:"model"`
	Dimensions     int           `yaml:"dimensions"`
	RequestTimeout time.Duration `yaml:"request_timeout"`
	QueryPrefix    string        `yaml:"query_prefix"`
	DocumentPrefix string        `yaml:"document_prefix"`
	// MaxInputChars bounds the dense model input while lexical search keeps the full chunk.
	MaxInputChars int `yaml:"max_input_chars"`
}

// ChunkerConfig selects the document chunking strategy and its bounds.
type ChunkerConfig struct {
	Provider     string `yaml:"provider"`
	ChunkSize    int    `yaml:"chunk_size"`
	ChunkOverlap int    `yaml:"chunk_overlap"`
	WindowSize   int    `yaml:"window_size"` // sentences before+after each sentence; used by sentence-window provider
}

// IngestConfig also controls the backoff used for retrying embed calls during ingest.
type IngestConfig struct {
	MaxAttempts      uint64        `yaml:"max_attempts"`
	InitialInterval  time.Duration `yaml:"initial_interval"`
	MaxInterval      time.Duration `yaml:"max_interval"`
	Multiplier       float64       `yaml:"multiplier"`
	Workers          int           `yaml:"workers"`
	MaxFileBytes     int64         `yaml:"max_file_bytes"`
	MaxPDFBytes      int64         `yaml:"max_pdf_bytes"`
	MaxUploadBytes   int64         `yaml:"max_upload_bytes"`
	EmbedBatchSize   int           `yaml:"embed_batch_size"`
	MaxChunksPerFile int           `yaml:"max_chunks_per_file"`
}

// SearchConfig bounds work derived from user-controlled queries. These are
// operational limits, not retrieval-quality knobs: they prevent one request
// from creating an unbounded number of embeddings or Qdrant calls.
type SearchConfig struct {
	MaxQueryChars          int          `yaml:"max_query_chars"`
	MaxFragments           int          `yaml:"max_fragments"`
	MaxConcurrentFragments int          `yaml:"max_concurrent_fragments"`
	MaxTopK                int          `yaml:"max_top_k"`
	MaxChunksPerFile       int          `yaml:"max_chunks_per_file"`
	Fusion                 FusionConfig `yaml:"fusion"`
}

// FusionConfig controls the opt-in Retrieval-side calibrated fusion path.
// Values are rank weights and small lexical boosts; raw dense/BM25 scores are
// never combined because their scales are provider-specific.
type FusionConfig struct {
	Enabled          bool                           `yaml:"enabled"`
	RRFK             int                            `yaml:"rrf_k"`
	DenseWeight      float32                        `yaml:"dense_weight"`
	BM25Weight       float32                        `yaml:"bm25_weight"`
	ExactMatchBoost  float32                        `yaml:"exact_match_boost"`
	HeaderMatchBoost float32                        `yaml:"header_match_boost"`
	MinExactTokens   int                            `yaml:"min_exact_tokens"`
	MinHeaderTokens  int                            `yaml:"min_header_tokens"`
	Profiles         map[string]FusionProfileConfig `yaml:"profiles"`
}

type FusionProfileConfig struct {
	DenseWeight      float32 `yaml:"dense_weight"`
	BM25Weight       float32 `yaml:"bm25_weight"`
	ExactMatchBoost  float32 `yaml:"exact_match_boost"`
	HeaderMatchBoost float32 `yaml:"header_match_boost"`
	MinExactTokens   int     `yaml:"min_exact_tokens"`
	MinHeaderTokens  int     `yaml:"min_header_tokens"`
}

// RerankerConfig controls the optional cross-encoder reranker Adapter.
type RerankerConfig struct {
	MaxConcurrent           int           `yaml:"max_concurrent"`
	QueueTimeout            time.Duration `yaml:"queue_timeout"`
	APIKeyEnv               string        `yaml:"api_key_env"`
	Enabled                 bool          `yaml:"enabled"`
	Addr                    string        `yaml:"addr"`                      // Workers AI base URL
	Model                   string        `yaml:"model"`                     // hosted cross-encoder model
	CandidateMul            int           `yaml:"candidate_mul"`             // fetch topK*candidate_mul before reranking (default 3)
	RequestTimeout          time.Duration `yaml:"request_timeout"`           // timeout for one hosted reranking request
	AdaptiveEnabled         bool          `yaml:"adaptive_enabled"`          // invoke the reranker only for low-confidence hybrid results
	AdaptiveMarginThreshold float32       `yaml:"adaptive_margin_threshold"` // relative fused top-result margin below which reranking is required
}

// GatesConfig bounds generation, single-writer indexing and destructive mutations.
type GatesConfig struct {
	Generation GateOperationConfig `yaml:"generation"`
	Indexing   struct {
		QueueTimeout time.Duration `yaml:"queue_timeout"`
	} `yaml:"indexing"`
	DestructiveOperations GateOperationConfig `yaml:"destructive_operations"`
}

// GateOperationConfig bounds one process-wide operation budget.
type GateOperationConfig struct {
	MaxConcurrent int           `yaml:"max_concurrent"`
	QueueTimeout  time.Duration `yaml:"queue_timeout"`
}

// SemanticCacheConfig controls persistence and matching for cached searches.
type SemanticCacheConfig struct {
	Enabled    bool          `yaml:"enabled"`
	Collection string        `yaml:"collection"` // Qdrant collection name for cache (default: search_cache)
	Threshold  float32       `yaml:"threshold"`  // cosine similarity cutoff, e.g. 0.90
	TTL        time.Duration `yaml:"ttl"`        // zero = no expiry
}

// GeneratorConfig controls the optional answer-generation LLM.
type GeneratorConfig struct {
	Enabled             bool          `yaml:"enabled"`
	Addr                string        `yaml:"addr"`
	APIKeyEnv           string        `yaml:"api_key_env"`
	Model               string        `yaml:"model"`
	RequestTimeout      time.Duration `yaml:"request_timeout"`
	MaxOutputTokens     int           `yaml:"max_output_tokens"`
	ContextWindowTokens int           `yaml:"context_window_tokens"`
}

// HistoryConfig persists chat sessions/turns to a dedicated Qdrant
// collection (reuses the same Qdrant instance as document search/semantic
// cache, no extra infra required).
type HistoryConfig struct {
	Enabled         bool   `yaml:"enabled"`
	Collection      string `yaml:"collection"`
	SessionPageSize int    `yaml:"session_page_size"`
	TurnPageSize    int    `yaml:"turn_page_size"`
}

// RewriterConfig enables conversational query rewriting (Rewrite-Retrieve-
// Read): follow-up turns are rewritten into standalone search queries
// against the session's last N turns. Skipped on the first turn; failures
// fall back to the raw query.
type RewriterConfig struct {
	APIKeyEnv      string        `yaml:"api_key_env"`
	Enabled        bool          `yaml:"enabled"`
	Turns          int           `yaml:"turns"` // prior turns fed to the rewriter (default 4)
	RequestTimeout time.Duration `yaml:"request_timeout"`
	Addr           string        `yaml:"addr"`
	Model          string        `yaml:"model"`
}

// EnrichmentConfig controls structural cues and optional per-chunk LLM introductions.
// Changes apply when a file is indexed.
type EnrichmentConfig struct {
	Structural     bool             `yaml:"structural"`
	RequestTimeout time.Duration    `yaml:"request_timeout"`
	Contextual     ContextualConfig `yaml:"contextual"`
}

// ContextualConfig enables Anthropic-style contextual retrieval: a short
// LLM-written situational summary is prepended to each chunk before it is
// embedded/indexed.
type ContextualConfig struct {
	APIKeyEnv string `yaml:"api_key_env"`
	Enabled   bool   `yaml:"enabled"`
	Addr      string `yaml:"addr"`
	Model     string `yaml:"model"`
}

// DefaultPath is the shipped YAML configuration, relative to the repository
// root where `go run ./cmd/api` is invoked.
const DefaultPath = "internal/bootstrap/configuration/config.yaml"

// Load reads the YAML file at path, applies environment overrides, and
// validates the result.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var cfg Config
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := cfg.applyEnv(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// applyEnv overrides config fields from environment variables.
// Env vars take precedence over config.yaml values.
func (c *Config) applyEnv() error {
	for _, env := range []string{
		"OLLAMA_ADDR", "HOST_OLLAMA_ADDR", "EMBEDDER_API_KEY", "EMBEDDER_NUM_GPU",
		"INFERENCE_PROFILE", "INFERENCE_OLLAMA_KEEP_ALIVE", "GENERATOR_THINK",
		"GENERATOR_NUM_CTX", "REWRITE_THINK", "CONTEXTUAL_THINK", "RERANKER_DEVICE",
		"RERANKER_BACKEND", "RERANKER_GPU", "RERANKER_PORT", "RERANKER_MAX_LENGTH",
		"RERANKER_TRUST_REMOTE_CODE", "HOST_RERANKER_ADDR", "DOCLING_ENABLED",
		"DOCLING_ADDR", "DOCLING_PORT", "HOST_DOCLING_ADDR",
	} {
		if _, exists := os.LookupEnv(env); exists {
			return fmt.Errorf("config: %s was removed; use the hosted inference settings", env)
		}
	}

	if err := c.envBool(&c.Production, "NADIR_PRODUCTION"); err != nil {
		return err
	}
	c.envStr(&c.AIBudget.UsageDirectory, "AI_USAGE_DIR")
	c.envStr(&c.HTTP.Addr, "HTTP_ADDR")
	c.envStr(&c.Google.ClientID, "GOOGLE_CLIENT_ID")
	c.envStr(&c.Google.ClientSecret, "GOOGLE_CLIENT_SECRET")
	c.envStr(&c.Google.RedirectURI, "GOOGLE_REDIRECT_URI")
	c.envStr(&c.Google.SessionSecret, "SESSION_SECRET")
	c.envStr(&c.Qdrant.URL, "QDRANT_URL")
	if err := c.envBool(&c.Profiling.Enabled, "PROFILING_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.Profiling.Addr, "PROFILING_ADDR")
	c.envStr(&c.Qdrant.Collection, "QDRANT_COLLECTION")
	for _, e := range []struct {
		dst *int
		env string
	}{
		{&c.Chat.MaxContextTokens, "CHAT_MAX_CONTEXT_TOKENS"},
		{&c.Qdrant.HnswM, "QDRANT_HNSW_M"},
		{&c.Qdrant.HnswEfConstruct, "QDRANT_HNSW_EF_CONSTRUCT"},
		{&c.Qdrant.HnswFullScanThreshold, "QDRANT_HNSW_FULL_SCAN_THRESHOLD"},
		{&c.AIBudget.DailyCallsPerUser, "AI_DAILY_CALLS_PER_USER"},
		{&c.AIBudget.DailyMicroUSD, "AI_DAILY_BUDGET_MICRO_USD"},
		{&c.AIBudget.MaxRequestMicroUSD, "AI_MAX_REQUEST_MICRO_USD"},
		{&c.Qdrant.IndexingThreshold, "QDRANT_INDEXING_THRESHOLD"},
		{&c.Qdrant.HnswEf, "QDRANT_HNSW_EF"},
	} {
		if err := c.envInt(e.dst, e.env); err != nil {
			return err
		}
	}
	for _, setting := range []struct {
		dst *time.Duration
		env string
	}{
		{&c.Embedder.RequestTimeout, "EMBEDDER_REQUEST_TIMEOUT"},
		{&c.Generator.RequestTimeout, "GENERATOR_REQUEST_TIMEOUT"},
		{&c.Rewriter.RequestTimeout, "REWRITE_REQUEST_TIMEOUT"},
		{&c.Enrichment.RequestTimeout, "CONTEXTUAL_REQUEST_TIMEOUT"},
		{&c.Reranker.RequestTimeout, "RERANKER_REQUEST_TIMEOUT"},
		{&c.PDF.RequestTimeout, "PDF_REQUEST_TIMEOUT"},
	} {
		if err := c.envDuration(setting.dst, setting.env); err != nil {
			return err
		}
	}
	if err := c.envBool(&c.Enrichment.Structural, "STRUCTURAL_ENABLED"); err != nil {
		return err
	}
	if err := c.envBool(&c.Chat.Adaptive, "CHAT_ADAPTIVE"); err != nil {
		return err
	}
	if err := c.envBool(&c.Generator.Enabled, "GENERATOR_ENABLED"); err != nil {
		return err
	}

	c.envStr(&c.Embedder.Addr, "EMBEDDER_ADDR")
	c.envStr(&c.Embedder.Model, "EMBEDDER_MODEL")
	c.envStr(&c.Embedder.APIKeyEnv, "EMBEDDER_API_KEY_ENV")
	if err := c.envInt(&c.Embedder.Dimensions, "EMBEDDER_DIMENSIONS"); err != nil {
		return err
	}

	c.envStr(&c.Embedder.QueryPrefix, "EMBEDDER_QUERY_PREFIX")
	c.envStr(&c.Embedder.DocumentPrefix, "EMBEDDER_DOCUMENT_PREFIX")
	if err := c.envInt(&c.Embedder.MaxInputChars, "EMBEDDER_MAX_INPUT_CHARS"); err != nil {
		return err
	}
	c.envStr(&c.Generator.Addr, "GENERATOR_ADDR")
	c.envStr(&c.Generator.APIKeyEnv, "GENERATOR_API_KEY_ENV")
	c.envStr(&c.Generator.Model, "GENERATOR_MODEL")

	if err := c.envInt(&c.Generator.MaxOutputTokens, "GENERATOR_MAX_OUTPUT_TOKENS"); err != nil {
		return err
	}
	if err := c.envInt(&c.Generator.ContextWindowTokens, "GENERATOR_CONTEXT_WINDOW_TOKENS"); err != nil {
		return err
	}
	c.envCSV(&c.Documents.Paths, "DOCUMENTS_PATHS")
	c.envCSV(&c.Documents.IgnorePatterns, "DOCUMENTS_IGNORE_PATTERNS")
	c.envStr(&c.Documents.Mode, "DOCUMENTS_MODE")
	if err := c.envBool(&c.Search.Fusion.Enabled, "FUSION_ENABLED"); err != nil {
		return err
	}
	if err := c.envInt(&c.Search.Fusion.RRFK, "FUSION_RRF_K"); err != nil {
		return err
	}
	if err := c.envFloat32(&c.Search.Fusion.DenseWeight, "FUSION_DENSE_WEIGHT"); err != nil {
		return err
	}
	if err := c.envFloat32(&c.Search.Fusion.BM25Weight, "FUSION_BM25_WEIGHT"); err != nil {
		return err
	}
	if err := c.envFloat32(&c.Search.Fusion.ExactMatchBoost, "FUSION_EXACT_MATCH_BOOST"); err != nil {
		return err
	}
	if err := c.envFloat32(&c.Search.Fusion.HeaderMatchBoost, "FUSION_HEADER_MATCH_BOOST"); err != nil {
		return err
	}
	if err := c.envInt(&c.Search.Fusion.MinExactTokens, "FUSION_MIN_EXACT_TOKENS"); err != nil {
		return err
	}
	if err := c.envInt(&c.Search.Fusion.MinHeaderTokens, "FUSION_MIN_HEADER_TOKENS"); err != nil {
		return err
	}
	c.envStr(&c.Reranker.Addr, "RERANKER_ADDR")
	c.envStr(&c.Reranker.APIKeyEnv, "RERANKER_API_KEY_ENV")
	if err := c.envBool(&c.Reranker.Enabled, "RERANKER_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.Reranker.Model, "RERANKER_MODEL")
	if err := c.envBool(&c.Reranker.AdaptiveEnabled, "RERANKER_ADAPTIVE_ENABLED"); err != nil {
		return err
	}
	if err := c.envFloat32(&c.Reranker.AdaptiveMarginThreshold, "RERANKER_ADAPTIVE_MARGIN_THRESHOLD"); err != nil {
		return err
	}

	if err := c.envInt(&c.Reranker.MaxConcurrent, "RERANKER_MAX_CONCURRENT"); err != nil {
		return err
	}
	if err := c.envDuration(&c.Reranker.QueueTimeout, "RERANKER_QUEUE_TIMEOUT"); err != nil {
		return err
	}

	if err := c.applyGatesEnv(); err != nil {
		return err
	}
	c.envStr(&c.Middleware.Logger.Level, "LOGGER_LEVEL")
	c.envStr(&c.SemanticCache.Collection, "SEMANTIC_CACHE_COLLECTION")
	if err := c.envFloat32(&c.SemanticCache.Threshold, "SEMANTIC_CACHE_THRESHOLD"); err != nil {
		return err
	}
	if err := c.envBool(&c.History.Enabled, "HISTORY_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.History.Collection, "HISTORY_COLLECTION")
	if err := c.envInt(&c.History.SessionPageSize, "HISTORY_SESSION_PAGE_SIZE"); err != nil {
		return err
	}
	if err := c.envInt(&c.History.TurnPageSize, "HISTORY_TURN_PAGE_SIZE"); err != nil {
		return err
	}
	if err := c.envBool(&c.Enrichment.Contextual.Enabled, "CONTEXTUAL_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.Enrichment.Contextual.Addr, "CONTEXTUAL_ADDR")
	c.envStr(&c.Enrichment.Contextual.APIKeyEnv, "CONTEXTUAL_API_KEY_ENV")
	c.envStr(&c.Enrichment.Contextual.Model, "CONTEXTUAL_MODEL")

	if err := c.envBool(&c.Rewriter.Enabled, "REWRITE_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.Rewriter.Addr, "REWRITE_ADDR")
	c.envStr(&c.Rewriter.APIKeyEnv, "REWRITE_API_KEY_ENV")
	c.envStr(&c.Rewriter.Model, "REWRITE_MODEL")

	if err := c.envInt(&c.Rewriter.Turns, "REWRITE_TURNS"); err != nil {
		return err
	}
	if err := c.envBool(&c.PDF.Enabled, "PDF_ENABLED"); err != nil {
		return err
	}
	c.envStr(&c.PDF.Addr, "PDF_ADDR")
	c.envStr(&c.PDF.APIKeyEnv, "PDF_API_KEY_ENV")
	return nil
}

func (c *Config) applyGatesEnv() error {
	if err := c.envDuration(&c.Gates.Indexing.QueueTimeout, "GATES_INDEXING_QUEUE_TIMEOUT"); err != nil {
		return err
	}
	for _, item := range []struct {
		cfg     *GateOperationConfig
		maxEnv  string
		timeEnv string
	}{
		{&c.Gates.Generation, "GATES_GENERATION_MAX_CONCURRENT", "GATES_GENERATION_QUEUE_TIMEOUT"},
		{&c.Gates.DestructiveOperations, "GATES_DESTRUCTIVE_MAX_CONCURRENT", "GATES_DESTRUCTIVE_QUEUE_TIMEOUT"},
	} {
		if err := c.envInt(&item.cfg.MaxConcurrent, item.maxEnv); err != nil {
			return err
		}
		if err := c.envDuration(&item.cfg.QueueTimeout, item.timeEnv); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) envStr(dst *string, env string) {
	if v := os.Getenv(env); v != "" {
		*dst = v
	}
}

func (c *Config) envBool(dst *bool, env string) error {
	if v := os.Getenv(env); v != "" {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1":
			*dst = true
		case "false", "0":
			*dst = false
		default:
			return fmt.Errorf("config: %s must be one of true, false, 1, or 0", env)
		}
	}
	return nil
}

func (c *Config) envFloat32(dst *float32, env string) error {
	if v := os.Getenv(env); v != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 32)
		if err != nil {
			return fmt.Errorf("config: %s must be a number: %w", env, err)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("config: %s must be a finite number", env)
		}
		*dst = float32(f)
	}
	return nil
}

func (c *Config) envInt(dst *int, env string) error {
	if v := os.Getenv(env); v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("config: %s must be an integer: %w", env, err)
		}
		*dst = n
	}
	return nil
}

func (c *Config) envDuration(dst *time.Duration, env string) error {
	if v := os.Getenv(env); v != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("config: %s must be a duration: %w", env, err)
		}
		*dst = d
	}
	return nil
}

func (c *Config) envCSV(dst *[]string, env string) {
	if v := os.Getenv(env); v != "" {
		parts := strings.Split(v, ",")
		values := make([]string, 0, len(parts))
		for _, part := range parts {
			if part = strings.TrimSpace(part); part != "" {
				values = append(values, part)
			}
		}
		*dst = values
	}
}

// applyDefaults is the single production-defaults table. Package constructors
// still retain defensive defaults for direct unit tests, but a loaded Config
// always gets its runtime defaults here before validation and composition.
func (c *Config) applyDefaults() {
	if strings.TrimSpace(c.Profiling.Addr) == "" {
		c.Profiling.Addr = "127.0.0.1:6063"
	}
	if strings.TrimSpace(c.Documents.Mode) == "" {
		c.Documents.Mode = DocumentsModeUploadOnly
	}
	if c.HTTP.StartupTimeout <= 0 {
		c.HTTP.StartupTimeout = 30 * time.Second
	}
	if c.HTTP.ShutdownTimeout <= 0 {
		c.HTTP.ShutdownTimeout = 10 * time.Second
	}
	if c.HTTP.ReadinessTimeout <= 0 {
		c.HTTP.ReadinessTimeout = 15 * time.Second
	}
	if c.Qdrant.PrefetchMul <= 0 {
		c.Qdrant.PrefetchMul = 5
	}
	if c.Embedder.RequestTimeout <= 0 {
		c.Embedder.RequestTimeout = 60 * time.Second
	}
	if c.Embedder.MaxInputChars <= 0 {
		c.Embedder.MaxInputChars = 8000
	}
	if c.Ingest.MaxFileBytes <= 0 {
		c.Ingest.MaxFileBytes = 16 << 20
	}
	if c.Ingest.MaxPDFBytes <= 0 {
		c.Ingest.MaxPDFBytes = c.Ingest.MaxFileBytes
	}
	if c.Ingest.MaxUploadBytes <= 0 {
		c.Ingest.MaxUploadBytes = max(64<<20, c.Ingest.MaxPDFBytes+1_000_000)
	}
	if c.Ingest.Workers <= 0 {
		c.Ingest.Workers = 8
	}
	if c.Ingest.EmbedBatchSize <= 0 {
		c.Ingest.EmbedBatchSize = 64
	}
	if c.Ingest.MaxChunksPerFile <= 0 {
		c.Ingest.MaxChunksPerFile = 10000
	}
	if c.Search.MaxQueryChars <= 0 {
		c.Search.MaxQueryChars = 8192
	}
	if c.Search.MaxFragments <= 0 {
		c.Search.MaxFragments = 16
	}
	if c.Search.MaxConcurrentFragments <= 0 {
		c.Search.MaxConcurrentFragments = 8
	}
	if c.Search.MaxTopK <= 0 {
		c.Search.MaxTopK = 50
	}
	if c.Search.MaxChunksPerFile <= 0 {
		c.Search.MaxChunksPerFile = 12
	}
	if c.Search.Fusion.RRFK <= 0 {
		c.Search.Fusion.RRFK = 60
	}
	if c.Search.Fusion.DenseWeight <= 0 {
		c.Search.Fusion.DenseWeight = 1
	}
	if c.Search.Fusion.BM25Weight <= 0 {
		c.Search.Fusion.BM25Weight = 1
	}
	if c.Search.Fusion.MinExactTokens <= 0 {
		c.Search.Fusion.MinExactTokens = 1
	}
	if c.Search.Fusion.MinHeaderTokens <= 0 {
		c.Search.Fusion.MinHeaderTokens = 1
	}
	if c.Reranker.CandidateMul <= 0 {
		c.Reranker.CandidateMul = 3
	}
	if c.Reranker.RequestTimeout <= 0 {
		c.Reranker.RequestTimeout = 30 * time.Second
	}
	if c.Reranker.AdaptiveMarginThreshold <= 0 {
		c.Reranker.AdaptiveMarginThreshold = 0.01
	}

	if c.Reranker.MaxConcurrent == 0 {
		c.Reranker.MaxConcurrent = 1
	}
	if c.Reranker.QueueTimeout == 0 {
		c.Reranker.QueueTimeout = 30 * time.Second
	}

	if c.Gates.Generation.MaxConcurrent == 0 {
		c.Gates.Generation.MaxConcurrent = 2
	}
	if c.Gates.Generation.QueueTimeout == 0 {
		c.Gates.Generation.QueueTimeout = 5 * time.Second
	}
	if c.Gates.Indexing.QueueTimeout == 0 {
		c.Gates.Indexing.QueueTimeout = 5 * time.Second
	}
	if c.Gates.DestructiveOperations.MaxConcurrent == 0 {
		c.Gates.DestructiveOperations.MaxConcurrent = 1
	}
	if c.Gates.DestructiveOperations.QueueTimeout == 0 {
		c.Gates.DestructiveOperations.QueueTimeout = 10 * time.Second
	}
	if c.Chat.MaxContextTokens <= 0 {
		c.Chat.MaxContextTokens = 126976
	}
	if c.Chat.EventBuffer <= 0 {
		c.Chat.EventBuffer = 4096
	}
	if c.Chat.MaxEventLogBytes <= 0 {
		c.Chat.MaxEventLogBytes = 1 << 20
	}
	if c.Chat.MaxRetainedTurns <= 0 {
		c.Chat.MaxRetainedTurns = 64
	}
	if c.Chat.FinishedTurnTTL <= 0 {
		c.Chat.FinishedTurnTTL = 10 * time.Minute
	}
	if c.Chat.PersistTimeout <= 0 {
		c.Chat.PersistTimeout = 5 * time.Second
	}
	if c.History.SessionPageSize <= 0 {
		c.History.SessionPageSize = 50
	}
	if c.History.TurnPageSize <= 0 {
		c.History.TurnPageSize = 500
	}
	if c.SemanticCache.Threshold == 0 {
		c.SemanticCache.Threshold = 0.90
	}
	if c.Enrichment.RequestTimeout <= 0 {
		c.Enrichment.RequestTimeout = 120 * time.Second
	}
	if c.Generator.RequestTimeout <= 0 {
		c.Generator.RequestTimeout = 120 * time.Second
	}
	if c.Generator.MaxOutputTokens <= 0 {
		c.Generator.MaxOutputTokens = 4096
	}
	if c.Generator.ContextWindowTokens <= 0 {
		c.Generator.ContextWindowTokens = 131072
	}
	if c.Rewriter.Enabled && c.Rewriter.Turns <= 0 {
		c.Rewriter.Turns = 6
	}
	if c.Rewriter.RequestTimeout <= 0 {
		c.Rewriter.RequestTimeout = 8 * time.Second
	}
	if c.PDF.RequestTimeout <= 0 {
		c.PDF.RequestTimeout = 120 * time.Second
	}
}

func (c *Config) Validate() error {
	c.applyDefaults()
	if c.Profiling.Enabled && !isLoopbackAddr(c.Profiling.Addr) {
		return fmt.Errorf("config: profiling.addr must bind to loopback when profiling.enabled is true")
	}
	g := c.Google
	if c.Production {
		if !g.Enabled() {
			return fmt.Errorf("config: production requires GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_REDIRECT_URI and SESSION_SECRET (at least 32 bytes)")
		}
		b := c.AIBudget
		if b.DailyCallsPerUser <= 0 || b.MaxRequestMicroUSD <= 0 || b.DailyMicroUSD < b.MaxRequestMicroUSD || strings.TrimSpace(b.UsageDirectory) == "" {
			return fmt.Errorf("config: production requires positive AI_DAILY_CALLS_PER_USER, AI_MAX_REQUEST_MICRO_USD, sufficient AI_DAILY_BUDGET_MICRO_USD and AI_USAGE_DIR")
		}
	}
	if g != (GoogleConfig{}) {
		u, err := url.Parse(g.RedirectURI)
		if !g.Enabled() || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.EscapedPath() != GoogleCallback || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return fmt.Errorf("config: Google login requires a complete web client, HTTPS callback at %s and SESSION_SECRET of at least 32 bytes", GoogleCallback)
		}
		if len(c.Documents.Paths) > 0 || c.Documents.Mode != DocumentsModeUploadOnly {
			return fmt.Errorf("config: private workspaces only accept browser or API uploads")
		}
	}
	switch c.Documents.Mode {
	case DocumentsModeUploadOnly:
	case DocumentsModeMirror:
		if len(c.Documents.Paths) == 0 {
			return fmt.Errorf("config: documents.paths must not be empty when documents.mode is mirror")
		}
	default:
		return fmt.Errorf("config: documents.mode must be upload-only or mirror")
	}
	for _, role := range c.cloudRoles() {
		if !role.enabled {
			continue
		}
		if err := validateCloudEndpoint(role.name, role.addr, role.keyEnv); err != nil {
			return err
		}
		if role.requiresModel && strings.TrimSpace(role.model) == "" {
			return fmt.Errorf("config: %s.model must not be empty", role.name)
		}
	}

	if c.Embedder.Dimensions <= 0 {
		return fmt.Errorf("config: embedder.dimensions must be > 0")
	}

	if _, _, err := c.Qdrant.GRPCEndpoint(); err != nil {
		return err
	}
	if c.Qdrant.Collection == "" {
		return fmt.Errorf("config: qdrant.collection must not be empty")
	}
	if c.Qdrant.TopK <= 0 {
		return fmt.Errorf("config: qdrant.top_k must be > 0")
	}
	if c.Qdrant.HnswM < 0 || c.Qdrant.HnswEfConstruct < 0 || c.Qdrant.HnswFullScanThreshold < 0 ||
		c.Qdrant.IndexingThreshold < 0 || c.Qdrant.HnswEf < 0 {
		return fmt.Errorf("config: qdrant.hnsw_* and qdrant.indexing_threshold must be >= 0 (0 keeps the Qdrant default)")
	}
	if c.Search.Fusion.RRFK <= 0 || c.Search.Fusion.DenseWeight <= 0 || c.Search.Fusion.BM25Weight <= 0 {
		return fmt.Errorf("config: search.fusion.rrf_k and rank weights must be > 0")
	}
	if c.Search.Fusion.ExactMatchBoost < 0 || c.Search.Fusion.HeaderMatchBoost < 0 ||
		math.IsNaN(float64(c.Search.Fusion.ExactMatchBoost)) || math.IsInf(float64(c.Search.Fusion.ExactMatchBoost), 0) ||
		math.IsNaN(float64(c.Search.Fusion.HeaderMatchBoost)) || math.IsInf(float64(c.Search.Fusion.HeaderMatchBoost), 0) {
		return fmt.Errorf("config: search.fusion boosts must be finite and >= 0")
	}
	if c.Search.Fusion.MinExactTokens <= 0 || c.Search.Fusion.MinHeaderTokens <= 0 {
		return fmt.Errorf("config: search.fusion token thresholds must be > 0")
	}
	for name, profile := range c.Search.Fusion.Profiles {
		switch name {
		case "factoid", "formula", "procedure", "comparison", "multi_hop":
		default:
			return fmt.Errorf("config: search.fusion.profiles.%s is not a supported query type", name)
		}
		if profile.DenseWeight <= 0 || profile.BM25Weight <= 0 || profile.MinExactTokens <= 0 || profile.MinHeaderTokens <= 0 ||
			profile.ExactMatchBoost < 0 || profile.HeaderMatchBoost < 0 {
			return fmt.Errorf("config: search.fusion.profiles.%s has invalid weights, boosts, or thresholds", name)
		}
	}
	if c.Chunker.ChunkSize <= 0 {
		return fmt.Errorf("config: chunker.chunk_size must be > 0")
	}
	if c.Chunker.ChunkOverlap < 0 || c.Chunker.ChunkOverlap >= c.Chunker.ChunkSize {
		return fmt.Errorf("config: chunker.chunk_overlap must be >= 0 and < chunker.chunk_size")
	}

	if c.Reranker.AdaptiveMarginThreshold <= 0 || c.Reranker.AdaptiveMarginThreshold > 1 || math.IsNaN(float64(c.Reranker.AdaptiveMarginThreshold)) || math.IsInf(float64(c.Reranker.AdaptiveMarginThreshold), 0) {
		return fmt.Errorf("config: reranker.adaptive_margin_threshold must be > 0 and <= 1")
	}

	if c.Reranker.MaxConcurrent <= 0 {
		return fmt.Errorf("config: reranker.max_concurrent must be > 0")
	}
	if c.Reranker.QueueTimeout <= 0 {
		return fmt.Errorf("config: reranker.queue_timeout must be > 0")
	}
	for _, item := range []struct {
		name string
		cfg  GateOperationConfig
	}{
		{"generation", c.Gates.Generation},
		{"destructive_operations", c.Gates.DestructiveOperations},
	} {
		if item.cfg.MaxConcurrent <= 0 {
			return fmt.Errorf("config: gates.%s.max_concurrent must be > 0", item.name)
		}
		if item.cfg.QueueTimeout <= 0 {
			return fmt.Errorf("config: gates.%s.queue_timeout must be > 0", item.name)
		}
	}
	if c.Gates.Indexing.QueueTimeout <= 0 {
		return fmt.Errorf("config: gates.indexing.queue_timeout must be > 0")
	}

	if c.Chat.EventBuffer > 16384 {
		return fmt.Errorf("config: chat.event_buffer must be <= 16384")
	}
	if c.Chat.MaxEventLogBytes > 16<<20 {
		return fmt.Errorf("config: chat.max_event_log_bytes must be <= 16777216")
	}
	if c.Chat.MaxRetainedTurns > 1024 {
		return fmt.Errorf("config: chat.max_retained_turns must be <= 1024")
	}
	if c.History.SessionPageSize > 1000 {
		return fmt.Errorf("config: history.session_page_size must be <= 1000")
	}
	if c.History.TurnPageSize > 5000 {
		return fmt.Errorf("config: history.turn_page_size must be <= 5000")
	}
	if c.SemanticCache.Threshold < 0 || c.SemanticCache.Threshold > 1 {
		return fmt.Errorf("config: semantic_cache.threshold must be > 0 and <= 1")
	}
	if c.SemanticCache.Enabled && strings.TrimSpace(c.SemanticCache.Collection) == "" {
		return fmt.Errorf("config: semantic_cache.collection must not be empty when semantic_cache.enabled is true")
	}

	if c.Generator.MaxOutputTokens <= 0 || c.Generator.MaxOutputTokens > 4096 {
		return fmt.Errorf("config: generator.max_output_tokens must be > 0 and <= 4096")
	}

	if c.Generator.Enabled && c.Generator.ContextWindowTokens <= c.Generator.MaxOutputTokens+64 {
		return fmt.Errorf("config: generator.context_window_tokens must leave room for the prompt after reserving output tokens")
	}
	if c.History.Enabled && strings.TrimSpace(c.History.Collection) == "" {
		return fmt.Errorf("config: history.collection must not be empty when history.enabled is true")
	}

	return nil
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type cloudRole struct {
	name, addr, keyEnv, model string
	enabled, requiresModel    bool
}

const accountPlaceholder = "{account_id}"

func (c *Config) cloudRoles() []cloudRole {
	return []cloudRole{
		{"embedder", c.Embedder.Addr, c.Embedder.APIKeyEnv, c.Embedder.Model, true, true},
		{"generator", c.Generator.Addr, c.Generator.APIKeyEnv, c.Generator.Model, c.Generator.Enabled, true},
		{"rewriter", c.Rewriter.Addr, c.Rewriter.APIKeyEnv, c.Rewriter.Model, c.Rewriter.Enabled, true},
		{"enrichment.contextual", c.Enrichment.Contextual.Addr, c.Enrichment.Contextual.APIKeyEnv, c.Enrichment.Contextual.Model, c.Enrichment.Contextual.Enabled, true},
		{"reranker", c.Reranker.Addr, c.Reranker.APIKeyEnv, c.Reranker.Model, c.Reranker.Enabled, true},
		{"pdf", c.PDF.Addr, c.PDF.APIKeyEnv, "", c.PDF.Enabled, false},
	}
}

func validateCloudEndpoint(role, addr, keyEnv string) error {
	endpoint, err := url.Parse(strings.ReplaceAll(addr, accountPlaceholder, "account"))
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		strings.EqualFold(endpoint.Hostname(), "localhost") || net.ParseIP(endpoint.Hostname()) != nil {
		return fmt.Errorf("config: %s.addr must be a hosted HTTPS base URL", role)
	}
	if strings.TrimSpace(keyEnv) == "" || strings.ContainsAny(keyEnv, " \t\r\n=") {
		return fmt.Errorf("config: %s.api_key_env must name a credential environment variable", role)
	}
	return nil
}

// GRPCEndpoint resolves the hosted HTTPS cluster URL to its TLS gRPC port.
func (c QdrantConfig) GRPCEndpoint() (string, int, error) {
	if c.URL == "" {
		return "", 0, fmt.Errorf("config: set QDRANT_URL to the hosted Qdrant cluster URL")
	}
	endpoint, err := url.Parse(c.URL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" ||
		strings.Contains(c.URL, "#") || (endpoint.EscapedPath() != "" && endpoint.EscapedPath() != "/") {
		return "", 0, fmt.Errorf("config: qdrant.url must be an HTTPS cluster URL with an optional gRPC port")
	}
	port := 6334
	if endpoint.Port() != "" {
		port, err = strconv.Atoi(endpoint.Port())
		if err != nil || port < 1 || port > 65535 || port == 6333 {
			return "", 0, fmt.Errorf("config: qdrant.url must use a valid gRPC port (default 6334)")
		}
	}
	host := endpoint.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host, port, nil
}

// HostedAddress expands the Workers AI account placeholder at startup.
func HostedAddress(addr string) string {
	return strings.ReplaceAll(addr, accountPlaceholder, strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID")))
}

// ValidateCloudCredentials runs at startup so inspecting configuration alone
// never requires secrets. Credential values never enter the configuration.
func (c *Config) ValidateCloudCredentials() error {
	if strings.TrimSpace(os.Getenv("QDRANT_API_KEY")) == "" {
		return fmt.Errorf("config: hosted Qdrant requires QDRANT_API_KEY")
	}
	for _, role := range c.cloudRoles() {
		if !role.enabled {
			continue
		}
		if strings.Contains(role.addr, accountPlaceholder) {
			id := strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID"))
			if len(id) != 32 || strings.ContainsFunc(id, func(r rune) bool {
				return !strings.ContainsRune("0123456789abcdefABCDEF", r)
			}) {
				return fmt.Errorf("config: %s requires a 32-character hexadecimal CLOUDFLARE_ACCOUNT_ID", role.name)
			}
		}
		if strings.TrimSpace(os.Getenv(role.keyEnv)) == "" {
			return fmt.Errorf("config: %s requires credential environment variable %s", role.name, role.keyEnv)
		}
	}
	return nil
}
