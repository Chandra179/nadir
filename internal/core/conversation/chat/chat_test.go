package chat

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/history"
	"nadir/internal/core/conversation/rewriting"
	"nadir/internal/core/retrieval/search"
)

type fakeSearcher struct {
	chunks    []search.Chunk
	fromCache bool
	err       error
	gotTopK   int
	gotQuery  string
}

func (f *fakeSearcher) Query(ctx context.Context, request search.Request) (search.Result, error) {
	f.gotTopK = request.TopK
	f.gotQuery = request.Query
	return search.Result{Chunks: f.chunks, FromCache: f.fromCache}, f.err
}

type fakeRewriter struct {
	rewritten string
	err       error
	called    int
	gotTurns  []rewriting.Turn
	gotQuery  string
}

func (f *fakeRewriter) Rewrite(ctx context.Context, turns []rewriting.Turn, query string) (string, error) {
	f.called++
	f.gotTurns = turns
	f.gotQuery = query
	if f.err != nil {
		return "", f.err
	}
	return f.rewritten, nil
}

type fakeGenerator struct {
	prompt string
	tokens []string
	events []generation.Event
	err    error
	// gate, when set, blocks Generate (the model dial) until it is closed or
	// the generation context ends, like a hosted provider holding the connection.
	gate chan struct{}
	mu   sync.Mutex
	got  string
}

// received returns the prompt handed to Generate. The dial runs on the
// supervisor goroutine, so tests read it through this accessor.
func (f *fakeGenerator) received() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

func (f *fakeGenerator) Generate(ctx context.Context, prompt string) (<-chan generation.Event, error) {
	f.mu.Lock()
	f.got = prompt
	f.mu.Unlock()
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	ch := make(chan generation.Event, len(f.tokens)+len(f.events)+1)
	for _, tk := range f.tokens {
		ch <- generation.Event{Kind: generation.EventToken, Text: tk}
	}
	for _, event := range f.events {
		ch <- event
	}
	ch <- generation.Event{Kind: generation.EventDone}
	close(ch)
	return ch, nil
}

type fakeHistory struct {
	mu            sync.Mutex
	sessions      []history.Session
	appended      []history.Turn
	priorTurns    []history.Turn
	truncateErr   error
	truncateCalls []struct {
		session string
		before  int
	}
	createErr          error
	appendErr          error
	listErr            error
	mintCalled         bool
	deleteAllCalls     int
	deleteSessionCalls []string
}

type blockingAppendHistory struct {
	*fakeHistory
	started chan struct{}
	release chan struct{}
}

func (f *blockingAppendHistory) AppendTurn(ctx context.Context, sessionID string, turn history.Turn, firstTurnTitle string) error {
	select {
	case <-f.started:
	default:
		close(f.started)
	}
	select {
	case <-f.release:
		return f.fakeHistory.AppendTurn(ctx, sessionID, turn, firstTurnTitle)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeHistory) CreateSession(ctx context.Context, title string) (history.Session, error) {
	if f.createErr != nil {
		return history.Session{}, f.createErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mintCalled = true
	s := history.Session{ID: "minted-1", Title: title}
	f.sessions = append(f.sessions, s)
	return s, nil
}

func (f *fakeHistory) TruncateSession(ctx context.Context, sessionID string, beforeSequence int) error {
	if f.truncateErr != nil {
		return f.truncateErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.truncateCalls = append(f.truncateCalls, struct {
		session string
		before  int
	}{sessionID, beforeSequence})
	return nil
}

func (f *fakeHistory) AppendTurn(ctx context.Context, sessionID string, turn history.Turn, firstTurnTitle string) error {
	if f.appendErr != nil {
		return f.appendErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appended = append(f.appended, turn)
	return nil
}

func (f *fakeHistory) DeleteSession(ctx context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteSessionCalls = append(f.deleteSessionCalls, sessionID)
	return nil
}

func (f *fakeHistory) DeleteAllSessions(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteAllCalls++
	return nil
}

func (f *fakeHistory) ListTurns(ctx context.Context, sessionID string) ([]history.Turn, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]history.Turn(nil), f.priorTurns...), nil
}

func (f *fakeHistory) mintCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mintCalled {
		return len(f.sessions)
	}
	return 0
}

func (f *fakeHistory) turns() []history.Turn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]history.Turn(nil), f.appended...)
}

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// waitFor polls cond — persistence and generation run on their own
// goroutines by design, so tests must wait for them instead of assuming
// they have run when StartTurn returns.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met within 2s")
}

// drain consumes a turn's event stream until it closes, returning the
// concatenated token text and the terminal event kind.
func drain(t *testing.T, d *dependencies, turn Turn) (string, EventKind) {
	t.Helper()
	events, cancel, ok := d.Subscribe(context.Background(), turn.ID, 0)
	if !ok {
		t.Fatal("expected a live event stream for a streaming turn")
	}
	defer cancel()
	var text strings.Builder
	kind := EventDone
	for ev := range events {
		switch ev.Kind {
		case EventToken:
			text.WriteString(ev.Text)
		case EventError, EventDone:
			kind = ev.Kind
		}
	}
	return text.String(), kind
}

func TestStartTurnEmptyQuery(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{Searcher: &fakeSearcher{}, History: h, Log: testLogger()})

	turn := d.StartTurn(context.Background(), Request{})

	if turn.Error == "" {
		t.Fatal("expected validation error for empty query")
	}
	if turn.SessionID != "" || h.mintCalled {
		t.Fatal("no session should be minted for an empty query")
	}
	// No session → nothing is persisted; the error lives only on the turn.
	if len(h.turns()) != 0 {
		t.Fatalf("unsessioned turn must not be persisted, got %+v", h.turns())
	}
}

func TestStartTurnMintsSessionOnFirstTurnOnly(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{Searcher: &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}}, History: h, Log: testLogger()})

	turn := d.StartTurn(context.Background(), Request{Query: "q", TopK: 5})
	if turn.SessionID != "minted-1" || h.mintCount() != 1 {
		t.Fatalf("first turn must mint exactly one session, got %q (mints=%d)", turn.SessionID, h.mintCount())
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })

	turn = d.StartTurn(context.Background(), Request{Query: "q2", SessionID: "existing"})
	if turn.SessionID != "existing" || h.mintCount() != 1 {
		t.Fatalf("subsequent turns must reuse the given session id (mints=%d)", h.mintCount())
	}
}

func TestStartTurnPrunesTailBeforeEditedTurn(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{
		Searcher: &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		History:  h,
		Log:      testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{
		Query:        "edited question",
		SessionID:    "existing-session",
		Edit:         true,
		EditSequence: 2,
	})

	if turn.Error != "" || turn.SessionID != "existing-session" {
		t.Fatalf("edit must keep the existing session without an error, got %+v", turn)
	}
	if len(h.truncateCalls) != 1 {
		t.Fatalf("expected one prune operation, got %d", len(h.truncateCalls))
	}
	call := h.truncateCalls[0]
	if call.session != "existing-session" || call.before != 2 {
		t.Fatalf("edit prune request shape wrong: %+v", call)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	if got := h.turns()[0].Query; got != "edited question" {
		t.Fatalf("edited turn must be persisted in the existing session, got %q", got)
	}
}

func TestStartTurnEditFailureDoesNotSearchOrPersist(t *testing.T) {
	h := &fakeHistory{truncateErr: errors.New("session missing")}
	searcher := &fakeSearcher{}
	d := NewDependencies(DependenciesConfig{Searcher: searcher, History: h, Log: testLogger()})

	turn := d.StartTurn(context.Background(), Request{
		Query:     "edited question",
		SessionID: "existing-session",
		Edit:      true,
	})

	if turn.Error == "" || turn.SessionID != "existing-session" {
		t.Fatalf("failed edit must return an error for the existing session, got %+v", turn)
	}
	if searcher.gotQuery != "" {
		t.Fatalf("failed edit must not execute a search, got %q", searcher.gotQuery)
	}
}

func TestStartTurnWithoutHistory(t *testing.T) {
	d := NewDependencies(DependenciesConfig{Searcher: &fakeSearcher{chunks: []search.Chunk{{}}}, Log: testLogger()})

	turn := d.StartTurn(context.Background(), Request{Query: "q"})

	if turn.SessionID != "" {
		t.Fatal("history disabled → no session id")
	}
	if turn.Error != "" || len(turn.Chunks) != 1 {
		t.Fatalf("unexpected turn: %+v", turn)
	}
}

func TestStartTurnSearchFailureStillReturnsSession(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{
		Searcher: &fakeSearcher{err: errors.New("qdrant down")},
		History:  h, Log: testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "q"})

	if turn.SessionID != "minted-1" {
		t.Fatal("minted session id must survive a search failure so the conversation can continue")
	}
	if turn.Error == "" || turn.HasAnswer {
		t.Fatalf("expected search error, got %+v", turn)
	}
	var appended []history.Turn
	waitFor(t, func() bool { appended = h.turns(); return len(appended) == 1 })
	if !appended[0].Failed {
		t.Fatal("failed turn must be persisted with Failed=true")
	}
}

func TestStartTurnGenerationStreamsAndPersists(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: &fakeGenerator{prompt: "P", tokens: []string{"answer ", "text"}},
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{Query: "q", TopK: 3, Generate: true})

	if !turn.Streaming || turn.ID == "" || turn.Prompt == "" {
		t.Fatalf("generation must start as a subscribed stream: %+v", turn)
	}
	if turn.HasAnswer || turn.Answer != "" {
		t.Fatalf("answer must not exist at start time: %+v", turn)
	}

	text, kind := drain(t, d, turn)
	if text != "answer text" || kind != EventDone {
		t.Fatalf("stream must deliver tokens then done, got %q (%v)", text, kind)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	appended := h.turns()[0]
	if !appended.HasAnswer || appended.Answer != "answer text" || appended.ID != turn.ID {
		t.Fatalf("supervisor must persist the completed answer and stream ID, got %+v", appended)
	}
}

func TestStartTurnGenerateStartFailureIsReportedOnTheStream(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{}}},
		Generator: &fakeGenerator{err: errors.New("provider down")},
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})

	if turn.Error != "" {
		t.Fatal("search succeeded; Error must stay empty")
	}
	// The model is dialed after the sources are returned, so the start failure
	// arrives as a stream error rather than a synchronous GenerateError.
	if !turn.Streaming || turn.ID == "" || turn.GenerateError != "" || len(turn.Citations) != 1 {
		t.Fatalf("expected a streaming turn that carries its sources, got %+v", turn)
	}
	text, kind := drain(t, d, turn)
	if kind != EventError || text != "" {
		t.Fatalf("start failure must end the stream with an error event, got %q (%v)", text, kind)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	if h.turns()[0].GenerateError == "" || h.turns()[0].HasAnswer {
		t.Fatalf("failed start must persist a generate-stage error, got %+v", h.turns()[0])
	}
}

func TestStartTurnReturnsSourcesBeforeTheModelAnswers(t *testing.T) {
	h := &fakeHistory{}
	gen := &fakeGenerator{tokens: []string{"Answer [1]."}, gate: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md", Text: "evidence"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})

	returned := make(chan Turn, 1)
	go func() { returned <- d.StartTurn(context.Background(), Request{Query: "q", Generate: true}) }()
	var turn Turn
	select {
	case turn = <-returned:
	case <-time.After(time.Second):
		t.Fatal("StartTurn waited for the model dial")
	}
	if !turn.Streaming || turn.ID == "" || len(turn.Citations) != 1 || turn.Prompt == "" {
		t.Fatalf("sources and stream must be available while the model loads: %+v", turn)
	}
	if len(h.turns()) != 0 {
		t.Fatal("nothing persists until the supervisor finishes")
	}

	close(gen.gate)
	text, kind := drain(t, d, turn)
	if text != "Answer [1]." || kind != EventDone {
		t.Fatalf("answer after the dial completes: %q (%v)", text, kind)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
}

func TestCancelTurnDuringModelDialEndsWithoutAnError(t *testing.T) {
	h := &fakeHistory{}
	gen := &fakeGenerator{gate: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})
	awaitPrompt(t, gen)

	if !d.CancelTurn(turn.ID) {
		t.Fatal("CancelTurn must find a turn whose model is still loading")
	}
	text, kind := drain(t, d, turn)
	if text != "" || kind != EventDone {
		t.Fatalf("cancel before the first token must end as done, got %q (%v)", text, kind)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	if saved := h.turns()[0]; saved.GenerateError != "" || saved.Answer != "" {
		t.Fatalf("cancellation is not a provider failure: %+v", saved)
	}
}

func TestDrainCancelsGenerationStillDialingTheModel(t *testing.T) {
	h := &fakeHistory{}
	gen := &fakeGenerator{gate: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})
	if !turn.Streaming {
		t.Fatalf("expected active generation, got %+v", turn)
	}
	awaitPrompt(t, gen)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := d.Drain(ctx); err != nil {
		t.Fatalf("Drain must cancel and wait for a dialing supervisor: %v", err)
	}
	if len(h.turns()) != 1 {
		t.Fatalf("drained turn was not persisted: %d turns", len(h.turns()))
	}
}

func TestStartTurnGenerateIgnoredWithoutGenerator(t *testing.T) {
	d := NewDependencies(DependenciesConfig{
		Searcher: &fakeSearcher{chunks: []search.Chunk{{}}},
		Log:      testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})

	if turn.GenerateError != "" || turn.Streaming {
		t.Fatal("nil generator must silently skip generation")
	}
}

func TestPersistTurnCapturesShape(t *testing.T) {
	h := &fakeHistory{}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md", Header: "H", LineStart: 3, Score: 0.9, Text: "t", WindowText: "w", SourceSHA: "sha"}}},
		Generator: &fakeGenerator{prompt: "P", tokens: []string{"A"}},
		History:   h,
		Model:     "test-model",
		Log:       testLogger(),
	})

	req := Request{Query: "what?", TopK: 7, Generate: true, AttachedFiles: []string{"x.md"}}
	turn := d.StartTurn(context.Background(), req)
	drain(t, d, turn)
	waitFor(t, func() bool { return len(h.turns()) == 1 })

	appended := h.turns()[0]
	if appended.Query != "what?" || appended.TopK != 7 || appended.Model != "test-model" ||
		!appended.Generate || !appended.HasAnswer || appended.Answer != "A" ||
		len(appended.AttachedFiles) != 1 || appended.Count != 1 {
		t.Fatalf("turn shape wrong: %+v", appended)
	}
	if len(appended.Results) != 1 || appended.Results[0].Text != "w" || appended.Results[0].SourceSHA != "sha" {
		t.Fatalf("result snapshot wrong: %+v", appended.Results)
	}
}

func TestStartTurnRewritesFollowUpAgainstPriorTurns(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{
		{Query: "what is the derivative of x^n?"},
		{Query: "and of sin(x)?", Answer: "cos(x)"},
	}}
	searcher := &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}}
	gen := &fakeGenerator{prompt: "P", tokens: []string{"A"}}
	rw := &fakeRewriter{rewritten: "what is the derivative of cos(x)?"}
	d := NewDependencies(DependenciesConfig{
		Searcher:  searcher,
		Generator: gen,
		History:   h,
		Rewriter:  rw,
		Log:       testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "what about the second one?", SessionID: "s1", Generate: true})

	if rw.called != 1 {
		t.Fatalf("rewriter must be called once for a follow-up with prior turns, called=%d", rw.called)
	}
	if len(rw.gotTurns) != 2 || rw.gotTurns[1].Answer != "cos(x)" {
		t.Fatalf("rewriter must receive prior turns with answers, got %+v", rw.gotTurns)
	}
	if searcher.gotQuery != "what is the derivative of cos(x)?" {
		t.Fatalf("retrieval must use the rewritten query, got %q", searcher.gotQuery)
	}
	if turn.RewrittenQuery != "what is the derivative of cos(x)?" {
		t.Fatalf("the rewrite must surface on the turn for the Think trace, got %q", turn.RewrittenQuery)
	}

	// Streaming contract: nothing persists until the supervisor finishes,
	// and the persisted turn carries the raw user query.
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	if h.turns()[0].Query != "what about the second one?" {
		t.Fatalf("history must persist the raw user query, got %q", h.turns()[0].Query)
	}
	if !strings.Contains(awaitPrompt(t, gen), "what is the derivative of cos(x)?") {
		t.Fatalf("generation prompt must embed the rewritten query, got %q", awaitPrompt(t, gen))
	}
	if !strings.Contains(awaitPrompt(t, gen), "Question: what about the second one?") {
		t.Fatalf("generation must preserve the user's question as well as the retrieval rewrite, got %q", awaitPrompt(t, gen))
	}
	if strings.LastIndex(awaitPrompt(t, gen), "Question: what about the second one?") < strings.LastIndex(awaitPrompt(t, gen), "what is the derivative of cos(x)?") {
		t.Fatal("conversation references must precede the current question, so generation does not answer the prior topic")
	}
}

func TestStartTurnSkipsRewriteWithoutPriorTurns(t *testing.T) {
	h := &fakeHistory{}
	searcher := &fakeSearcher{chunks: []search.Chunk{{}}}
	rw := &fakeRewriter{rewritten: "should not be used"}
	d := NewDependencies(DependenciesConfig{
		Searcher: searcher, History: h, Rewriter: rw, Log: testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "standalone question", SessionID: "s1"})

	if rw.called != 0 {
		t.Fatal("rewriter must be skipped when the session has no prior turns")
	}
	if searcher.gotQuery != "standalone question" || turn.Error != "" {
		t.Fatalf("raw query must be searched unchanged, got %q (turn %+v)", searcher.gotQuery, turn)
	}
}

func TestStartTurnSkipsRewriteOnFirstTurnWithoutSession(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{{Query: "old"}}}
	searcher := &fakeSearcher{chunks: []search.Chunk{{}}}
	rw := &fakeRewriter{rewritten: "rewritten"}
	d := NewDependencies(DependenciesConfig{
		Searcher: searcher, History: h, Rewriter: rw, Log: testLogger(),
	})

	d.StartTurn(context.Background(), Request{Query: "first question"})

	if rw.called != 0 {
		t.Fatal("a minted first turn has no prior turns; rewriter must be skipped")
	}
	if searcher.gotQuery != "first question" {
		t.Fatalf("raw query must be searched, got %q", searcher.gotQuery)
	}
}

func TestStartTurnRewriteFailureFallsBackToRawQuery(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{{Query: "prior", Answer: "answer"}}}
	searcher := &fakeSearcher{chunks: []search.Chunk{{}}}
	rw := &fakeRewriter{err: errors.New("provider down")}
	d := NewDependencies(DependenciesConfig{
		Searcher: searcher, History: h, Rewriter: rw, Log: testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "follow-up?", SessionID: "s1"})

	if rw.called != 1 || searcher.gotQuery != "follow-up?" {
		t.Fatalf("rewrite failure must fall back to the raw query, called=%d searched=%q", rw.called, searcher.gotQuery)
	}
	if turn.Error != "" || len(turn.Chunks) != 1 || turn.RewrittenQuery != "" {
		t.Fatalf("fallback must not surface an error or a rewrite, got %+v", turn)
	}
}

func TestStartTurnRewriteSkippedWithoutRewriter(t *testing.T) {
	h := &fakeHistory{priorTurns: []history.Turn{{Query: "prior"}}}
	searcher := &fakeSearcher{chunks: []search.Chunk{{}}}
	d := NewDependencies(DependenciesConfig{
		Searcher: searcher, History: h, Log: testLogger(),
	})

	d.StartTurn(context.Background(), Request{Query: "follow-up?", SessionID: "s1"})

	if searcher.gotQuery != "follow-up?" {
		t.Fatalf("nil rewriter must search the raw query, got %q", searcher.gotQuery)
	}
}

func TestStartTurnRewriteTurnsCapped(t *testing.T) {
	var prior []history.Turn
	for range 10 {
		prior = append(prior, history.Turn{Query: "q"})
	}
	h := &fakeHistory{priorTurns: prior}
	rw := &fakeRewriter{rewritten: "rewritten"}
	d := NewDependencies(DependenciesConfig{
		Searcher: &fakeSearcher{chunks: []search.Chunk{{}}}, History: h, Rewriter: rw, Log: testLogger(),
	})

	d.StartTurn(context.Background(), Request{Query: "follow-up?", SessionID: "s1"})

	if len(rw.gotTurns) != defaultRewriteTurns {
		t.Fatalf("rewriter must see at most %d turns, got %d", defaultRewriteTurns, len(rw.gotTurns))
	}
}

func TestSubscribeUnknownTurnID(t *testing.T) {
	d := NewDependencies(DependenciesConfig{Searcher: &fakeSearcher{}, Log: testLogger()})

	if _, _, ok := d.Subscribe(context.Background(), "nope", 0); ok {
		t.Fatal("unknown turn id must not subscribe")
	}
	if d.CancelTurn("nope") {
		t.Fatal("CancelTurn on unknown id must return false")
	}
}

// awaitPrompt waits for the supervisor goroutine to dial the generator and
// returns the prompt it received.
func awaitPrompt(t *testing.T, g *fakeGenerator) string {
	t.Helper()
	var prompt string
	waitFor(t, func() bool { prompt = g.received(); return prompt != "" })
	return prompt
}

// blockingGenerator emits one token, then holds the stream open until its
// context is cancelled — a stand-in for a long hosted generation.
type blockingGenerator struct {
	started chan struct{}
}

func (b *blockingGenerator) Generate(ctx context.Context, prompt string) (<-chan generation.Event, error) {
	close(b.started)
	ch := make(chan generation.Event)
	go func() {
		ch <- generation.Event{Kind: generation.EventToken, Text: "partial "}
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

func TestCancelTurnPersistsPartialAnswer(t *testing.T) {
	h := &fakeHistory{}
	gen := &blockingGenerator{started: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})
	if !turn.Streaming {
		t.Fatalf("expected a streaming turn, got %+v", turn)
	}
	<-gen.started

	events, cancel, ok := d.Subscribe(context.Background(), turn.ID, 0)
	if !ok {
		t.Fatal("expected a live event stream")
	}
	defer cancel()
	first := <-events
	if first.Kind != EventToken || first.Text != "partial " {
		t.Fatalf("expected the first token before cancelling, got %+v", first)
	}

	if !d.CancelTurn(turn.ID) {
		t.Fatal("CancelTurn must find a live turn")
	}

	var text strings.Builder
	kind := EventDone
	for ev := range events {
		switch ev.Kind {
		case EventToken:
			text.WriteString(ev.Text)
		case EventError, EventDone:
			kind = ev.Kind
		}
	}
	if kind != EventDone || text.String() != "" {
		t.Fatalf("cancellation must end the stream as done with no further tokens, got %q (%v)", text.String(), kind)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	appended := h.turns()[0]
	if !appended.HasAnswer || appended.Answer != "partial " {
		t.Fatalf("cancelled turn must persist the partial answer, got %+v", appended)
	}
}

func TestDrainWaitsForDetachedHistoryPersistence(t *testing.T) {
	h := &blockingAppendHistory{
		fakeHistory: &fakeHistory{},
		started:     make(chan struct{}),
		release:     make(chan struct{}),
	}
	d := NewDependencies(DependenciesConfig{
		Searcher: &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		History:  h,
		Log:      testLogger(),
	})

	d.StartTurn(context.Background(), Request{Query: "q"})
	select {
	case <-h.started:
	case <-time.After(time.Second):
		t.Fatal("detached history write did not start")
	}

	drained := make(chan error, 1)
	go func() { drained <- d.Drain(context.Background()) }()
	select {
	case err := <-drained:
		t.Fatalf("Drain returned before the history write finished: %v", err)
	case <-time.After(25 * time.Millisecond):
	}

	close(h.release)
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("Drain returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Drain did not wait for the detached history write")
	}
	if len(h.turns()) != 1 {
		t.Fatalf("drained history write was not persisted: %d turns", len(h.turns()))
	}
}

func TestDrainCancelsGenerationAndWaitsForPersistence(t *testing.T) {
	h := &fakeHistory{}
	gen := &blockingGenerator{started: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})

	turn := d.StartTurn(context.Background(), Request{Query: "q", Generate: true})
	if !turn.Streaming {
		t.Fatalf("expected active generation, got %+v", turn)
	}
	<-gen.started

	if err := d.Drain(context.Background()); err != nil {
		t.Fatalf("Drain returned error: %v", err)
	}
	appended := h.turns()
	if len(appended) != 1 || appended[0].Answer != "partial " || !appended[0].HasAnswer {
		t.Fatalf("Drain did not persist the cancelled generation: %+v", appended)
	}
}

func TestEditInvalidatesActiveGenerationPersistence(t *testing.T) {
	h := &fakeHistory{}
	gen := &blockingGenerator{started: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})
	old := d.StartTurn(context.Background(), Request{
		Query:     "old",
		SessionID: "session-1",
		Generate:  true,
	})
	if !old.Streaming {
		t.Fatalf("expected the original turn to stream, got %+v", old)
	}
	<-gen.started

	replacement := d.StartTurn(context.Background(), Request{
		Query:        "edited",
		SessionID:    "session-1",
		Edit:         true,
		EditSequence: 0,
		Generate:     false,
	})
	if replacement.Error != "" {
		t.Fatalf("edit failed: %+v", replacement)
	}
	waitFor(t, func() bool { return len(h.turns()) == 1 })
	if got := h.turns()[0].Query; got != "edited" {
		t.Fatalf("invalidated generation must not reappear after edit, got %q", got)
	}

	if _, kind := drain(t, d, old); kind != EventDone {
		t.Fatalf("cancelled generation must finish cleanly after edit, got %v", kind)
	}
	if got := len(h.turns()); got != 1 {
		t.Fatalf("edited session must contain only the replacement, got %d turns", got)
	}
}

func TestDeleteAllInvalidatesActiveGenerationPersistence(t *testing.T) {
	h := &fakeHistory{}
	gen := &blockingGenerator{started: make(chan struct{})}
	d := NewDependencies(DependenciesConfig{
		Searcher:  &fakeSearcher{chunks: []search.Chunk{{FilePath: "a.md"}}},
		Generator: gen,
		History:   h,
		Log:       testLogger(),
	})
	turn := d.StartTurn(context.Background(), Request{
		Query:     "question",
		SessionID: "session-1",
		Generate:  true,
	})
	if !turn.Streaming {
		t.Fatalf("expected the turn to stream, got %+v", turn)
	}
	<-gen.started

	if err := d.DeleteAllSessions(context.Background()); err != nil {
		t.Fatalf("DeleteAllSessions: %v", err)
	}
	if _, kind := drain(t, d, turn); kind != EventDone {
		t.Fatalf("deleted generation must finish cleanly, got %v", kind)
	}
	if got := len(h.turns()); got != 0 {
		t.Fatalf("delete-all must prevent the finished generation from reappearing, got %d turns", got)
	}
	if h.deleteAllCalls != 1 {
		t.Fatalf("DeleteAllSessions calls = %d, want 1", h.deleteAllCalls)
	}
}
