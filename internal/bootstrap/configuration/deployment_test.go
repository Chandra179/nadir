package config

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestComposeRunsOnlyTheAPI(t *testing.T) {
	data, err := os.ReadFile("../../../deploy/compose/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			DependsOn   map[string]any    `yaml:"depends_on"`
			Volumes     []string          `yaml:"volumes"`
		} `yaml:"services"`
		Volumes map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal(err)
	}
	app, exists := compose.Services["app"]
	if !exists || len(compose.Services) != 1 || len(app.DependsOn) != 0 || len(app.Volumes) != 0 || len(compose.Volumes) != 0 {
		t.Fatalf("expected only the API without local storage: %+v", compose)
	}
	for _, name := range []string{"DOCUMENTS_PATHS", "DOCUMENTS_MODE", "DOCUMENTS_IGNORE_PATTERNS"} {
		if _, exists := app.Environment[name]; exists {
			t.Errorf("upload-only Compose should omit %s", name)
		}
	}
	for _, name := range []string{"QDRANT_URL", "QDRANT_API_KEY", "QDRANT_COLLECTION", "GROQ_API_KEY", "CLOUDFLARE_ACCOUNT_ID", "CLOUDFLARE_API_TOKEN", "LLAMA_CLOUD_API_KEY",
		"GENERATOR_ADDR", "EMBEDDER_ADDR", "RERANKER_ENABLED", "CONTEXTUAL_ENABLED", "PDF_ENABLED",
		"HISTORY_COLLECTION", "SEMANTIC_CACHE_COLLECTION", "QDRANT_HNSW_EF"} {
		if want := "${" + name + ":-}"; app.Environment[name] != want {
			t.Errorf("Compose must pass through %s and let YAML supply defaults", name)
		}
	}
}
