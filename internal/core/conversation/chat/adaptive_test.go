package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/retrieval/search"
)

type conversationFake struct {
	*fakeGenerator
	input    generation.Conversation
	decision []generation.Event
}

func (g *conversationFake) Converse(ctx context.Context, in generation.Conversation) (<-chan generation.Event, error) {
	g.input = in
	events := make(chan generation.Event, len(g.decision))
	for _, e := range g.decision {
		events <- e
	}
	close(events)
	return events, nil
}
func TestAdaptiveConversation(t *testing.T) {
	for _, tc := range []struct {
		mode                 string
		available            bool
		first, second, query string
	}{
		{"general", false, "Hey", " there", ""},
		{"general", true, "Hello", "!", ""},
		{"upload", false, "<upl", "oad> Add a file", ""},
		{"clarify", true, "<clarify>", "Which one?", ""},
		{"document", true, "", "", "policy notice"},
		{"no_match", true, "", "", "other policy"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			s := &fakeSearcher{}
			if tc.mode != "no_match" {
				s.chunks = []search.Chunk{{FilePath: "policy.md", Text: "Notice is thirty days."}}
			}
			g := &conversationFake{fakeGenerator: &fakeGenerator{tokens: []string{"Thirty days [1]."}}, decision: []generation.Event{{Text: tc.first}, {Text: tc.second}}}
			if tc.query != "" {
				g.decision = []generation.Event{{Kind: generation.EventSearch, Text: tc.query}}
			}
			h := &fakeHistory{priorTurns: []history.Turn{{Query: "previous", Answer: "example"}}}
			rw := &fakeRewriter{}
			d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return tc.available, nil }, History: h, Generator: g, Searcher: s, Rewriter: rw})
			turn := d.StartTurn(t.Context(), Request{SessionID: "existing", Query: "question", Generate: true, TopK: 5})
			events, cancel, ok := d.Subscribe(t.Context(), turn.ID, 0)
			if !ok {
				t.Fatal("missing stream")
			}
			defer cancel()
			first := <-events
			if first.Kind != EventMetadata || first.Metadata.AnswerMode != tc.mode {
				t.Fatalf("metadata %+v", first)
			}
			if tc.mode == "document" && len(first.Metadata.Citations) != 1 {
				t.Fatal("missing evidence")
			}
			var answer strings.Builder
			for ev := range events {
				if ev.Kind == EventError {
					t.Fatal(ev.Text)
				}
				if ev.Kind == EventToken {
					answer.WriteString(ev.Text)
				}
			}
			if err := d.Drain(t.Context()); err != nil {
				t.Fatal(err)
			}
			saved := h.turns()
			if len(saved) != 1 || saved[0].AnswerMode != tc.mode || saved[0].Answer != answer.String() || strings.HasPrefix(answer.String(), "<") || answer.Len() == 0 {
				t.Fatalf("replay mismatch %+v, %s", saved, answer.String())
			}
			if g.input.Search != tc.available || len(g.input.History) != 1 || s.gotQuery != tc.query || rw.called != 0 {
				t.Fatalf("wrong route %+v %q", g.input, s.gotQuery)
			}
		})
	}
}

func TestAdaptiveBoundaries(t *testing.T) {
	s := &fakeSearcher{}
	g := &conversationFake{fakeGenerator: &fakeGenerator{}}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return false, errors.New("private endpoint") }, Generator: g, Searcher: s})
	defer d.Drain(t.Context())
	turn := d.StartTurn(t.Context(), Request{Query: "test", Generate: true})
	if _, end := drain(t, d, turn); end != EventError || s.gotQuery != "" {
		t.Fatal("inventory error must fail closed")
	}
	turn = d.StartTurn(t.Context(), Request{Query: "raw", Generate: false})
	if turn.Streaming || s.gotQuery != "raw" {
		t.Fatal("retrieval-only request was routed")
	}
}

func TestAdaptiveAttachmentScope(t *testing.T) {
	s := &fakeSearcher{chunks: []search.Chunk{{FilePath: "other.md", Text: "outside attachment"}}}
	g := &conversationFake{fakeGenerator: &fakeGenerator{}}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return true, nil }, Generator: g, Searcher: s})
	defer d.Drain(t.Context())
	turn := d.StartTurn(t.Context(), Request{Query: "summarize", Generate: true, AttachedFiles: []string{"chosen.md"}})
	if answer, end := drain(t, d, turn); end != EventDone || !strings.Contains(answer, "matching passage") || g.received() != "" || g.input.Query != "" {
		t.Fatal("attachment escaped scope", answer)
	}
}

func TestCancelDuringAvailability(t *testing.T) {
	started := make(chan struct{})
	d := NewDependencies(DependenciesConfig{Adaptive: true, Generator: &conversationFake{}, HasDocuments: func(ctx context.Context) (bool, error) {
		close(started)
		<-ctx.Done()
		return false, ctx.Err()
	}})
	turn := d.StartTurn(t.Context(), Request{Query: "test", Generate: true})
	<-started
	if !d.CancelTurn(turn.ID) {
		t.Fatal("turn was not cancellable")
	}
	if _, event := drain(t, d, turn); event != EventDone {
		t.Fatal("expected normal cancellation")
	}
	if err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}
