package chat

import (
	"context"
	"slices"
	"strings"

	"nadir/internal/core/conversation/history"
	"nadir/internal/core/retrieval/search"
)

// A challenge is about an earlier claim, not a standalone search string.
// Keep history out of the evidence until its document version is confirmed.
type followup struct {
	verify          bool
	question, claim string
	files           []string
	citations       []history.Citation
}

// Leave most of the grounded prompt available for current evidence.
// Search rewrites and independent probes use smaller embedding budgets.
func (d *dependencies) referenceBudget() int {
	window := d.contextWindowTokens
	if window <= 0 {
		window = 4096
	}
	return max(64, (window-d.reservedOutputTokens)/8)
}

func challenge(query string) bool {
	q := strings.TrimPrefix(normalizedReferenceWords(query), "please ")
	switch strings.TrimSuffix(q, " please") {
	case "you sure", "are you sure", "are you sure about that", "really", "is that correct", "is that true", "is this correct", "verify that", "verify this", "can you verify that", "check again", "double check", "double check that", "where does it say that", "where does it say this", "can you prove it", "prove it", "did you hallucinate that", "that doesn t sound right", "that sounds wrong", "that s wrong", "source", "sources":
		return true
	}
	return false
}

func implicitFollowup(q string) bool {
	switch q {
	case "tell me more", "explain more", "why", "go on", "summarize it", "summarise it":
		return true
	}
	for _, prefix := range []string{"what about ", "how about ", "what is its ", "what are its ", "and its ", "how is it ", "how does it ", "what does it ", "what is it ", "what s its "} {
		if strings.HasPrefix(q, prefix) {
			return true
		}
	}
	return false
}

func resolveFollowup(req Request, h history.Turn) followup {
	if h.Failed || h.GenerateError != "" || h.Error != "" || len(h.Citations) == 0 || h.Answer == "" {
		return followup{}
	}
	verify := challenge(req.Query)
	q := normalizedReferenceWords(req.Query)
	if !verify && !needsTurnReference(req.Query, h) && !implicitFollowup(q) {
		return followup{}
	}
	question := h.Query
	if h.RewrittenQuery != "" && !search.IsOverview(question) {
		question = h.RewrittenQuery
	}
	f := followup{verify: verify, question: question, claim: truncateToTokens(referenceAnswer(h), 512)}
	// An explicit new filter or attachment always supersedes prior scope.
	if req.Filter != nil || len(req.AttachedFiles) > 0 {
		return f
	}
	f.files = slices.Clone(h.AttachedFiles)
	used := citedNumbers(h)
	for _, c := range h.Citations {
		if len(used) != 0 && !used[c.Number] {
			continue
		}
		if len(h.AttachedFiles) == 0 && c.FilePath != "" && !slices.Contains(f.files, c.FilePath) {
			f.files = append(f.files, c.FilePath)
		}
		if c.SourceSHA != "" && c.Text != "" && len(f.citations) < 3 {
			f.citations = append(f.citations, c)
		}
	}
	return f
}

// Preserve the raw turn for history and expose the resolved verification
// task as the final question, after the reference-only exchange.
func (f followup) groundedRequest(req Request) Request {
	if f.verify {
		req.Query += "\nCheck whether the previous answer was accurate. Original question: " + f.question +
			"\nStart with a verdict on the main claim of the previous answer. If it identified the wrong main subject, the verdict is incorrect even if the document mentions that subject elsewhere. Do not attribute your corrected answer to the prior response. Then explicitly confirm or correct its main claim in two or three sentences with inline citations. Compare against the primary passages independently. If the evidence is incomplete, name the exact claim you cannot verify and explain why."
	} else if search.IsOverview(req.Query) {
		req.Query += "\nState the main subject first. Include the supporting passage number in square brackets after each factual sentence, starting with the first sentence. Keep the summary brief unless more detail is requested. Do not infer that one system builds on another from a comparison or citation."
	}
	return req
}

func (f followup) instructions(query string) string {
	var s string
	if search.IsOverview(query) {
		s += "\nDescribe the document's main subject, purpose and key contributions using the title, abstract, introduction, overview and conclusions when present. Distinguish the central topic from related work. Cite the primary passage inline immediately after stating the main subject. A bibliography entry alone cannot establish the subject."
	}
	if f.verify {
		s += "\nRecheck the previous answer against the current passages. Treat it as a claim to test. State whether the evidence supports it, contradicts it, or is insufficient. Correct mistakes explicitly and cite the current evidence. If uncertain, say exactly what could not be verified."
	}
	return s
}

func (d *dependencies) retrieve(ctx context.Context, req Request, query string, f followup) (search.Result, error) {
	files := req.AttachedFiles
	if len(files) == 0 {
		files = f.files
	}
	filter := req.Filter
	if len(files) > 0 {
		var scoped search.Filter
		if filter != nil {
			scoped = *filter
		}
		scoped.AttachedFiles = files
		filter = &scoped
	}
	request := search.Request{Query: query, TopK: req.TopK, Filter: filter, SkipCache: req.SkipCache || f.verify || len(f.citations) > 0}
	result, err := d.searcher.Query(ctx, request)
	if err != nil {
		return result, err
	}
	scoped := func(chunks []search.Chunk) []search.Chunk {
		if len(files) == 0 {
			return chunks
		}
		var kept []search.Chunk
		for _, c := range chunks {
			if slices.Contains(files, c.FilePath) {
				kept = append(kept, c)
			}
		}
		return kept
	}
	result.Chunks = scoped(result.Chunks)
	if !req.Generate {
		return result, nil
	}

	// One independent probe at most. An optional probe failure must not
	// discard usable results, but cancellation always stops the turn.
	var extra []search.Chunk
	weak := !search.RequestsBibliography(query) && weakEvidence(result.Chunks)
	if f.verify || (weak && (len(result.Chunks) > 0 || search.IsOverview(query) || len(files) > 0)) {
		retry := query + " introduction overview key findings conclusions"
		if f.verify && f.claim != "" {
			retry = f.claim + " supporting evidence limitations"
		}
		request.Query, request.SkipCache = retry, true
		more, err := d.searcher.Query(ctx, request)
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil && len(result.Chunks) == 0 {
			return result, err
		}
		if err == nil {
			extra = scoped(more.Chunks)
			result.FromCache = false
		}
	}
	if len(extra) == 0 && len(f.citations) == 0 {
		return result, nil
	}
	result.Chunks = mergeEvidence(result.Chunks, extra, f.citations, req.TopK)
	return result, nil
}

func weakEvidence(chunks []search.Chunk) bool {
	for _, c := range chunks {
		h := normalizedReferenceWords(c.Header)
		if !strings.HasSuffix(h, "references") && !strings.HasSuffix(h, "bibliography") {
			return false
		}
	}
	return true
}

// Prefer new findings to the old claim. Reserve space for previous citations
// only when this turn's fresh retrieval confirmed the same file and SHA.
func mergeEvidence(primary, extra []search.Chunk, previous []history.Citation, limit int) []search.Chunk {
	if weakEvidence(primary) && !weakEvidence(extra) {
		primary, extra = extra, primary
	}
	versions := map[string]string{}
	for _, set := range [][]search.Chunk{primary, extra} {
		for _, c := range set {
			if _, ok := versions[c.FilePath]; !ok {
				versions[c.FilePath] = c.SourceSHA
			}
		}
	}
	var retained []search.Chunk
	for _, c := range previous {
		if c.SourceSHA != "" && versions[c.FilePath] == c.SourceSHA {
			retained = append(retained, search.Chunk{FilePath: c.FilePath, SourceSHA: c.SourceSHA, Text: c.Text, Header: c.Header, LineStart: c.LineStart, ChunkIndex: c.ChunkIndex})
		}
	}
	type key struct {
		path        string
		line, index int
	}
	seen := map[key]bool{}
	var merged []search.Chunk
	for i := 0; i < max(len(primary), len(extra), len(retained)); i++ {
		for _, set := range [][]search.Chunk{primary, extra, retained} {
			if i >= len(set) {
				continue
			}
			c := set[i]
			id := key{c.FilePath, c.LineStart, c.ChunkIndex}
			if seen[id] || versions[c.FilePath] != c.SourceSHA {
				continue
			}
			seen[id] = true
			merged = append(merged, c)
			if len(merged) == limit {
				return merged
			}
		}
	}
	return merged
}
