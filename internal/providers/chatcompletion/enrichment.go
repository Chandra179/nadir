package chatcompletion

import (
	"context"
	"fmt"
	"strings"
)

const contextualSystemPrompt = `You write document context lines. Given an excerpt of a document and one chunk from it, write ONE short sentence (<30 words) situating the chunk: which document/topic it belongs to and any key entities or terms needed to understand it out of order. Reply ONLY with the sentence itself — no preamble, no quotes.`

func (d *Client) ContextualIntro(ctx context.Context, documentExcerpt, chunkText string) (string, error) {
	prompt := fmt.Sprintf("Document excerpt:\n%s\n\nChunk:\n%s", documentExcerpt, chunkText)
	out, err := d.complete(ctx, contextualSystemPrompt, prompt, 0.2)
	if err != nil {
		return "", err
	}
	intro := strings.TrimSpace(stripFences(out))
	intro = strings.Trim(intro, "\"“”'")
	intro = strings.Join(strings.Fields(intro), " ")
	if intro == "" {
		return "", fmt.Errorf("enrichment: empty contextual intro from model output")
	}
	return intro, nil
}

func stripFences(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}
