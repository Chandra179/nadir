package chat

import (
	"context"
	"slices"
	"strings"
	"testing"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/retrieval/search"
)

type probeSearch struct {
	requests []search.Request
	results  [][]search.Chunk
}

func (s *probeSearch) Query(_ context.Context, req search.Request) (search.Result, error) {
	i := len(s.requests)
	s.requests = append(s.requests, req)
	return search.Result{Chunks: s.results[i]}, nil
}

func TestRecheckOverview(t *testing.T) {
	const question = "whats the docs about"
	const paper = "3fs_paper.pdf"
	previous := history.Turn{
		Query: question, Answer: "It describes DAOS [9].", AttachedFiles: []string{paper},
		Citations: []history.Citation{
			{Number: 9, FilePath: paper, Header: "Related work", Text: "We compare against DAOS.", SourceSHA: "v1", LineStart: 95},
			{Number: 10, FilePath: paper, Text: "unused passage", SourceSHA: "v1", LineStart: 104},
		},
	}
	for _, name := range []string{"adaptive", "standard"} {
		t.Run(name, func(t *testing.T) {
			g := &conversationFake{fakeGenerator: &fakeGenerator{tokens: []string{"Correction [1]."}}}
			s := &probeSearch{results: [][]search.Chunk{
				{{FilePath: paper, Header: "Abstract", LineStart: 2, Text: "We introduce 3FS.", SourceSHA: "v1"}, {FilePath: "other.pdf", Text: "unrelated"}},
				{{FilePath: paper, Header: "Evaluation", LineStart: 55, Text: "DAOS is a baseline.", SourceSHA: "v1"}},
			}}
			d := NewDependencies(DependenciesConfig{Adaptive: name == "adaptive", HasDocuments: func(context.Context) (bool, error) { return true, nil }, Generator: g, History: &fakeHistory{priorTurns: []history.Turn{previous, {Failed: true}}}, Searcher: s})
			turn := d.StartTurn(t.Context(), Request{Query: "you sure?", SessionID: "s", Generate: true, TopK: 5})
			if _, end := drain(t, d, turn); end != EventDone {
				t.Fatal(end)
			}
			if err := d.Drain(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(s.requests) != 2 || s.requests[0].Query != question || !strings.Contains(s.requests[1].Query, "DAOS") {
				t.Fatal(s.requests)
			}
			for _, req := range s.requests {
				if !req.SkipCache || req.Filter == nil || !slices.Equal(req.Filter.AttachedFiles, []string{paper}) {
					t.Fatal(req)
				}
			}
			prompt := g.received()
			_, task, found := strings.Cut(prompt, "Question: ")
			if !found || !strings.Contains(task, question) || !strings.Contains(task, "confirm or correct") {
				t.Fatal("unresolved verification task", task)
			}
			for _, text := range []string{"main subject", "Correct mistakes", "We introduce 3FS.", "DAOS is a baseline.", "We compare against DAOS.", "you sure?"} {
				if !strings.Contains(prompt, text) {
					t.Fatalf("missing %s in %s", text, prompt)
				}
			}
			for _, text := range []string{"unused passage", "[9]", "unrelated"} {
				if strings.Contains(prompt, text) {
					t.Fatal(prompt)
				}
			}
		})
	}
}

func TestFollowupScopeAndStaleEvidence(t *testing.T) {
	h := history.Turn{Query: "Which system?", Answer: "Flint [1]", Citations: []history.Citation{{FilePath: "a", Text: "stale", Number: 1, SourceSHA: "old", LineStart: 99}}}
	for _, q := range []string{"What is its release identifier?", "And its release identifier?", "Are you sure?", "Where does it say that?", "Check again."} {
		f := resolveFollowup(Request{Query: q}, h)
		if !slices.Equal(f.files, []string{"a"}) || len(f.citations) != 1 {
			t.Fatal(q, f)
		}
		got := mergeEvidence([]search.Chunk{{FilePath: "a", SourceSHA: "new", Text: "current"}}, nil, f.citations, 5)
		if len(got) != 1 || got[0].Text != "current" {
			t.Fatal(got)
		}
	}
	for _, req := range []Request{{Query: "What is density?"}, {Query: "Really?", AttachedFiles: []string{"b"}}, {Query: "Really?", Filter: &search.Filter{FilePath: "c"}}} {
		f := resolveFollowup(req, h)
		if len(f.files) != 0 || len(f.citations) != 0 {
			t.Fatal(req, f)
		}
	}
}

func TestRefineBibliographyOnly(t *testing.T) {
	s := &probeSearch{results: [][]search.Chunk{
		{{FilePath: "a", Header: "References", LineStart: 95}},
		{{FilePath: "a", Header: "Abstract", LineStart: 1}},
	}}
	d := NewDependencies(DependenciesConfig{Searcher: s})
	var trace Turn
	result, err := d.retrieve(t.Context(), Request{Generate: true, TopK: 1}, "How is it built?", followup{}, &trace)
	if len(s.requests) != 2 || trace.SearchAttempts != 2 || trace.RetryReason != "weak_evidence" || trace.RetryQuery != s.requests[1].Query {
		t.Fatal("retry missing from trace")
	}
	if err != nil || len(result.Chunks) != 1 || result.Chunks[0].Header != "Abstract" || len(s.requests) != 2 || !s.requests[1].SkipCache {
		t.Fatal(result, err)
	}
}

func TestLargeContextVerification(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{{
		Query: "whats the docs about", Answer: strings.Repeat("Claim about DAOS. ", 500) + "check this final claim [1]",
		Citations: []history.Citation{{Number: 1, FilePath: "paper.md"}},
	}}}
	g := &conversationFake{fakeGenerator: &fakeGenerator{tokens: []string{"Correction."}}}
	s := &probeSearch{results: [][]search.Chunk{
		{{FilePath: "paper.md", Header: "Abstract", Text: "An abstract."}},
		{{FilePath: "paper.md", Header: "Overview", Text: "An overview."}},
	}}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return true, nil }, Generator: g, History: h, Searcher: s, ContextWindowTokens: 131072, ReservedOutputTokens: 4096})
	turn := d.StartTurn(t.Context(), Request{Query: "Really?", SessionID: "s", Generate: true, TopK: 5})
	if _, end := drain(t, d, turn); end != EventDone {
		t.Fatal(end)
	}
	if err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.received(), "check this final claim") || len(s.requests[1].Query) > 8192 {
		t.Fatal("history truncated or probe too long")
	}
}

func TestInlineSummaryCanAnswerDirectly(t *testing.T) {
	g := &conversationFake{fakeGenerator: &fakeGenerator{}, decision: []generation.Event{{Text: "Clear skies."}}}
	s := &fakeSearcher{}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return true, nil }, Generator: g, Searcher: s})
	turn := d.StartTurn(t.Context(), Request{Query: "Summarize this text: The sun is out.", Generate: true})
	if answer, end := drain(t, d, turn); end != EventDone || answer != "Clear skies." {
		t.Fatal(answer, end)
	}
	if err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.gotQuery != "" {
		t.Fatal("unexpected document retrieval", s.gotQuery)
	}
}

func TestSwitchOverviewOmitsPreviousSubject(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{{Query: "what is the release identifier?", Answer: "Amber [1]", Citations: []history.Citation{{Number: 1, FilePath: "paper-a.md"}}}}}
	g := &conversationFake{fakeGenerator: &fakeGenerator{tokens: []string{"Quartz [1]."}}}
	s := &fakeSearcher{chunks: []search.Chunk{{FilePath: "paper-b.md", Header: "Abstract", Text: "Quartz is a distributed object store."}}}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return true, nil }, Generator: g, History: h, Searcher: s})
	turn := d.StartTurn(t.Context(), Request{Query: "Summarize this paper.", AttachedFiles: []string{"paper-b.md"}, SessionID: "s", Generate: true, TopK: 12})
	if _, end := drain(t, d, turn); end != EventDone {
		t.Fatal(end)
	}
	if err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := g.received(); strings.Contains(p, "Amber") || !strings.Contains(p, "Quartz") || !strings.Contains(p, "supporting passage number") {
		t.Fatal(p)
	}
}

func TestFileSwitchAndVerificationScope(t *testing.T) {
	h := history.Turn{Query: "What is the SLA?", Answer: "One hour [1].", AttachedFiles: []string{"old.pdf"}, Citations: []history.Citation{{Number: 1, FilePath: "old.pdf"}}}
	if f := resolveFollowup(Request{Query: "What about updated.PDF?"}, h); len(f.files) > 0 {
		t.Fatal("carried stale scope")
	}
	for _, q := range []string{"¿Estás seguro?", "你确定吗？", "Are you certain?"} {
		f := resolveFollowup(Request{Query: q}, h)
		if !f.verify || !slices.Equal(f.files, h.AttachedFiles) {
			t.Fatal(q, f)
		}
	}
}

func TestSearchBudgetPolicy(t *testing.T) {
	f := followup{}
	weak := []search.Chunk{{Header: "Works Cited"}}
	if f.retryQuery("List the references", weak, true) != "" || f.retryQuery("unrelated", nil, false) != "" {
		t.Fatal("unnecessary search")
	}
	if retry := f.retryQuery(strings.Repeat("term ", 1600), weak, true); retry == "" || len(retry) > 8192 {
		t.Fatal("invalid additional search")
	}
}

func TestChallengeAfterDocumentsRemoved(t *testing.T) {
	h := history.Turn{Query: "Which system?", Answer: "3FS [1].", Citations: []history.Citation{{Number: 1, FilePath: "paper.pdf"}}}
	d := NewDependencies(DependenciesConfig{Adaptive: true, HasDocuments: func(context.Context) (bool, error) { return false, nil }, Generator: &conversationFake{fakeGenerator: &fakeGenerator{}}, History: &fakeHistory{priorTurns: []history.Turn{h}}, Searcher: &probeSearch{}})
	turn := d.StartTurn(t.Context(), Request{Query: "Tem certeza?", SessionID: "s", Generate: true, TopK: 5})
	if text, end := drain(t, d, turn); end != EventDone || !strings.Contains(text, "no longer indexed") {
		t.Fatal(text, end)
	}
	if err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}
