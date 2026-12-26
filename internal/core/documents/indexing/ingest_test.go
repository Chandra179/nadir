package indexing

import (
	"context"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"log/slog"
	"nadir/internal/core/documents/chunking"
	"nadir/internal/core/documents/enrichment"
	"nadir/internal/core/embedding"
)

type fakeIntake struct {
	called int
	data   []byte
}

func (f *fakeIntake) Convert(_ context.Context, name string, data []byte) ([]byte, error) {
	f.called++
	f.data = append([]byte(nil), data...)
	return []byte("# converted " + name), nil
}

type fakeChunker struct {
	text string
}

func (f *fakeChunker) Chunk(text, filePath string) ([]chunking.Chunk, error) {
	f.text = text
	return []chunking.Chunk{{Text: text, FilePath: filePath, LineStart: 1, ChunkIndex: 0}}, nil
}

func (f *fakeChunker) ContextualText(c chunking.Chunk) string { return c.FilePath + "\n" + c.Text }

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(context.Context, string) ([]float32, error) { return []float32{1, 2}, nil }
func (fakeEmbedder) Dimensions() int                                  { return 2 }

type fakeStore struct {
	replacedPath string
	replacedSHA  string
	replaced     []IndexedChunk
	stored       map[string]string
	deleted      []string
	deleteErr    error
}

func (f *fakeStore) ReplaceDocument(_ context.Context, filePath, sourceSHA string, chunks []IndexedChunk) error {
	f.replacedPath = filePath
	f.replacedSHA = sourceSHA
	f.replaced = append(f.replaced, chunks...)
	return nil
}
func (f *fakeStore) GetAllFileSHAs(context.Context) (map[string]string, error) {
	shas := make(map[string]string, len(f.stored))
	maps.Copy(shas, f.stored)
	return shas, nil
}
func (f *fakeStore) DeleteDocument(_ context.Context, filePath string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, filePath)
	return nil
}

var _ embedding.Embedder = fakeEmbedder{}
var _ documentIndexer = (*fakeStore)(nil)

type fakeEnricher struct {
	contextualCalls int
}

func (f *fakeEnricher) ContextualIntro(context.Context, string, string) (string, error) {
	f.contextualCalls++
	return "This is contextual resources.", nil
}

var _ enrichment.Enricher = (*fakeEnricher)(nil)

func TestRunReportsEachInputOutcomeInOrder(t *testing.T) {
	d := NewDependencies(DependenciesConfig{
		Chunker: &fakeChunker{}, Embedder: fakeEmbedder{}, Store: &fakeStore{stored: map[string]string{"same.md": contentSHA([]byte("same"))}},
		Workers: 1, MaxFileBytes: 32,
	})
	result, err := d.Run(context.Background(), []UploadFile{
		{Name: "new.md", Data: []byte("new")}, {Name: "same.md", Data: []byte("same")},
		{Name: "bad.pdf", Data: []byte("pdf")}, {Name: "bad.txt", Data: []byte("text")},
		{Name: "large.md", Data: []byte(strings.Repeat("x", 33))},
	}, RunOptions{})
	if err != nil || result.Processed != 1 || result.Skipped != 1 || result.Failed != 3 || len(result.Files) != 5 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	for i, want := range []string{"processed", "skipped", "failed", "failed", "failed"} {
		if result.Files[i].Status != want || (want == "failed" && result.Files[i].Error == "") {
			t.Fatalf("outcome %d=%+v", i, result.Files[i])
		}
	}
}

func TestPDFSourceLimit(t *testing.T) {
	intake := &fakeIntake{}
	d := NewDependencies(DependenciesConfig{
		Chunker: &fakeChunker{}, Embedder: fakeEmbedder{}, Store: &fakeStore{},
		DocumentConverter: intake, MaxFileBytes: 32, MaxPDFBytes: 64, Workers: 1,
	})
	result, err := d.Run(context.Background(), []UploadFile{
		{Name: "exact.PDF", Data: make([]byte, 64)},
		{Name: "large.pdf", Data: make([]byte, 65)},
		{Name: "large.md", Data: make([]byte, 33)},
	}, RunOptions{})
	if err != nil || result.Processed != 1 || result.Failed != 2 || intake.called != 1 || result.Files[0].Status != "processed" {
		t.Fatalf("result=%+v intake calls=%d err=%v", result, intake.called, err)
	}
}

func TestRunUsesDocumentIntakeBeforeIndexingPDF(t *testing.T) {
	intake := &fakeIntake{}
	chunkerFake := &fakeChunker{}
	storeFake := &fakeStore{}
	d := NewDependencies(DependenciesConfig{
		Chunker:           chunkerFake,
		Embedder:          fakeEmbedder{},
		Store:             storeFake,
		DocumentConverter: intake,
		Retry:             RetryConfig{},
		Log:               slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	result, err := d.Run(context.Background(), []UploadFile{{Name: "report.pdf", Data: []byte("pdf bytes")}}, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Processed != 1 || result.Failed != 0 || intake.called != 1 {
		t.Fatalf("result=%+v intake_calls=%d", result, intake.called)
	}
	if string(intake.data) != "pdf bytes" || chunkerFake.text != "# converted report.pdf" {
		t.Fatalf("document intake did not feed Markdown to indexing: data=%q text=%q", intake.data, chunkerFake.text)
	}
	if len(storeFake.replaced) != 1 || storeFake.replaced[0].Preview != chunkerFake.text || storeFake.replacedSHA != contentSHA(intake.data) {
		t.Fatal("preview must retain converted text under original PDF hash")
	}
	if storeFake.replacedPath != "report.pdf" || storeFake.replacedSHA == "" || len(storeFake.replaced) != 1 || storeFake.replaced[0].FilePath != "report.pdf" {
		t.Fatalf("source identity was not preserved: path=%q sha=%q chunks=%+v", storeFake.replacedPath, storeFake.replacedSHA, storeFake.replaced)
	}
}

func TestRunMirrorsConfiguredSourcesAndKeepsOutsideDocuments(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "keep.md")
	newFile := filepath.Join(root, "new.md")
	outside := filepath.Join(t.TempDir(), "uploaded.md")
	storeFake := &fakeStore{stored: map[string]string{
		keep:                              contentSHA([]byte("keep")),
		filepath.Join(root, "removed.md"): "old-sha",
		outside:                           "upload-sha",
	}}
	d := NewDependencies(DependenciesConfig{
		Chunker:  &fakeChunker{},
		Embedder: fakeEmbedder{},
		Store:    storeFake,
		Workers:  1,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	result, err := d.Run(context.Background(), []UploadFile{
		{Name: keep, Data: []byte("keep")},
		{Name: newFile, Data: []byte("new")},
	}, RunOptions{MirrorSources: true, SourceRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Processed != 1 || result.Skipped != 1 || result.Removed != 1 || result.Failed != 0 {
		t.Fatalf("mirror result = %+v, want one processed, one skipped, and one removed", result)
	}
	if len(storeFake.deleted) != 1 || storeFake.deleted[0] != filepath.Join(root, "removed.md") {
		t.Fatalf("deleted paths = %v, want only the missing path inside the source root", storeFake.deleted)
	}
}

func TestRunMirroringEmptySourceRemovesAllDocumentsInRoot(t *testing.T) {
	root := t.TempDir()
	removed := filepath.Join(root, "removed.md")
	storeFake := &fakeStore{stored: map[string]string{removed: "old-sha"}}
	d := NewDependencies(DependenciesConfig{
		Chunker:  &fakeChunker{},
		Embedder: fakeEmbedder{},
		Store:    storeFake,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	result, err := d.Run(context.Background(), nil, RunOptions{MirrorSources: true, SourceRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 1 || len(storeFake.deleted) != 1 || storeFake.deleted[0] != removed {
		t.Fatalf("empty mirror result = %+v deleted=%v, want the root document removed", result, storeFake.deleted)
	}
}

type failingEmbedder struct{}

func (failingEmbedder) Embed(context.Context, string) ([]float32, error) {
	return nil, errors.New("embedder unavailable")
}
func (failingEmbedder) Dimensions() int { return 2 }

func TestRunSkipsSourceReconciliationWhenIndexingFails(t *testing.T) {
	root := t.TempDir()
	storeFake := &fakeStore{stored: map[string]string{filepath.Join(root, "removed.md"): "old-sha"}}
	d := NewDependencies(DependenciesConfig{
		Chunker:  &fakeChunker{},
		Embedder: failingEmbedder{},
		Store:    storeFake,
		Workers:  1,
		Retry:    RetryConfig{MaxAttempts: 0},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	result, err := d.Run(context.Background(), []UploadFile{{Name: filepath.Join(root, "new.md"), Data: []byte("new")}}, RunOptions{
		MirrorSources: true,
		SourceRoots:   []string{root},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed != 1 || result.Removed != 0 || len(storeFake.deleted) != 0 {
		t.Fatalf("failed mirror result = %+v deleted=%v, want no destructive reconciliation", result, storeFake.deleted)
	}
}

func TestEnrichmentFeatureFlagsAreIndependent(t *testing.T) {
	tests := []struct {
		name             string
		contextualEnable bool
		wantContextCalls int
		wantChunks       int
	}{
		{name: "disabled", wantChunks: 1},
		{name: "contextual enabled", contextualEnable: true, wantContextCalls: 1, wantChunks: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enricher := &fakeEnricher{}
			d := NewDependencies(DependenciesConfig{
				Chunker:           &fakeChunker{},
				Embedder:          fakeEmbedder{},
				Enricher:          enricher,
				ContextualEnabled: tt.contextualEnable,
				Log:               slog.New(slog.NewTextHandler(io.Discard, nil)),
			})

			plan, err := d.planFile(context.Background(), "notes.md", "body", "sha")
			if err != nil {
				t.Fatal(err)
			}
			if enricher.contextualCalls != tt.wantContextCalls {
				t.Fatalf("contextual calls = %d, want %d", enricher.contextualCalls, tt.wantContextCalls)
			}
			if len(plan.chunks) != tt.wantChunks {
				t.Fatalf("planned chunks = %d, want %d", len(plan.chunks), tt.wantChunks)
			}
		})
	}
}

type serialStore struct {
	active      atomic.Int32
	maxActive   atomic.Int32
	getCalls    atomic.Int32
	firstStart  chan struct{}
	secondStart chan struct{}
	release     chan struct{}
	firstOnce   sync.Once
	secondOnce  sync.Once
}

func (s *serialStore) ReplaceDocument(context.Context, string, string, []IndexedChunk) error {
	active := s.active.Add(1)
	for {
		max := s.maxActive.Load()
		if active <= max || s.maxActive.CompareAndSwap(max, active) {
			break
		}
	}
	s.firstOnce.Do(func() { close(s.firstStart) })
	<-s.release
	s.active.Add(-1)
	return nil
}

func (s *serialStore) GetAllFileSHAs(context.Context) (map[string]string, error) {
	if s.getCalls.Add(1) == 2 {
		s.secondOnce.Do(func() { close(s.secondStart) })
	}
	return map[string]string{}, nil
}
func (s *serialStore) DeleteDocument(context.Context, string) error { return nil }

var _ documentIndexer = (*serialStore)(nil)

func TestRunSerializesOverlappingIndexingPasses(t *testing.T) {
	storeFake := &serialStore{
		firstStart:  make(chan struct{}),
		secondStart: make(chan struct{}),
		release:     make(chan struct{}),
	}
	d := NewDependencies(DependenciesConfig{
		Chunker:  &fakeChunker{},
		Embedder: fakeEmbedder{},
		Store:    storeFake,
		Workers:  1,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	firstDone := make(chan struct{})
	go func() {
		_, _ = d.Run(context.Background(), []UploadFile{{Name: "same.md", Data: []byte("first")}}, RunOptions{})
		close(firstDone)
	}()
	select {
	case <-storeFake.firstStart:
	case <-time.After(time.Second):
		t.Fatal("first indexing pass did not reach the store")
	}

	secondDone := make(chan struct{})
	go func() {
		_, _ = d.Run(context.Background(), []UploadFile{{Name: "same.md", Data: []byte("second")}}, RunOptions{})
		close(secondDone)
	}()
	select {
	case <-storeFake.secondStart:
		t.Fatal("second indexing pass entered while first pass was active")
	case <-time.After(50 * time.Millisecond):
	}

	close(storeFake.release)
	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("first indexing pass did not finish")
	}
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("second indexing pass did not finish after first pass")
	}
	if got := storeFake.maxActive.Load(); got != 1 {
		t.Fatalf("maximum concurrent replacements = %d, want 1", got)
	}
}
