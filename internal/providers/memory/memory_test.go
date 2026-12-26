package memory

import (
	"testing"

	"github.com/stretchr/testify/require"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/documents/indexing"
	"nadir/internal/core/retrieval/search"
)

func TestGuestDocuments(t *testing.T) {
	ctx := t.Context()
	var a, b Documents
	require.NoError(t, a.ReplaceDocument(ctx, "notes", "abc", []indexing.IndexedChunk{{Vector: []float32{1, 0}, Text: "river"}}))
	require.NoError(t, a.ReplaceDocument(ctx, "other", "xyz", []indexing.IndexedChunk{{Vector: []float32{0, 1}, Text: "forest"}}))
	results, err := a.HybridSearch(ctx, []float32{1, 0}, "river", 1, nil)
	require.NoError(t, err)
	require.Len(t, results.Fused, 1)
	require.Equal(t, "notes", results.Fused[0].FilePath)
	hits, err := a.KeywordSearch(ctx, "river", 5, &search.Filter{AttachedFiles: []string{"other"}})
	require.NoError(t, err)
	require.Empty(t, hits)
	files, err := b.GetAllFileSHAs(ctx)
	require.NoError(t, err)
	require.Empty(t, files)
	require.NoError(t, a.ReplaceDocument(ctx, "large.pdf", "pdf", make([]indexing.IndexedChunk, 635)))
	require.NoError(t, a.ReplaceDocument(ctx, "other", "updated", make([]indexing.IndexedChunk, MaxGuestChunks-635-1)))
	require.ErrorContains(t, a.ReplaceDocument(ctx, "notes", "new", make([]indexing.IndexedChunk, 2)), "chunks")
	files, err = a.GetAllFileSHAs(ctx)
	require.NoError(t, err)
	require.Equal(t, "abc", files["notes"])
	require.NoError(t, a.DeleteAll(ctx))
	has, err := a.HasDocuments(ctx)
	require.NoError(t, err)
	require.False(t, has)
}

func TestGuestChats(t *testing.T) {
	ctx := t.Context()
	var a, b History
	s, err := a.CreateSession(ctx, "hello")
	require.NoError(t, err)
	require.NoError(t, a.AppendTurn(ctx, s.ID, history.Turn{Query: "q", Answer: "a"}, ""))
	turns, err := a.ListTurns(ctx, s.ID)
	require.NoError(t, err)
	require.Len(t, turns, 1)
	require.Equal(t, "a", turns[0].Answer)
	_, err = b.GetSession(ctx, s.ID)
	require.Error(t, err)
	require.NoError(t, a.TruncateSession(ctx, s.ID, 0))
	sessions, err := a.ListSessions(ctx, 10)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Zero(t, sessions[0].TurnCount)
	require.NoError(t, a.DeleteAllSessions(ctx))
	_, err = a.GetSession(ctx, s.ID)
	require.Error(t, err)
}

func TestDocumentOpeningsScoped(t *testing.T) {
	ctx := t.Context()
	var d Documents
	for _, path := range []string{"a", "b"} {
		require.NoError(t, d.ReplaceDocument(ctx, path, "sha", []indexing.IndexedChunk{
			{Header: "Abstract", Text: "Primary", LineStart: 2},
			{Header: "Abstract", Text: "Second", LineStart: 3, ChunkIndex: 1},
			{Header: "References", Text: "Citation", LineStart: 98},
		}))
	}
	filter := &search.Filter{AttachedFiles: []string{"a"}, SourceSHA: "sha"}
	chunks, err := d.DocumentOpenings(ctx, filter, 48, 5)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, "a", chunks[0].FilePath)
	require.Equal(t, "Primary", chunks[0].Text)
	filter.SourceSHA = "stale"
	chunks, err = d.DocumentOpenings(ctx, filter, 48, 5)
	require.NoError(t, err)
	require.Empty(t, chunks)
}

func TestGuestPreviewRequiresLiveVersion(t *testing.T) {
	ctx := t.Context()
	var guest, other Documents
	require.NoError(t, guest.ReplaceDocument(ctx, "a", "one", []indexing.IndexedChunk{{Preview: "private"}}))
	check := func(d *Documents, sha, want string) {
		t.Helper()
		text, err := d.DocumentPreview(ctx, "a", sha)
		require.NoError(t, err)
		require.Equal(t, want, text)
	}
	check(&guest, "one", "private")
	check(&other, "one", "")
	require.NoError(t, guest.ReplaceDocument(ctx, "a", "two", []indexing.IndexedChunk{{Preview: "updated"}}))
	check(&guest, "one", "")
	check(&guest, "two", "updated")
	require.NoError(t, guest.ReplaceDocument(ctx, "a", "three", nil))
	check(&guest, "two", "")
	has, err := guest.HasDocuments(ctx)
	require.NoError(t, err)
	require.False(t, has)
	require.NoError(t, guest.ReplaceDocument(ctx, "a", "four", []indexing.IndexedChunk{{Preview: "restored"}}))
	require.NoError(t, guest.DeleteAll(ctx))
	check(&guest, "four", "")
}
