package search

import (
	"context"
	"slices"
	"testing"
)

func TestOverviewIntent(t *testing.T) {
	for _, q := range []string{"whats the docs about", "What’s this paper about?", "Summarize the uploaded document", "give me an overview of the file", "What are these PDFs about?", "Summarize atlas.md", "Summarize the paper with citations", "what is this about?"} {
		if !IsOverview(q) {
			t.Errorf("missed %q", q)
		}
	}
	for _, q := range []string{"What about the second one?", "summarize this text: hello", "summarize this: hello", "What is DAOS?", "Summarize the references", "summarize section 2", "What does the paper say about indexing?"} {
		if IsOverview(q) {
			t.Errorf("false positive %q", q)
		}
	}
}

type openingStore struct{ *searchTestStore }

func (o openingStore) DocumentOpenings(context.Context, *Filter, int, int) ([]SearchCandidate, error) {
	return []SearchCandidate{{FilePath: "a", Header: "Abstract", Text: "Fire-Flyer File System", LineStart: 4}}, nil
}

type reverseRanker struct{ seen int }

func (r *reverseRanker) Rerank(_ context.Context, _ string, c []SearchCandidate) ([]SearchCandidate, error) {
	r.seen = len(c)
	slices.Reverse(c)
	return c, nil
}

func TestOverviewAndReranker(t *testing.T) {
	store := openingStore{&searchTestStore{results: []SearchCandidate{
		{FilePath: "a", Header: "References", Text: "DAOS", LineStart: 499, Score: 1},
		{FilePath: "a", Header: "3.2 Overview", Text: "Storage", LineStart: 148, Score: 0.9},
		{FilePath: "a", Header: "Discussion", Text: "Results", LineStart: 200, Score: 0.8},
	}}}
	ranker := &reverseRanker{}
	policy := &searchTestCache{}
	d := NewDependencies(DependenciesConfig{Store: store, Embedder: embTestEmbedder{}, MaxChunksPerFile: 2, CandidateMul: 3, Reranker: ranker, SemanticCache: policy})
	result, err := d.Query(t.Context(), Request{Query: "whats the docs about", TopK: 2})
	if err != nil || ranker.seen != 4 || len(result.Chunks) != 2 || result.Chunks[0].Header != "Abstract" || result.Chunks[1].Header != "3.2 Overview" || policy.getCalls != 0 {
		t.Fatalf("overview %+v, err=%v, candidates=%d", result, err, ranker.seen)
	}
}

func TestSectionRankingPreservesExplicitReferences(t *testing.T) {
	c := []SearchCandidate{{Header: "Details", SectionPath: "Paper > References > Details"}, {Header: "Main"}}
	rankSections(c, "Which references mention DAOS?")
	if c[0].Header == "Main" {
		t.Fatal("ignored explicit reference request")
	}
	rankSections(c, "Does DAOS support reads?")
	if c[0].Header != "Main" {
		t.Fatal("failed to demote references")
	}
}
