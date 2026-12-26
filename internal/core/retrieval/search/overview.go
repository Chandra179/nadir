package search

import (
	"context"
	"regexp"
	"strings"
)

// documentOpenings supplements hybrid search with an independent, bounded
// lookup of early section starts, even if none matched the query terms.
type documentOpenings interface {
	DocumentOpenings(ctx context.Context, filter *Filter, maxLine, limit int) ([]SearchCandidate, error)
}

const (
	documentSubject = `(?:(?:the|this|that|these|my|our|uploaded|attached|entire|whole) )*(?:docs?|documents?|papers?|files?|reports?|articles?|pdfs?|books?|handbooks?|[\w-]+\.(?:pdf|md|txt))\b`
	summaryRequest  = `(?:summari[sz]e|summary of|overview of|main (?:idea|topic|purpose) of|describe)`
)

var (
	normalizeApostrophe = strings.NewReplacer("’", "", "'", "")
	overviewIntent      = regexp.MustCompile(`\b(?:what(?: is| are|s)? ` + `(?:` + documentSubject + `|it|this|these|that) (?:all )?about|` + summaryRequest + ` ` + `(?:` + documentSubject + `|(?:it|this|these|that)[ .!?]*$))`)
	overviewHeading     = regexp.MustCompile(`(?i)\b(introduction|overview|contributions?|conclusions?|summary)\b`)
	primaryHeading      = regexp.MustCompile(`(?i)\b(abstract|executive summary)\b`)
	bibliography        = regexp.MustCompile(`(?i)^(?:[0-9.]+\s+)?(?:references|bibliography|works cited|acknowledg[e]?ments?)\b`)
	asksBibliography    = regexp.MustCompile(`(?i)\b(?:references?|bibliography|works cited|acknowledg[e]?ments?|cited|citations?|cites?)\b`)
)

// RequestsBibliography distinguishes searching a reference list from
// asking for inline citations in the answer.
func RequestsBibliography(query string) bool {
	q := strings.ToLower(query)
	q = strings.ReplaceAll(q, "with citations", "")
	q = strings.ReplaceAll(q, "with inline citations", "")
	q = strings.ReplaceAll(q, "with references", "")
	return asksBibliography.MatchString(q)
}

// IsOverview recognizes requests about a document as a whole. Specific
// section summaries and ordinary factual questions retain topical ranking.
func IsOverview(query string) bool {
	q := strings.Join(strings.Fields(strings.ToLower(normalizeApostrophe.Replace(query))), " ")
	if RequestsBibliography(q) || strings.Contains(q, ":") {
		return false
	}
	switch strings.Trim(q, " .!?") {
	case "summarize", "summarise", "summary", "overview", "give me an overview", "give me a summary", "tl;dr", "tldr":
		return true
	}
	return overviewIntent.MatchString(q)
}

// Keep one primary passage from each file first. Prefer the paper's
// own abstract to individual subsection overviews, even when a subsection
// scores more highly for a generic query.
func rankSections(chunks []SearchCandidate, query string) {
	if RequestsBibliography(query) {
		return
	}
	overview := IsOverview(query)
	var primary, sections, other, references []SearchCandidate
	for _, c := range chunks {
		heading := c.Header
		if heading == "" {
			heading = c.SectionPath
		}
		parts := strings.Split(heading, " > ")
		last := parts[len(parts)-1]
		isReference := false
		for _, part := range parts {
			if bibliography.MatchString(strings.TrimSpace(part)) {
				isReference = true
				break
			}
		}
		switch {
		case isReference:
			references = append(references, c)
		case overview && primaryHeading.MatchString(last):
			primary = append(primary, c)
		case overview && (overviewHeading.MatchString(last) || (c.ChunkIndex == 0 && c.LineStart > 0 && c.LineStart <= 6)):
			sections = append(sections, c)
		default:
			other = append(other, c)
		}
	}
	out := chunks[:0]
	seen := map[string]bool{}
	var extra []SearchCandidate
	for _, c := range append(primary, sections...) {
		if seen[c.FilePath] {
			extra = append(extra, c)
			continue
		}
		seen[c.FilePath] = true
		out = append(out, c)
	}
	out = append(out, extra...)
	out = append(out, other...)
	copy(chunks[len(out):], references)
}
