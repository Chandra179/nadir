package cloudflare

import (
	"context"
	"fmt"
	"math"
)

type Embedder struct {
	*Client
	dimensions int
}

func NewEmbedder(client *Client, dimensions int) *Embedder {
	return &Embedder{Client: client, dimensions: dimensions}
}

func (e *Embedder) Dimensions() int { return e.dimensions }

func (e *Embedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vectors, err := e.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *Embedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	if len(texts) == 0 {
		return vectors, nil
	}
	payload := struct {
		Input      []string `json:"input"`
		Dimensions int      `json:"dimensions"`
	}{texts, e.dimensions}
	var result struct {
		Data []struct {
			Index     *int      `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := e.run(ctx, payload, &result); err != nil {
		return nil, fmt.Errorf("Workers AI embedding: %w", err)
	}
	if len(result.Data) != len(texts) {
		return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(result.Data), len(texts))
	}
	for _, row := range result.Data {
		if row.Index == nil || *row.Index < 0 || *row.Index >= len(vectors) || vectors[*row.Index] != nil {
			return nil, fmt.Errorf("invalid or duplicate embedding index")
		}
		if len(row.Embedding) != e.dimensions {
			return nil, fmt.Errorf("embedding %d dimensions mismatch: got %d, want %d", *row.Index, len(row.Embedding), e.dimensions)
		}
		for _, value := range row.Embedding {
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				return nil, fmt.Errorf("embedding %d contains a non-finite value", *row.Index)
			}
		}
		vectors[*row.Index] = row.Embedding
	}
	return vectors, nil
}
