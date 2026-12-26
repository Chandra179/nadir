package store

import (
	"context"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	qdrant "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	indexing "nadir/internal/core/documents/indexing"
	"nadir/internal/core/retrieval/search"
	"nadir/internal/providers/qdrant/shared"
)

// sparseVectorName is the named sparse vector next to the unnamed dense
// one. Qdrant's Idf modifier applies corpus-wide IDF server-side over the
// raw term counts, giving a real BM25-style ranked leg.
const sparseVectorName = "bm25"

func (s *dependencies) EnsureCollection(ctx context.Context, dimensions int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.dimensions = dimensions
	active, aliasFound, err := s.activeCollection(ctx, s.activeAlias)
	if err != nil {
		return fmt.Errorf("qdrant list aliases: %w", err)
	}
	if aliasFound {
		return s.validateCollection(ctx, active, dimensions)
	}

	info, err := s.collection.Get(ctx, &qdrant.GetCollectionInfoRequest{CollectionName: s.name})
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return fmt.Errorf("qdrant get collection: %w", err)
		}
		if err := s.createCollection(ctx, s.name, dimensions); err != nil {
			return err
		}
	} else if err := s.ensureCollectionInfo(ctx, s.name, info.GetResult(), dimensions); err != nil {
		return err
	}

	if err := s.switchActiveAlias(ctx, s.activeAlias, s.name, false); err != nil {
		// Another process may have initialized the alias concurrently. Re-read
		// it before reporting failure so startup remains idempotent.
		active, found, resolveErr := s.activeCollection(ctx, s.activeAlias)
		if resolveErr == nil && found {
			return s.validateCollection(ctx, active, dimensions)
		}
		return fmt.Errorf("qdrant create active alias: %w", err)
	}
	return nil
}

func (s *dependencies) validateCollection(ctx context.Context, name string, dimensions int) error {
	info, err := s.collection.Get(ctx, &qdrant.GetCollectionInfoRequest{CollectionName: name})
	if err != nil {
		return fmt.Errorf("qdrant get active collection %q: %w", name, err)
	}
	return s.ensureCollectionInfo(ctx, name, info.GetResult(), dimensions)
}

func (s *dependencies) ensureCollectionInfo(ctx context.Context, name string, info *qdrant.CollectionInfo, dimensions int) error {
	if err := qdrantutil.ValidateDenseCollection(name, info, dimensions); err != nil {
		return err
	}
	if !qdrantutil.HasSparseVector(info, sparseVectorName) {
		return fmt.Errorf("qdrant collection %q is missing sparse vector %q; reset/recreate it", name, sparseVectorName)
	}
	return s.ensureOpeningIndexes(ctx, name, info.GetPayloadSchema())
}

// createCollection creates the collection (dense + BM25 sparse vectors) and
// payload field indexes from scratch. Qdrant fixes a collection's named
// vectors at creation time, so a new named vector can only arrive via
// drop + recreate, never in place.
func (s *dependencies) createCollection(ctx context.Context, name string, dimensions int) error {
	idf := qdrant.Modifier_Idf
	_, err := s.collection.Create(ctx, &qdrant.CreateCollection{
		CollectionName:   name,
		HnswConfig:       s.hnswConfigDiff(),
		OptimizersConfig: s.optimizersConfigDiff(),
		VectorsConfig: &qdrant.VectorsConfig{
			Config: &qdrant.VectorsConfig_Params{
				Params: &qdrant.VectorParams{
					Size:     uint64(dimensions),
					Distance: qdrant.Distance_Cosine,
				},
			},
		},
		SparseVectorsConfig: qdrant.NewSparseVectorsConfig(map[string]*qdrant.SparseVectorParams{
			sparseVectorName: {Modifier: &idf},
		}),
	})
	if err != nil {
		return fmt.Errorf("qdrant create collection: %w", err)
	}

	ft := qdrant.FieldType_FieldTypeText
	_, err = s.points.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: name,
		FieldName:      "text",
		FieldType:      &ft,
		FieldIndexParams: qdrant.NewPayloadIndexParamsText(&qdrant.TextIndexParams{
			Tokenizer: qdrant.TokenizerType_Word,
			Lowercase: new(true),
		}),
	})
	if err != nil {
		return fmt.Errorf("qdrant create text index: %w", err)
	}
	for _, field := range []string{"file_path", "header", "source_sha"} {
		fk := qdrant.FieldType_FieldTypeKeyword
		_, err = s.points.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
			CollectionName: name,
			FieldName:      field,
			FieldType:      &fk,
		})
		if err != nil {
			return fmt.Errorf("qdrant create %s index: %w", field, err)
		}
	}
	boolType := qdrant.FieldType_FieldTypeBool
	_, err = s.points.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName:   name,
		FieldName:        "active",
		FieldType:        &boolType,
		FieldIndexParams: qdrant.NewPayloadIndexParamsBool(&qdrant.BoolIndexParams{}),
	})
	if err != nil {
		return fmt.Errorf("qdrant create active index: %w", err)
	}
	return s.ensureOpeningIndexes(ctx, name, nil)
}

// Qdrant strict mode requires indexes for both opening filters. Upgrade
// existing collections in place, without rewriting vectors or payloads.
func (s *dependencies) ensureOpeningIndexes(ctx context.Context, name string, schema map[string]*qdrant.PayloadSchemaInfo) error {
	for _, field := range []string{"line_start", "chunk_index"} {
		if indexed := schema[field]; indexed != nil {
			if indexed.GetDataType() != qdrant.PayloadSchemaType_Integer {
				return fmt.Errorf("qdrant collection %q: expected integer index for %s", name, field)
			}
			continue
		}
		_, err := s.points.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
			CollectionName: name, FieldName: field, FieldType: new(qdrant.FieldType_FieldTypeInteger), Wait: new(true),
		})
		if err != nil {
			return fmt.Errorf("qdrant create %s index: %w", field, err)
		}
	}
	return nil
}

// hnswConfigDiff returns the configured HNSW build parameters, or nil when none
// are set so Qdrant keeps its server defaults.
func (s *dependencies) hnswConfigDiff() *qdrant.HnswConfigDiff {
	var diff qdrant.HnswConfigDiff
	set := false
	for _, f := range []struct {
		dst **uint64
		v   int
	}{
		{&diff.M, s.hnsw.M},
		{&diff.EfConstruct, s.hnsw.EfConstruct},
		{&diff.FullScanThreshold, s.hnsw.FullScanThreshold},
	} {
		if f.v > 0 {
			v := uint64(f.v)
			*f.dst = &v
			set = true
		}
	}
	if !set {
		return nil
	}
	return &diff
}

func (s *dependencies) optimizersConfigDiff() *qdrant.OptimizersConfigDiff {
	if s.hnsw.IndexingThreshold <= 0 {
		return nil
	}
	threshold := uint64(s.hnsw.IndexingThreshold)
	return &qdrant.OptimizersConfigDiff{IndexingThreshold: &threshold}
}

// denseSearchParams sets hnsw_ef on a dense leg. Qdrant ignores top-level
// params when a query has prefetch, so it must sit on each prefetch leg.
func (s *dependencies) denseSearchParams() *qdrant.SearchParams {
	if s.hnsw.Ef <= 0 {
		return nil
	}
	ef := uint64(s.hnsw.Ef)
	return &qdrant.SearchParams{HnswEf: &ef}
}

func (s *dependencies) upsert(ctx context.Context, chunks []indexing.IndexedChunk, active bool) error {
	points := make([]*qdrant.PointStruct, len(chunks))
	for i, c := range chunks {
		id := pointID(c)
		sparseSrc := c.SparseText
		if sparseSrc == "" {
			sparseSrc = contextualSparseText(c.FilePath, c.Header, c.Text)
		}
		sparseIdx, sparseVal := vectorizeSparse(sparseSrc)
		ingestedAt := c.IngestedAt
		if ingestedAt == "" {
			ingestedAt = time.Now().UTC().Format(time.RFC3339)
		}
		payload := map[string]*qdrant.Value{
			"file_path":    qdrantutil.StringValue(c.FilePath),
			"header":       qdrantutil.StringValue(c.Header),
			"section_path": qdrantutil.StringValue(c.SectionPath),
			"line_start":   qdrantutil.IntValue(int64(c.LineStart)),
			"chunk_index":  qdrantutil.IntValue(int64(c.ChunkIndex)),
			"text":         qdrantutil.StringValue(c.Text),
			"window_text":  qdrantutil.StringValue(c.WindowText),
			"source_sha":   qdrantutil.StringValue(c.SourceSHA),
			"ingested_at":  qdrantutil.StringValue(ingestedAt),
			"active":       qdrantutil.BoolValue(active),
		}
		if c.Preview != "" {
			payload["preview"] = qdrantutil.StringValue(c.Preview)
		}
		points[i] = &qdrant.PointStruct{
			Id: qdrant.NewIDUUID(id),
			Vectors: qdrant.NewVectorsMap(map[string]*qdrant.Vector{
				"":               qdrant.NewVectorDense(c.Vector),
				sparseVectorName: qdrant.NewVectorSparse(sparseIdx, sparseVal),
			}),
			Payload: payload,
		}
	}
	_, err := s.points.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: s.activeAlias,
		Wait:           new(true),
		Points:         points,
	})
	return err
}

// ReplaceDocument performs a failure-safe, versioned replacement. New points
// are invisible while staged; only after every point is written do we make the
// new version active. Older versions are then hidden before cleanup, so a
// cleanup failure after deactivation cannot expose stale search results.
func (s *dependencies) ReplaceDocument(ctx context.Context, filePath, sourceSHA string, chunks []indexing.IndexedChunk) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	// Serialize the published-version check with staging. Concurrent callers
	// must not both observe an unpublished version and subsequently restage
	// deterministic IDs after the other caller has activated them.
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()

	if strings.TrimSpace(filePath) == "" {
		return fmt.Errorf("document file path is required")
	}
	if strings.TrimSpace(sourceSHA) == "" {
		return fmt.Errorf("document source SHA is required")
	}
	for _, c := range chunks {
		if c.FilePath != filePath {
			return fmt.Errorf("document chunk path %q does not match %q", c.FilePath, filePath)
		}
		if c.SourceSHA != sourceSHA {
			return fmt.Errorf("document chunk source SHA %q does not match %q", c.SourceSHA, sourceSHA)
		}
	}

	// An activated version is complete and immutable. A retry after cleanup
	// failure must not overwrite its deterministic point IDs with inactive
	// staging payloads, which would hide the only remaining visible version.
	visible, err := s.points.Count(ctx, &qdrant.CountPoints{
		CollectionName: s.activeAlias,
		Exact:          new(true),
		Filter:         toQdrantFilter(documentVersionFilter(filePath, sourceSHA).Must),
	})
	if err != nil {
		return fmt.Errorf("check published document version: %w", err)
	}
	published := visible.GetResult().GetCount() > 0
	if published && visible.GetResult().GetCount() != uint64(len(chunks)) {
		return fmt.Errorf("published document version contains %d chunks, expected %d; reset and reindex to change an existing version", visible.GetResult().GetCount(), len(chunks))
	}
	if !published && len(chunks) > 0 {
		if err := s.upsert(ctx, chunks, false); err != nil {
			return fmt.Errorf("stage document version: %w", err)
		}
	}

	wait := true
	if !published && len(chunks) > 0 {
		if _, err := s.points.SetPayload(ctx, &qdrant.SetPayloadPoints{
			CollectionName: s.activeAlias,
			Wait:           &wait,
			Payload:        map[string]*qdrant.Value{"active": qdrantutil.BoolValue(true)},
			PointsSelector: qdrant.NewPointsSelectorFilter(documentVersionFilter(filePath, sourceSHA)),
		}); err != nil {
			return fmt.Errorf("activate document version: %w", err)
		}
		published = true
	}

	retired := staleDocumentFilter(filePath, sourceSHA)
	if len(chunks) == 0 {
		// Empty source content publishes absence. Do not activate abandoned
		// staging points for this SHA, and retire every version of the path.
		retired = documentPathFilter(filePath)
	}
	if _, err := s.points.SetPayload(ctx, &qdrant.SetPayloadPoints{
		CollectionName: s.activeAlias,
		Wait:           &wait,
		Payload:        map[string]*qdrant.Value{"active": qdrantutil.BoolValue(false)},
		PointsSelector: qdrant.NewPointsSelectorFilter(retired),
	}); err != nil {
		mutationErr := fmt.Errorf("deactivate previous document versions: %w", err)
		if published {
			return &indexing.PublicationError{Err: mutationErr}
		}
		return mutationErr
	}

	if _, err := s.points.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.activeAlias,
		Wait:           &wait,
		Points:         qdrant.NewPointsSelectorFilter(retired),
	}); err != nil {
		return &indexing.PublicationError{Err: fmt.Errorf("delete previous document versions: %w", err)}
	}
	return nil
}

// DeleteDocument removes every stored version for one source identity. A
// mirror sweep uses this operation only for paths that are inside its
// configured roots and absent from a successful discovery pass.
func (s *dependencies) DeleteDocument(ctx context.Context, filePath string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()

	if strings.TrimSpace(filePath) == "" {
		return fmt.Errorf("document file path is required")
	}
	wait := true
	if _, err := s.points.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.activeAlias,
		Wait:           &wait,
		Points:         qdrant.NewPointsSelectorFilter(documentPathFilter(filePath)),
	}); err != nil {
		return fmt.Errorf("delete document %q: %w", filePath, err)
	}
	return nil
}

// DeleteAll provisions a fresh collection generation (dense + bm25 sparse
// vectors, payload indexes) and publishes it through the stable active alias.
// The previous generation is retired only after publication, so a failed
// provision or alias switch leaves the old corpus addressable.
func (s *dependencies) DeleteAll(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.dimensions <= 0 {
		return fmt.Errorf("document collection dimensions are not initialized")
	}
	return resetCollection(ctx, s.name, s.activeAlias, resetCollectionOps{
		active:      s.activeCollection,
		create:      func(ctx context.Context, name string) error { return s.createCollection(ctx, name, s.dimensions) },
		switchAlias: s.switchActiveAlias,
		list:        s.listCollections,
		delete:      s.deleteCollection,
	})
}

func buildFilterConditions(f *search.Filter) []*qdrant.Condition {
	if f == nil {
		return nil
	}
	var conds []*qdrant.Condition
	if len(f.AttachedFiles) > 0 {
		conds = append(conds, qdrant.NewMatchKeywords("file_path", f.AttachedFiles...))
	}
	if f.FilePath != "" {
		conds = append(conds, &qdrant.Condition{
			ConditionOneOf: &qdrant.Condition_Field{
				Field: &qdrant.FieldCondition{
					Key:   "file_path",
					Match: &qdrant.Match{MatchValue: &qdrant.Match_Keyword{Keyword: f.FilePath}},
				},
			},
		})
	}
	if f.Header != "" {
		conds = append(conds, &qdrant.Condition{
			ConditionOneOf: &qdrant.Condition_Field{
				Field: &qdrant.FieldCondition{
					Key:   "header",
					Match: &qdrant.Match{MatchValue: &qdrant.Match_Keyword{Keyword: f.Header}},
				},
			},
		})
	}
	if f.SourceSHA != "" {
		conds = append(conds, &qdrant.Condition{
			ConditionOneOf: &qdrant.Condition_Field{
				Field: &qdrant.FieldCondition{
					Key:   "source_sha",
					Match: &qdrant.Match{MatchValue: &qdrant.Match_Keyword{Keyword: f.SourceSHA}},
				},
			},
		})
	}
	return conds
}

func toQdrantFilter(conds []*qdrant.Condition) *qdrant.Filter {
	return &qdrant.Filter{
		Must:    conds,
		MustNot: []*qdrant.Condition{qdrant.NewMatchBool("active", false)},
	}
}

// HybridSearch runs dense and BM25-style sparse legs plus their Qdrant-native
// RRF fusion in one batch request. Returning the component rankings lets the
// Retrieval use case skip the cross-encoder for high-confidence queries while
// preserving Qdrant's fusion implementation and score ordering.
func (s *dependencies) HybridSearch(ctx context.Context, vector []float32, query string, topK int, filter *search.Filter) (search.HybridSearchResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.adaptiveSignals {
		return s.hybridSearchFused(ctx, vector, query, topK, filter)
	}

	fetchN := uint64(topK * s.prefetchMul)
	limit := uint64(topK)
	qf := toQdrantFilter(buildFilterConditions(filter))
	sparseIdx, sparseVal := vectorizeSparseQuery(query)

	denseQuery := &qdrant.QueryPoints{
		CollectionName: s.activeAlias,
		Query:          qdrant.NewQueryDense(vector),
		Filter:         qf,
		Params:         s.denseSearchParams(),
		Limit:          &fetchN,
		WithPayload:    qdrant.NewWithPayloadExclude("preview"),
	}
	queries := []*qdrant.QueryPoints{denseQuery}
	if len(sparseIdx) > 0 {
		sparseName := sparseVectorName
		queries = append(queries, &qdrant.QueryPoints{
			CollectionName: s.activeAlias,
			Query:          qdrant.NewQuerySparse(sparseIdx, sparseVal),
			Using:          &sparseName,
			Filter:         qf,
			Limit:          &fetchN,
			WithPayload:    qdrant.NewWithPayloadExclude("preview"),
		})
	}

	prefetch := []*qdrant.PrefetchQuery{
		{Query: qdrant.NewQueryDense(vector), Filter: qf, Params: s.denseSearchParams(), Limit: &fetchN},
	}
	if len(sparseIdx) > 0 {
		sparseName := sparseVectorName
		prefetch = append(prefetch, &qdrant.PrefetchQuery{
			Query:  qdrant.NewQuerySparse(sparseIdx, sparseVal),
			Using:  &sparseName,
			Filter: qf,
			Limit:  &fetchN,
		})
	}
	queries = append(queries, &qdrant.QueryPoints{
		CollectionName: s.activeAlias,
		Prefetch:       prefetch,
		Query:          qdrant.NewQueryFusion(qdrant.Fusion_RRF),
		Filter:         qf,
		Limit:          &limit,
		WithPayload:    qdrant.NewWithPayloadExclude("preview"),
	})
	response, err := s.points.QueryBatch(ctx, &qdrant.QueryBatchPoints{
		CollectionName: s.activeAlias,
		QueryPoints:    queries,
	})
	if err != nil {
		return search.HybridSearchResult{}, fmt.Errorf("hybrid search: %w", err)
	}
	responses := response.GetResult()
	if len(responses) != len(queries) {
		return search.HybridSearchResult{}, fmt.Errorf("hybrid search: got %d batch responses, want %d", len(responses), len(queries))
	}

	result := search.HybridSearchResult{
		Dense: scoredCandidates(responses[0].GetResult()),
		Fused: scoredCandidates(responses[len(responses)-1].GetResult()),
	}
	if len(sparseIdx) > 0 {
		result.Lexical = scoredCandidates(responses[1].GetResult())
	}
	return result, nil
}

// hybridSearchFused preserves the normal one-query Qdrant path when adaptive
// reranking is disabled. Component rankings are only requested when the
// caller explicitly opts into confidence-gated decisions.
func (s *dependencies) hybridSearchFused(ctx context.Context, vector []float32, query string, topK int, filter *search.Filter) (search.HybridSearchResult, error) {
	fetchN := uint64(topK * s.prefetchMul)
	limit := uint64(topK)
	qf := toQdrantFilter(buildFilterConditions(filter))
	sparseIdx, sparseVal := vectorizeSparseQuery(query)
	prefetch := []*qdrant.PrefetchQuery{
		{Query: qdrant.NewQueryDense(vector), Filter: qf, Params: s.denseSearchParams(), Limit: &fetchN},
	}
	if len(sparseIdx) > 0 {
		sparseName := sparseVectorName
		prefetch = append(prefetch, &qdrant.PrefetchQuery{
			Query:  qdrant.NewQuerySparse(sparseIdx, sparseVal),
			Using:  &sparseName,
			Filter: qf,
			Limit:  &fetchN,
		})
	}
	resp, err := s.points.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.activeAlias,
		Prefetch:       prefetch,
		Query:          qdrant.NewQueryFusion(qdrant.Fusion_RRF),
		Filter:         qf,
		Limit:          &limit,
		WithPayload:    qdrant.NewWithPayloadExclude("preview"),
	})
	if err != nil {
		return search.HybridSearchResult{}, fmt.Errorf("hybrid search: %w", err)
	}
	return search.HybridSearchResult{Fused: scoredCandidates(resp.GetResult())}, nil
}

func scoredCandidates(points []*qdrant.ScoredPoint) []search.SearchCandidate {
	results := make([]search.SearchCandidate, len(points))
	for i, point := range points {
		results[i] = chunkFromPayload(point.Payload)
		results[i].Score = point.Score
	}
	return results
}

// KeywordSearch ranks a keyword-only query with the BM25 sparse leg. The
// previous Scroll implementation carried no relevance ordering, so matching
// chunks arrived in arbitrary storage order.
func (s *dependencies) KeywordSearch(ctx context.Context, keyword string, topK int, filter *search.Filter) ([]search.SearchCandidate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sparseIdx, sparseVal := vectorizeSparse(keyword)
	if len(sparseIdx) == 0 {
		return nil, nil
	}
	sparseName := sparseVectorName
	limit := uint64(topK)
	resp, err := s.points.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.activeAlias,
		Query:          qdrant.NewQuerySparse(sparseIdx, sparseVal),
		Using:          &sparseName,
		Filter:         toQdrantFilter(buildFilterConditions(filter)),
		Limit:          &limit,
		WithPayload:    qdrant.NewWithPayloadExclude("preview"),
	})
	if err != nil {
		return nil, fmt.Errorf("keyword search: %w", err)
	}
	return scoredCandidates(resp.GetResult()), nil
}

func (s *dependencies) GetAllFileSHAs(ctx context.Context) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getAllFileSHAs(ctx)
}

func (s *dependencies) getAllFileSHAs(ctx context.Context) (map[string]string, error) {
	shas := make(map[string]string)
	var offset *qdrant.PointId
	pageSize := uint32(1000)
	for {
		resp, err := s.points.Scroll(ctx, &qdrant.ScrollPoints{
			CollectionName: s.activeAlias,
			Filter:         toQdrantFilter(nil),
			Limit:          &pageSize,
			Offset:         offset,
			WithPayload:    qdrant.NewWithPayloadInclude("file_path", "source_sha"),
			WithVectors:    qdrant.NewWithVectors(false),
		})
		if err != nil {
			return nil, fmt.Errorf("scroll all file shas: %w", err)
		}
		for _, pt := range resp.Result {
			fp := qdrantutil.StringFromPayload(pt.Payload, "file_path")
			if fp != "" {
				shas[fp] = qdrantutil.StringFromPayload(pt.Payload, "source_sha")
			}
		}
		if resp.NextPageOffset == nil {
			break
		}
		offset = resp.NextPageOffset
	}
	return shas, nil
}

var chunkIDNamespace = uuid.MustParse("a3b4c5d6-e7f8-4a5b-9c0d-1e2f3a4b5c6d")

// pointID derives a stable UUID for a chunk from its document-version
// identity fields.
func pointID(c indexing.IndexedChunk) string {
	key := c.FilePath + ":" + c.SourceSHA + ":" + strconv.Itoa(c.LineStart) + ":" + strconv.Itoa(c.ChunkIndex)
	return uuid.NewSHA1(chunkIDNamespace, []byte(key)).String()
}

func documentVersionFilter(filePath, sourceSHA string) *qdrant.Filter {
	return &qdrant.Filter{Must: []*qdrant.Condition{
		matchKeywordCondition("file_path", filePath),
		matchKeywordCondition("source_sha", sourceSHA),
	}}
}

func staleDocumentFilter(filePath, sourceSHA string) *qdrant.Filter {
	return &qdrant.Filter{
		Must:    []*qdrant.Condition{matchKeywordCondition("file_path", filePath)},
		MustNot: []*qdrant.Condition{matchKeywordCondition("source_sha", sourceSHA)},
	}
}

func documentPathFilter(filePath string) *qdrant.Filter {
	return &qdrant.Filter{Must: []*qdrant.Condition{matchKeywordCondition("file_path", filePath)}}
}

func matchKeywordCondition(key, value string) *qdrant.Condition {
	return &qdrant.Condition{
		ConditionOneOf: &qdrant.Condition_Field{
			Field: &qdrant.FieldCondition{
				Key:   key,
				Match: &qdrant.Match{MatchValue: &qdrant.Match_Keyword{Keyword: value}},
			},
		},
	}
}

// contextualSparseText mirrors the chunker's ContextualText format so the
// BM25 leg indexes the same context the dense leg embeds.
func contextualSparseText(filePath, header, text string) string {
	var sb strings.Builder
	sb.WriteString(filePath)
	if header != "" {
		sb.WriteString(" > ")
		sb.WriteString(header)
	}
	sb.WriteString("\n")
	sb.WriteString(text)
	return sb.String()
}

func chunkFromPayload(p map[string]*qdrant.Value) search.SearchCandidate {
	return search.SearchCandidate{
		Text:        qdrantutil.StringFromPayload(p, "text"),
		WindowText:  qdrantutil.StringFromPayload(p, "window_text"),
		FilePath:    qdrantutil.StringFromPayload(p, "file_path"),
		Header:      qdrantutil.StringFromPayload(p, "header"),
		SectionPath: qdrantutil.StringFromPayload(p, "section_path"),
		LineStart:   int(qdrantutil.IntFromPayload(p, "line_start")),
		ChunkIndex:  int(qdrantutil.IntFromPayload(p, "chunk_index")),
		SourceSHA:   qdrantutil.StringFromPayload(p, "source_sha"),
	}
}

// vectorizeSparse builds a term-frequency sparse vector for the BM25 leg.
// Terms are hashed into a fixed index space (no persisted vocabulary), so
// ingest and query-time encodings match; IDF is applied server-side by
// Qdrant's Idf modifier.
func vectorizeSparse(text string) (indices []uint32, values []float32) {
	return vectorizeSparseTokens(tokenize(text))
}

// Natural questions need their topic words in the lexical leg. Common English
// function words otherwise give unrelated passages an RRF rank contribution.
// Document vectors and explicit keyword lookups retain every indexed term.
func vectorizeSparseQuery(query string) (indices []uint32, values []float32) {
	var terms []string
	for _, term := range tokenize(query) {
		switch term {
		case "a", "an", "the", "i", "it", "its", "we", "our", "my", "me", "you", "your",
			"what", "which", "how", "why", "do", "does", "did", "is", "are", "was", "were",
			"can", "could", "should", "would", "to", "of", "for", "from", "at", "on", "in", "and", "or", "with", "while", "when":
			continue
		}
		terms = append(terms, term)
	}
	return vectorizeSparseTokens(terms)
}

func vectorizeSparseTokens(terms []string) (indices []uint32, values []float32) {
	counts := make(map[uint32]float32)
	for _, tok := range terms {
		h := fnv.New32a()
		h.Write([]byte(tok))
		counts[h.Sum32()]++
	}

	indices = make([]uint32, 0, len(counts))
	values = make([]float32, 0, len(counts))
	for idx, c := range counts {
		indices = append(indices, idx)
		values = append(values, c)
	}
	return indices, values
}

func tokenize(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// HasDocuments checks this workspace's active index without collecting file hashes.
func (s *dependencies) HasDocuments(ctx context.Context) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	limit := uint32(1)
	resp, err := s.points.Scroll(ctx, &qdrant.ScrollPoints{CollectionName: s.activeAlias, Filter: toQdrantFilter(nil), Limit: &limit, WithPayload: qdrant.NewWithPayload(false), WithVectors: qdrant.NewWithVectors(false)})
	if err != nil {
		return false, err
	}
	return len(resp.Result) > 0, nil
}

// DocumentOpenings retrieves section starts independently of vector similarity.
func (s *dependencies) DocumentOpenings(ctx context.Context, filter *search.Filter, maxLine, limit int) ([]search.SearchCandidate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	end := float64(maxLine)
	n := uint32(limit)
	conds := append(buildFilterConditions(filter), qdrant.NewRange("line_start", &qdrant.Range{Lte: &end}), qdrant.NewMatchInt("chunk_index", 0))
	resp, err := s.points.Scroll(ctx, &qdrant.ScrollPoints{
		CollectionName: s.activeAlias, Filter: toQdrantFilter(conds), Limit: &n,
		WithPayload: qdrant.NewWithPayloadExclude("preview"), WithVectors: qdrant.NewWithVectors(false),
	})
	if err != nil {
		return nil, err
	}
	chunks := make([]search.SearchCandidate, 0, len(resp.Result))
	for _, point := range resp.Result {
		chunks = append(chunks, chunkFromPayload(point.Payload))
	}
	return chunks, nil
}

// DocumentPreview reads just the Markdown field of the requested active version.
// The SHA is the original file's hash, including when a PDF was converted.
// Legacy points lack this field and clients can still show their cited excerpt.
func (s *dependencies) DocumentPreview(ctx context.Context, path, sha string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	// Only the first indexed chunk holds the preview. ChunkIndex restarts
	// in each section, so order the section starts by their source line.
	conditions := append(documentVersionFilter(path, sha).Must, qdrant.NewMatchInt("chunk_index", 0))
	req := &qdrant.ScrollPoints{
		CollectionName: s.activeAlias,
		Filter:         toQdrantFilter(conditions),
		OrderBy:        &qdrant.OrderBy{Key: "line_start", Direction: new(qdrant.Direction_Asc)},
		Limit:          new(uint32(1)),
		WithPayload:    qdrant.NewWithPayloadInclude("preview"),
		WithVectors:    qdrant.NewWithVectors(false),
	}
	// Allow the default 16 MiB converted document plus response framing.
	resp, err := s.points.Scroll(ctx, req, grpc.MaxCallRecvMsgSize(17<<20))
	if err != nil {
		return "", err
	}
	if len(resp.Result) == 0 {
		return "", nil
	}
	return qdrantutil.StringFromPayload(resp.Result[0].Payload, "preview"), nil
}
