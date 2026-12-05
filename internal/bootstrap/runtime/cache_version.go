package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	config "nadir/internal/bootstrap/configuration"
)

// cachePolicyVersion fingerprints the ranking and embedding contract. Corpus
// freshness is a separate cache generation; credentials never enter this
// policy identity. JSON gives deterministic ordering to fusion-profile maps.
// The version prefix changes when retrieval behavior changes without a config
// change: v3 keys entries by the question's first fragment vector and records
// the request size, and the per-file cap now backfills from lower ranks.
func cachePolicyVersion(cfg *config.Config) string {
	documents := cfg.Qdrant
	documents.URL = ""
	embedding := cfg.Embedder
	embedding.APIKeyEnv = ""
	ranking := cfg.Reranker
	ranking.APIKeyEnv = ""
	if !ranking.Enabled {
		ranking = config.RerankerConfig{}
	}
	policy := struct {
		Documents config.QdrantConfig
		Embedding config.EmbedderConfig
		Search    config.SearchConfig
		Reranker  config.RerankerConfig
	}{documents, embedding, cfg.Search, ranking}
	// The configuration contains only scalar values and a string-keyed map;
	// encoding this concrete shape cannot fail.
	raw, _ := json.Marshal(policy)
	return fmt.Sprintf("retrieval-v3:%x", sha256.Sum256(raw))
}

// vectorCollection isolates vector data across embedding profiles, including
// models that produce vectors with the same dimension.
func vectorCollection(base string, embedding config.EmbedderConfig) string {
	profile := struct {
		Model, Address, QueryPrefix, DocumentPrefix string
		Dimensions, MaxInputChars                   int
	}{
		embedding.Model, config.HostedAddress(embedding.Addr), embedding.QueryPrefix, embedding.DocumentPrefix,
		embedding.Dimensions, embedding.MaxInputChars,
	}
	raw, _ := json.Marshal(profile)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%s_cloud_%x", base, sum[:8])
}
