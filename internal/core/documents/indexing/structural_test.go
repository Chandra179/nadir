package indexing

import (
	"strings"
	"testing"

	"nadir/internal/core/documents/chunking"
)

func TestStructuralEnrichmentStaysOutOfCitations(t *testing.T) {
	const raw = "# Fire-Flyer\n\n## Abstract\n\nDistributed storage.\n\n## References\n\nDAOS."
	for _, enabled := range []bool{true, false} {
		d := NewDependencies(DependenciesConfig{Chunker: chunking.NewDependencies(chunking.DependenciesConfig{ChunkSize: 512}), Embedder: fakeEmbedder{}, StructuralEnabled: enabled})
		plan, err := d.planFile(t.Context(), "paper.md", raw, "sha")
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.chunks) != 2 {
			t.Fatalf("got %d sections", len(plan.chunks))
		}
		for i, c := range plan.chunks {
			marker := []string{"Document overview", "Bibliography of cited works"}[i]
			if strings.Contains(c.SparseText, marker) != enabled || enabled && !strings.Contains(c.SparseText, "Fire-Flyer") {
				t.Errorf("wrong search metadata %q", c.SparseText)
			}
			if c.Text != []string{"Distributed storage.", "DAOS."}[i] || strings.Contains(c.WindowText, marker) {
				t.Errorf("source changed: %+v", c)
			}
		}
	}
}
