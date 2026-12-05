package cloudflare

import (
	"context"
	"fmt"
	"sort"

	"nadir/internal/core/retrieval/search"
)

type Reranker struct {
	*Client
	acquire func(context.Context) (func(), error)
}

func NewReranker(client *Client, acquire func(context.Context) (func(), error)) *Reranker {
	return &Reranker{Client: client, acquire: acquire}
}

func (r *Reranker) Rerank(ctx context.Context, query string, candidates []search.SearchCandidate) ([]search.SearchCandidate, error) {
	if len(candidates) == 0 {
		return candidates, nil
	}
	release, err := r.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	type passage struct {
		Text string `json:"text"`
	}
	contexts := make([]passage, len(candidates))
	for i, candidate := range candidates {
		text := candidate.WindowText
		if text == "" {
			text = candidate.Text
		}
		contexts[i] = passage{Text: text}
	}
	payload := struct {
		Query    string    `json:"query"`
		Contexts []passage `json:"contexts"`
		TopK     int       `json:"top_k"`
	}{query, contexts, len(contexts)}
	var result struct {
		Response []struct {
			ID    *int     `json:"id"`
			Score *float32 `json:"score"`
		} `json:"response"`
	}
	if err := r.run(ctx, payload, &result); err != nil {
		return nil, fmt.Errorf("Workers AI rerank: %w", err)
	}
	if len(result.Response) != len(candidates) {
		return nil, fmt.Errorf("rerank score count mismatch: got %d, want %d", len(result.Response), len(candidates))
	}
	ranked := append([]search.SearchCandidate(nil), candidates...)
	seen := make([]bool, len(ranked))
	for _, row := range result.Response {
		if row.ID == nil || *row.ID < 0 || *row.ID >= len(ranked) || seen[*row.ID] || row.Score == nil {
			return nil, fmt.Errorf("invalid or duplicate rerank result")
		}
		seen[*row.ID] = true
		ranked[*row.ID].Score = *row.Score
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].Score > ranked[j].Score })
	return ranked, nil
}
