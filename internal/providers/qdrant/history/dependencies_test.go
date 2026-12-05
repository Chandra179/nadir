package history

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	qdrant "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"nadir/internal/providers/qdrant/shared"
)

const testDimensions = 8

func TestNewDependenciesRequiresSharedClients(t *testing.T) {
	if _, err := NewDependencies(DependenciesConfig{}); err == nil {
		t.Fatal("NewDependencies accepted an empty Qdrant client set")
	}
}

func testDependencies(t *testing.T) *dependencies {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping qdrant integration test in -short mode")
	}

	addr := os.Getenv("QDRANT_TEST_ADDR")
	if addr == "" {
		t.Skip("set QDRANT_TEST_ADDR to run Qdrant history integration tests")
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Skipf("qdrant dial unavailable: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := qdrant.NewQdrantClient(conn).HealthCheck(ctx, &qdrant.HealthCheckRequest{}); err != nil {
		t.Skipf("qdrant unreachable: %v", err)
	}

	clients := qdrantutil.NewClients(conn)
	collection := "nadir_history_test_" + uuid.NewString()
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = clients.Collections.Delete(cleanup, &qdrant.DeleteCollection{CollectionName: collection})
	})
	deps, err := NewDependencies(DependenciesConfig{
		Clients:    clients,
		Collection: collection,
		Dimensions: testDimensions,
	})
	if err != nil {
		t.Fatalf("NewDependencies: %v", err)
	}
	if err := deps.EnsureCollection(context.Background()); err != nil {
		t.Fatalf("EnsureCollection: %v", err)
	}
	return deps
}

func TestSessionAndTurnRoundTrip(t *testing.T) {
	deps := testDependencies(t)
	ctx := context.Background()

	session, err := deps.CreateSession(ctx, "What's the secant formula?")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if session.ID == "" {
		t.Fatal("CreateSession: expected a non-empty ID")
	}

	turn := Turn{
		Query:     "What's the secant formula?",
		TopK:      5,
		Generate:  true,
		Results:   []TurnResult{{FilePath: "numerical-methods.md", LineStart: 10, Score: 0.9, Text: "x_{n+1} = ..."}},
		Count:     1,
		Answer:    "The secant formula is...",
		HasAnswer: true,
	}
	if err := deps.AppendTurn(ctx, session.ID, turn, session.Title); err != nil {
		t.Fatalf("AppendTurn: %v", err)
	}

	got, err := deps.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.TurnCount != 1 {
		t.Errorf("TurnCount = %d, want 1", got.TurnCount)
	}

	turns, err := deps.ListTurns(ctx, session.ID)
	if err != nil {
		t.Fatalf("ListTurns: %v", err)
	}
	if len(turns) != 1 || turns[0].Answer != turn.Answer {
		t.Errorf("ListTurns = %+v, want one turn with answer %q", turns, turn.Answer)
	}
}

func TestTruncateSessionRemovesEditedTurnAndTail(t *testing.T) {
	deps := testDependencies(t)
	ctx := context.Background()

	source, err := deps.CreateSession(ctx, "Original chat")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	for _, query := range []string{"first", "second", "third"} {
		if err := deps.AppendTurn(ctx, source.ID, Turn{Query: query}, source.Title); err != nil {
			t.Fatalf("AppendTurn(%q): %v", query, err)
		}
	}

	if err := deps.TruncateSession(ctx, source.ID, 1); err != nil {
		t.Fatalf("TruncateSession: %v", err)
	}

	sourceTurns, err := deps.ListTurns(ctx, source.ID)
	if err != nil {
		t.Fatalf("ListTurns(source): %v", err)
	}
	if len(sourceTurns) != 1 || sourceTurns[0].Query != "first" || sourceTurns[0].Sequence != 0 {
		t.Fatalf("truncate must preserve only the prefix with its original ordering, got %+v", sourceTurns)
	}
	session, err := deps.GetSession(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if session.TurnCount != 1 {
		t.Fatalf("truncate must update the session turn count, got %d", session.TurnCount)
	}
}

func TestDeleteAllSessionsRemovesOnlyChatRecords(t *testing.T) {
	deps := testDependencies(t)
	ctx := context.Background()

	for _, title := range []string{"first chat", "second chat"} {
		session, err := deps.CreateSession(ctx, title)
		if err != nil {
			t.Fatalf("CreateSession(%q): %v", title, err)
		}
		if err := deps.AppendTurn(ctx, session.ID, Turn{Query: title + " question"}, title); err != nil {
			t.Fatalf("AppendTurn(%q): %v", title, err)
		}
	}

	if err := deps.DeleteAllSessions(ctx); err != nil {
		t.Fatalf("DeleteAllSessions: %v", err)
	}

	sessions, err := deps.ListSessions(ctx, 50)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("DeleteAllSessions left sessions behind: %+v", sessions)
	}
}

type existingHistoryCollection struct {
	qdrant.CollectionsClient
}

func (existingHistoryCollection) Get(context.Context, *qdrant.GetCollectionInfoRequest, ...grpc.CallOption) (*qdrant.GetCollectionInfoResponse, error) {
	return &qdrant.GetCollectionInfoResponse{
		Result: &qdrant.CollectionInfo{
			Config: &qdrant.CollectionConfig{
				Params: &qdrant.CollectionParams{
					VectorsConfig: &qdrant.VectorsConfig{
						Config: &qdrant.VectorsConfig_Params{
							Params: &qdrant.VectorParams{Size: 384, Distance: qdrant.Distance_Cosine},
						},
					},
				},
			},
		},
	}, nil
}

func TestHistoryAdoptsExistingVectorSizeBeforeWriting(t *testing.T) {
	store := &dependencies{name: "chat_history", collection: existingHistoryCollection{},
		dimensions: 1, placeholder: placeholderVector(1)}
	if err := store.EnsureCollection(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.placeholder) != 384 || store.placeholder[0] != 1 {
		t.Fatalf("history placeholder uses %d dimensions, want existing 384", len(store.placeholder))
	}
}
