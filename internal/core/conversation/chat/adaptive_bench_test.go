package chat

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/retrieval/search"
)

// BenchmarkTurnPipeline isolates application overhead. No network or disk I/O.
func BenchmarkTurnPipeline(b *testing.B) {
	for _, adaptive := range []bool{false, true} {
		name := "baseline"
		if adaptive {
			name = "adaptive"
		}
		for _, kind := range []string{"empty", "general", "document"} {
			b.Run(name+"/"+kind, func(b *testing.B) {
				s := &fakeSearcher{}
				if kind != "empty" {
					s.chunks = []search.Chunk{{FilePath: "policy.md", Text: "Notice is thirty days."}}
				}
				g := &fakeGenerator{tokens: []string{"Thirty days [1]."}}
				cfg := DependenciesConfig{Searcher: s, Generator: g, ContextWindowTokens: 4096, ReservedOutputTokens: 512}
				if adaptive {
					cfg.Adaptive = true
					cfg.HasDocuments = func(context.Context) (bool, error) { return kind != "empty", nil }
					decision := generation.Event{Text: "Hello"}
					if kind == "document" {
						decision = generation.Event{Kind: generation.EventSearch, Text: "policy notice"}
					}
					cfg.Generator = &conversationFake{fakeGenerator: g, decision: []generation.Event{decision}}
				}
				d := NewDependencies(cfg)
				defer d.Drain(b.Context())
				query := "Hi"
				if kind == "document" {
					query = "What is the notice period?"
				}
				b.ReportAllocs()
				for b.Loop() {
					t := d.StartTurn(b.Context(), Request{Query: query, Generate: true, TopK: 5})
					if t.Error != "" {
						b.Fatal(t.Error)
					}
					if t.Streaming {
						ch, stop, ok := d.Subscribe(b.Context(), t.ID, 0)
						if !ok {
							b.Fatal("missing stream")
						}
						for e := range ch {
							if e.Kind == EventError {
								b.Fatal(e.Text)
							}
						}
						stop()
					}
				}
			})
		}
	}
}

// BenchmarkRoutingContext measures history selection under a fixed prompt budget.
func BenchmarkRoutingContext(b *testing.B) {
	for _, turns := range []int{2, 4, 6} {
		b.Run(strconv.Itoa(turns), func(b *testing.B) {
			h := &fakeHistory{}
			for range 8 {
				h.priorTurns = append(h.priorTurns, history.Turn{Query: "Who leads Atlas?", Answer: strings.Repeat("Project Atlas is led by Maya. ", 18)})
			}
			d := NewDependencies(DependenciesConfig{History: h, RewriteTurns: turns, ContextWindowTokens: 4096, ReservedOutputTokens: 512})
			req := Request{SessionID: "test", Query: "And where does it meet?"}
			b.ReportAllocs()
			for b.Loop() {
				in, err := d.conversation(b.Context(), req, true, &Turn{}, &followup{})
				if err != nil || len(in.History) != turns {
					b.Fatalf("history length=%d err=%v", len(in.History), err)
				}
			}
		})
	}
}
