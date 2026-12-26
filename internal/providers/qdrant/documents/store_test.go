package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"nadir/internal/core/documents/indexing"
	"nadir/internal/core/retrieval/search"
	"nadir/internal/providers/qdrant/shared"

	qdrant "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
)

func TestNewDependenciesRequiresSharedClients(t *testing.T) {
	if _, err := NewDependencies(DependenciesConfig{}); err == nil {
		t.Fatal("NewDependencies accepted an empty Qdrant client set")
	}
}

func TestTokenizeAndVectorizeSparseAreStableByTermFrequency(t *testing.T) {
	if got := tokenize("Power-rule, POWER rule! x²"); len(got) != 5 {
		t.Fatalf("tokenize() = %#v, want punctuation-free lowercase terms", got)
	}
	indices, values := vectorizeSparse("Power power rule")
	if len(indices) != 2 || len(values) != 2 {
		t.Fatalf("vectorizeSparse() = %v/%v, want two unique terms", indices, values)
	}
	freq := make(map[uint32]float32, len(indices))
	for i, index := range indices {
		freq[index] = values[i]
	}
	for _, term := range []struct {
		text string
		want float32
	}{
		{text: "power", want: 2},
		{text: "rule", want: 1},
	} {
		indices, _ := vectorizeSparse(term.text)
		if len(indices) != 1 || freq[indices[0]] != term.want {
			t.Fatalf("term %q frequency = %v, want %v", term.text, freq[indices[0]], term.want)
		}
	}
}

func TestNaturalQuestionSparseLegPreservesTopicNegationAndNumbers(t *testing.T) {
	indices, values := vectorizeSparseQuery("Why does our HTTP response not use 404 for an empty search?")
	wantIndices, wantValues := vectorizeSparse("HTTP response not use 404 empty search")
	frequencies := func(indices []uint32, values []float32) map[uint32]float32 {
		out := make(map[uint32]float32)
		for i, index := range indices {
			out[index] = values[i]
		}
		return out
	}
	if !reflect.DeepEqual(frequencies(indices, values), frequencies(wantIndices, wantValues)) {
		t.Fatalf("question filler diluted the topic or discarded negation: %v/%v", indices, values)
	}
	if indices, _ := vectorizeSparseQuery("what is it"); len(indices) != 0 {
		t.Fatalf("filler-only question should use the dense leg: %v", indices)
	}
	if indices, _ := vectorizeSparse("is"); len(indices) != 1 {
		t.Fatal("document and literal keyword encoding lost a searchable word")
	}
}

func TestStorePayloadAndPointIdentity(t *testing.T) {
	chunk := indexing.IndexedChunk{Text: "text", WindowText: "window", FilePath: "doc.md", Header: "Intro", SectionPath: "Document > Intro", LineStart: 4, ChunkIndex: 2, SourceSHA: "sha", IngestedAt: "time"}
	payload := map[string]*qdrant.Value{
		"text":         qdrantutil.StringValue(chunk.Text),
		"window_text":  qdrantutil.StringValue(chunk.WindowText),
		"file_path":    qdrantutil.StringValue(chunk.FilePath),
		"header":       qdrantutil.StringValue(chunk.Header),
		"section_path": qdrantutil.StringValue(chunk.SectionPath),
		"line_start":   qdrantutil.IntValue(int64(chunk.LineStart)),
		"chunk_index":  qdrantutil.IntValue(int64(chunk.ChunkIndex)),
		"source_sha":   qdrantutil.StringValue(chunk.SourceSHA),
		"ingested_at":  qdrantutil.StringValue(chunk.IngestedAt),
	}
	got := chunkFromPayload(payload)
	want := search.SearchCandidate{Text: chunk.Text, WindowText: chunk.WindowText, FilePath: chunk.FilePath, Header: chunk.Header, SectionPath: chunk.SectionPath, LineStart: chunk.LineStart, ChunkIndex: chunk.ChunkIndex, SourceSHA: chunk.SourceSHA}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chunkFromPayload() = %+v, want %+v", got, chunk)
	}
	firstID := pointID(chunk)
	if firstID != pointID(chunk) {
		t.Fatal("pointID is not deterministic")
	}
	otherVersion := chunk
	otherVersion.SourceSHA = "another-sha"
	if pointID(chunk) == pointID(otherVersion) {
		t.Fatal("different document versions must have distinct point IDs")
	}
}

func TestBuildFilterConditions(t *testing.T) {
	conds := buildFilterConditions(&search.Filter{FilePath: "doc.md", Header: "Intro", SourceSHA: "sha"})
	if len(conds) != 3 {
		t.Fatalf("buildFilterConditions() returned %d conditions, want 3", len(conds))
	}
	if toQdrantFilter(nil) == nil || toQdrantFilter(conds) == nil {
		t.Fatal("toQdrantFilter() must always exclude inactive points")
	}
	if len(toQdrantFilter(nil).MustNot) != 1 {
		t.Fatal("toQdrantFilter() is missing the inactive-point guard")
	}
}

func TestReplaceDocumentValidatesVersionIdentity(t *testing.T) {
	s := &dependencies{}
	tests := []struct {
		name  string
		path  string
		sha   string
		chunk indexing.IndexedChunk
		want  string
	}{
		{name: "missing path", sha: "sha", want: "file path is required"},
		{name: "missing sha", path: "doc.md", want: "source SHA is required"},
		{name: "chunk path mismatch", path: "doc.md", sha: "sha", chunk: indexing.IndexedChunk{FilePath: "other.md", SourceSHA: "sha"}, want: "does not match \"doc.md\""},
		{name: "chunk sha mismatch", path: "doc.md", sha: "sha", chunk: indexing.IndexedChunk{FilePath: "doc.md", SourceSHA: "other"}, want: "does not match \"sha\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.ReplaceDocument(context.Background(), tt.path, tt.sha, []indexing.IndexedChunk{tt.chunk})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ReplaceDocument() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

type failingReplacementPoints struct {
	qdrant.PointsClient
	upsertErr error
	setErr    error
	setCalls  int
}

func (p *failingReplacementPoints) Count(context.Context, *qdrant.CountPoints, ...grpc.CallOption) (*qdrant.CountResponse, error) {
	return &qdrant.CountResponse{Result: &qdrant.CountResult{}}, nil
}

func (p *failingReplacementPoints) Upsert(_ context.Context, _ *qdrant.UpsertPoints, _ ...grpc.CallOption) (*qdrant.PointsOperationResponse, error) {
	return &qdrant.PointsOperationResponse{}, p.upsertErr
}

func (p *failingReplacementPoints) SetPayload(_ context.Context, _ *qdrant.SetPayloadPoints, _ ...grpc.CallOption) (*qdrant.PointsOperationResponse, error) {
	p.setCalls++
	return &qdrant.PointsOperationResponse{}, p.setErr
}

func TestFailedReplacementDoesNotDeactivatePreviousVersion(t *testing.T) {
	chunk := indexing.IndexedChunk{FilePath: "doc.md", SourceSHA: "next", Text: "new", Vector: []float32{1, 0}}
	for _, tt := range []struct {
		name              string
		upsertErr, setErr error
		wantSetCalls      int
	}{
		{name: "stage fails", upsertErr: errors.New("offline"), wantSetCalls: 0},
		{name: "activate fails", setErr: errors.New("offline"), wantSetCalls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			points := &failingReplacementPoints{upsertErr: tt.upsertErr, setErr: tt.setErr}
			store := &dependencies{points: points, activeAlias: "docs__active"}
			if err := store.ReplaceDocument(context.Background(), "doc.md", "next", []indexing.IndexedChunk{chunk}); err == nil {
				t.Fatal("replacement succeeded")
			}
			if points.setCalls != tt.wantSetCalls {
				t.Fatalf("SetPayload calls = %d, want %d", points.setCalls, tt.wantSetCalls)
			}
		})
	}
}

type keywordSearchPoints struct {
	qdrant.PointsClient
	request  *qdrant.QueryPoints
	response []*qdrant.ScoredPoint
}

func (p *keywordSearchPoints) Query(_ context.Context, request *qdrant.QueryPoints, _ ...grpc.CallOption) (*qdrant.QueryResponse, error) {
	p.request = request
	return &qdrant.QueryResponse{Result: p.response}, nil
}

func keywordScoredPoint(score float32, text string) *qdrant.ScoredPoint {
	return &qdrant.ScoredPoint{
		Score: score,
		Payload: map[string]*qdrant.Value{
			"text":        qdrantutil.StringValue(text),
			"file_path":   qdrantutil.StringValue("doc.md"),
			"line_start":  qdrantutil.IntValue(3),
			"chunk_index": qdrantutil.IntValue(1),
		},
	}
}

func TestKeywordSearchRanksWithTheSparseLeg(t *testing.T) {
	points := &keywordSearchPoints{response: []*qdrant.ScoredPoint{
		keywordScoredPoint(0.031, "best match"),
		keywordScoredPoint(0.012, "weaker match"),
	}}
	store := &dependencies{points: points, activeAlias: "docs__active"}
	results, err := store.KeywordSearch(context.Background(), "secant derivative", 5, &search.Filter{FilePath: "doc.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Text != "best match" || results[1].Score != 0.012 {
		t.Fatalf("keyword results lost BM25 ordering or scores: %+v", results)
	}
	request := points.request
	if request.Using == nil || *request.Using != "bm25" {
		t.Fatalf("keyword search did not query the bm25 sparse leg: %+v", request)
	}
	if len(request.Filter.GetMustNot()) != 1 || request.Filter.MustNot[0].GetField().GetKey() != "active" {
		t.Fatalf("keyword search dropped the visibility filter: %+v", request.Filter)
	}
	if request.Filter.Must[0].GetField().GetKey() != "file_path" {
		t.Fatalf("keyword search dropped the caller filter: %+v", request.Filter)
	}
	sparse := request.GetQuery().GetNearest().GetSparse()
	if sparse == nil || len(sparse.GetIndices()) == 0 {
		t.Fatalf("keyword query carried no sparse vector: %+v", request.GetQuery())
	}
	if request.GetLimit() != 5 {
		t.Fatalf("keyword limit = %d, want 5", request.GetLimit())
	}
}

func TestKeywordSearchRejectsEmptyKeywordWithoutRoundTrip(t *testing.T) {
	points := &keywordSearchPoints{}
	store := &dependencies{points: points, activeAlias: "docs__active"}
	results, err := store.KeywordSearch(context.Background(), "  !? ", 5, nil)
	if err != nil || results != nil || points.request != nil {
		t.Fatalf("blank keyword searched: results=%v err=%v request=%+v", results, err, points.request)
	}
}

type availabilityPoints struct {
	qdrant.PointsClient
	request *qdrant.ScrollPoints
}

func (p *availabilityPoints) Scroll(_ context.Context, req *qdrant.ScrollPoints, _ ...grpc.CallOption) (*qdrant.ScrollResponse, error) {
	p.request = req
	return &qdrant.ScrollResponse{Result: []*qdrant.RetrievedPoint{{}}}, nil
}
func TestWorkspaceAvailability(t *testing.T) {
	p := &availabilityPoints{}
	s := &dependencies{points: p, activeAlias: "workspace_A"}
	has, err := s.HasDocuments(t.Context())
	if err != nil || !has || p.request.CollectionName != "workspace_A" || p.request.GetLimit() != 1 || len(p.request.Filter.MustNot) != 1 || p.request.WithVectors.GetEnable() || p.request.WithPayload.GetEnable() {
		t.Fatalf("%v %+v", err, p.request)
	}
	conds := buildFilterConditions(&search.Filter{FilePath: "policy.md", AttachedFiles: []string{"policy.md", "other.md"}})
	if len(conds) != 2 || len(conds[0].GetField().GetMatch().GetKeywords().GetStrings()) != 2 {
		t.Fatalf("attachment filter lost %+v", conds)
	}
}

func TestDocumentOpeningsStayScoped(t *testing.T) {
	p := &availabilityPoints{}
	s := &dependencies{points: p, activeAlias: "example"}
	_, err := s.DocumentOpenings(t.Context(), &search.Filter{AttachedFiles: []string{"a.pdf"}, SourceSHA: "sha"}, 48, 12)
	if err != nil {
		t.Fatal(err)
	}
	req := p.request
	must := req.Filter.Must
	if req.CollectionName != "example" || req.GetLimit() != 12 || req.WithVectors.GetEnable() || !reflect.DeepEqual(req.WithPayload.GetExclude().GetFields(), []string{"preview"}) || len(req.Filter.MustNot) != 1 || len(must) != 4 || must[0].GetField().GetKey() != "file_path" || must[1].GetField().GetKey() != "source_sha" || must[2].GetField().GetRange().GetLte() != 48 || must[3].GetField().GetKey() != "chunk_index" {
		t.Fatalf("unscoped opening request: %v", req)
	}
}

type openingIndexes struct {
	qdrant.PointsClient
	requests []*qdrant.CreateFieldIndexCollection
}

func (p *openingIndexes) CreateFieldIndex(_ context.Context, req *qdrant.CreateFieldIndexCollection, _ ...grpc.CallOption) (*qdrant.PointsOperationResponse, error) {
	p.requests = append(p.requests, req)
	return &qdrant.PointsOperationResponse{}, nil
}
func TestEnsureOpeningIndexes(t *testing.T) {
	p := &openingIndexes{}
	s := &dependencies{points: p}
	schema := map[string]*qdrant.PayloadSchemaInfo{"line_start": {DataType: qdrant.PayloadSchemaType_Integer}}
	if err := s.ensureOpeningIndexes(t.Context(), "docs", schema); err != nil {
		t.Fatal(err)
	}
	if len(p.requests) != 1 || p.requests[0].FieldName != "chunk_index" || !p.requests[0].GetWait() || p.requests[0].GetFieldType() != qdrant.FieldType_FieldTypeInteger {
		t.Fatalf("unexpected indexes: %v", p.requests)
	}
}

func TestDocumentPreviewFiltersActiveWorkspaceVersion(t *testing.T) {
	p := &availabilityPoints{}
	s := &dependencies{points: p, activeAlias: "private_A"}
	got, err := s.DocumentPreview(t.Context(), "doc.pdf", "new")
	if err != nil || got != "" {
		t.Fatalf("legacy %q %v", got, err)
	}
	req := p.request
	must := req.Filter.Must
	if req.CollectionName != "private_A" || req.GetLimit() != 1 || req.GetOrderBy().GetKey() != "line_start" || req.WithVectors.GetEnable() || !reflect.DeepEqual(req.WithPayload.GetInclude().GetFields(), []string{"preview"}) || len(req.Filter.MustNot) != 1 || req.Filter.MustNot[0].GetField().GetKey() != "active" || len(must) != 3 || must[0].GetField().GetMatch().GetKeyword() != "doc.pdf" || must[1].GetField().GetMatch().GetKeyword() != "new" || must[2].GetField().GetKey() != "chunk_index" {
		t.Fatalf("unexpected preview scope %v", req)
	}
}
