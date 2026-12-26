// Package memory stores one guest's documents and conversations in process memory.
package memory

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"nadir/internal/core/documents/indexing"
	"nadir/internal/core/retrieval/search"
)

// MaxGuestChunks bounds the total chunks held in one guest workspace.
const MaxGuestChunks = 4096
const maxGuestFiles = 16

type document struct {
	sha    string
	chunks []indexing.IndexedChunk
}

type Documents struct {
	mu    sync.RWMutex
	files map[string]document
}

func (d *Documents) ReplaceDocument(_ context.Context, path, sha string, chunks []indexing.IndexedChunk) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(chunks) == 0 {
		delete(d.files, path)
		return nil
	}
	if d.files == nil {
		d.files = make(map[string]document)
	}
	total := len(chunks)
	for name, f := range d.files {
		if name != path {
			total += len(f.chunks)
		}
	}
	if total > MaxGuestChunks {
		return fmt.Errorf("guest workspace exceeds %d chunks. Sign in or upload a smaller file", MaxGuestChunks)
	}
	if _, replacing := d.files[path]; !replacing && len(d.files) >= maxGuestFiles {
		return fmt.Errorf("guest workspace is limited to %d files", maxGuestFiles)
	}
	d.files[path] = document{sha, chunks}
	return nil
}

func (d *Documents) DeleteDocument(_ context.Context, path string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.files, path)
	return nil
}

func (d *Documents) DeleteAll(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files = nil
	return nil
}

func (d *Documents) HasDocuments(context.Context) (bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.files) > 0, nil
}

func (d *Documents) GetAllFileSHAs(context.Context) (map[string]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	m := make(map[string]string, len(d.files))
	for path, f := range d.files {
		m[path] = f.sha
	}
	return m, nil
}

func cosine(a, b []float32) float32 {
	if len(a) != len(b) {
		return 0
	}
	var dot, x, y float64
	for i, v := range a {
		p, q := float64(v), float64(b[i])
		dot += p * q
		x += p * p
		y += q * q
	}
	if x*y == 0 {
		return 0
	}
	return float32(dot / math.Sqrt(x*y))
}

func (d *Documents) HybridSearch(ctx context.Context, vector []float32, query string, k int, filter *search.Filter) (search.HybridSearchResult, error) {
	return d.search(ctx, vector, query, k, filter, 0)
}

// DocumentOpenings uses the same workspace and version filters as hybrid search.
func (d *Documents) DocumentOpenings(ctx context.Context, filter *search.Filter, maxLine, limit int) ([]search.SearchCandidate, error) {
	result, err := d.search(ctx, nil, "", limit, filter, maxLine)
	return result.Fused, err
}

func (d *Documents) search(ctx context.Context, vector []float32, query string, k int, filter *search.Filter, maxLine int) (search.HybridSearchResult, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var result search.HybridSearchResult
	terms := strings.Fields(strings.ToLower(query))
	for path, f := range d.files {
		if filter != nil && ((filter.FilePath != "" && path != filter.FilePath) || (filter.SourceSHA != "" && filter.SourceSHA != f.sha) || (len(filter.AttachedFiles) > 0 && !slices.Contains(filter.AttachedFiles, path))) {
			continue
		}
		for _, c := range f.chunks {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if filter != nil && filter.Header != "" && c.Header != filter.Header {
				continue
			}
			item := search.SearchCandidate{FilePath: path, SourceSHA: f.sha, Text: c.Text, WindowText: c.WindowText, Header: c.Header, SectionPath: c.SectionPath, ChunkIndex: c.ChunkIndex, LineStart: c.LineStart}
			if maxLine > 0 {
				if c.ChunkIndex == 0 && c.LineStart <= maxLine {
					result.Fused = append(result.Fused, item)
				}
				continue
			}
			text := strings.ToLower(c.Header + " " + c.Text)
			var hits int
			for _, term := range terms {
				if strings.Contains(text, term) {
					hits++
				}
			}
			lexical := float32(hits) / float32(max(1, len(terms)))
			if hits > 0 {
				item.Score = lexical
				result.Lexical = append(result.Lexical, item)
			}
			if len(vector) > 0 {
				item.Score = cosine(vector, c.Vector)
				result.Dense = append(result.Dense, item)
				item.Score = 0.8*item.Score + 0.2*lexical
				result.Fused = append(result.Fused, item)
			}
		}
	}
	result.Dense = rank(result.Dense, k)
	result.Lexical = rank(result.Lexical, k)
	result.Fused = rank(result.Fused, k)
	return result, nil
}

func rank(items []search.SearchCandidate, k int) []search.SearchCandidate {
	slices.SortFunc(items, func(a, b search.SearchCandidate) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		if a.FilePath != b.FilePath {
			return strings.Compare(a.FilePath, b.FilePath)
		}
		if a.LineStart != b.LineStart {
			return a.LineStart - b.LineStart
		}
		return a.ChunkIndex - b.ChunkIndex
	})
	return items[:min(len(items), max(0, k))]
}

func (d *Documents) KeywordSearch(ctx context.Context, q string, k int, f *search.Filter) ([]search.SearchCandidate, error) {
	result, err := d.HybridSearch(ctx, nil, q, k, f)
	return result.Lexical, err
}

// DocumentPreview only exposes the active version in this guest workspace.
func (d *Documents) DocumentPreview(_ context.Context, path, sha string) (string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	f, ok := d.files[path]
	if !ok || f.sha != sha || len(f.chunks) == 0 {
		return "", nil
	}
	return f.chunks[0].Preview, nil
}
