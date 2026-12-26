package indexing

import (
	"nadir/internal/core/documents/chunking"
	"strings"
)

// These cues are search metadata only. Never put them in source text or
// citations. Generate them once at ingestion without an inference request.
func documentTitle(text string) string {
	for len(text) > 0 {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || (strings.HasPrefix(line, "<!-- Page ") && strings.HasSuffix(line, " -->")) {
			continue
		}
		if !strings.HasPrefix(line, "# ") {
			return ""
		}
		return clampRunes(strings.TrimSpace(line[2:]), 160)
	}
	return ""
}

func structuralText(title string, c chunking.Chunk, base string) string {
	var cues []string
	if title != "" && !strings.Contains(base, title) {
		cues = append(cues, "Document: "+title)
	}
	if c.SectionPath != "" && c.SectionPath != c.Header && !strings.Contains(base, c.SectionPath) {
		cues = append(cues, "Section: "+clampRunes(c.SectionPath, 200))
	}
	if c.ChunkIndex == 0 {
		switch strings.ToLower(strings.TrimLeft(c.Header, "0123456789. ")) {
		case "abstract", "introduction", "executive summary", "overview", "conclusion", "conclusions", "contributions":
			cues = append(cues, "Document overview and main topic")
		case "references", "bibliography", "works cited":
			cues = append(cues, "Bibliography of cited works")
		}
	}
	if len(cues) == 0 {
		return base
	}
	return strings.Join(cues, "\n") + "\n" + base
}
