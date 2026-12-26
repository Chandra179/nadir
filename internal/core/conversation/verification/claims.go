// Package verification checks saved answer sentences against versioned evidence.
package verification

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nadir/internal/core/conversation/history"
)

type Judge func(context.Context, string) (string, error)

type Claim struct {
	ID        int    `json:"id"`
	Text      string `json:"text"`
	Citations []int  `json:"citations"`
	Status    string `json:"status,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

var marker = regexp.MustCompile(`\[\s*[0-9]+(?:\s*,\s*[0-9]+)*\s*\]`)
var boundary = regexp.MustCompile(`[.!?][ \t]+|[。？！]|\n+`)
var trailing = regexp.MustCompile(`^(?:\[\s*[0-9]+(?:\s*,\s*[0-9]+)*\s*\][ \t]*)+`)

// Attach a citation immediately following punctuation to the preceding sentence.
func split(answer string) []Claim {
	out := []Claim{}
	for len(answer) > 0 {
		end := len(answer)
		if m := boundary.FindStringIndex(answer); m != nil {
			end = m[1]
			if more := trailing.FindStringIndex(answer[end:]); more != nil {
				end += more[1]
			}
		}
		part := answer[:end]
		answer = answer[end:]
		text := strings.TrimSpace(marker.ReplaceAllString(part, ""))
		if strings.Trim(text, " *#-.\t") == "" {
			continue
		}
		text = strings.ReplaceAll(text, " .", ".")
		c := Claim{ID: len(out) + 1, Text: text, Citations: []int{}}
		for _, m := range marker.FindAllString(part, -1) {
			for _, n := range strings.Split(strings.Trim(m, "[]"), ",") {
				id, _ := strconv.Atoi(strings.TrimSpace(n))
				if !slices.Contains(c.Citations, id) {
					c.Citations = append(c.Citations, id)
				}
			}
		}
		out = append(out, c)
	}
	return out
}

type passage struct {
	File    string `json:"file"`
	Section string `json:"section"`
	Text    string `json:"text"`
}

type verdict struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Source int    `json:"source"`
	Quote  string `json:"quote"`
}

// Preserve words, punctuation and numbers when providers use nonbreaking
// spaces or a nonbreaking hyphen for display.
func plain(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "‑", "-")), " ")
}

// Check issues at most one model request. Only the server's saved passages can
// enter the prompt. Never accept a positive result without a matching quotation.
func Check(ctx context.Context, t history.Turn, versions map[string]string, judge Judge) []Claim {
	claims := split(t.Answer)
	sources := map[int]passage{}
	for _, c := range t.Citations {
		if c.SourceSHA != "" && versions[c.FilePath] == c.SourceSHA && strings.TrimSpace(c.Text) != "" {
			sources[c.Number] = passage{c.FilePath, c.Header, c.Text}
		}
	}
	input := struct {
		Claims  []Claim         `json:"claims"`
		Sources map[int]passage `json:"sources"`
	}{Sources: map[int]passage{}}
	for i := range claims {
		c := &claims[i]
		if len(c.Citations) == 0 {
			c.Status, c.Reason = "uncited", "No inline citation."
			continue
		}
		for _, id := range c.Citations {
			if _, ok := sources[id]; !ok {
				c.Status, c.Reason = "uncertain", "Citation missing or document version no longer available."
				break
			}
		}
		if c.Status != "" {
			continue
		}
		if len(input.Claims) < 32 {
			input.Claims = append(input.Claims, *c)
			for _, id := range c.Citations {
				input.Sources[id] = sources[id]
			}
		}
		c.Status, c.Reason = "uncertain", "The verifier could not confirm this statement. Review the cited text."
	}
	if len(input.Claims) == 0 || judge == nil || ctx.Err() != nil {
		return claims
	}
	payload, err := json.Marshal(input)
	if err != nil || len(payload) > 96<<10 {
		return claims
	}
	raw, err := judge(ctx, string(payload))
	if err != nil || ctx.Err() != nil {
		return claims
	}
	var results []verdict
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &results) != nil {
		return claims
	}
	byID := map[int]verdict{}
	for _, v := range results {
		if _, dup := byID[v.ID]; dup {
			return claims
		}
		byID[v.ID] = v
	}
	for _, candidate := range input.Claims {
		v, ok := byID[candidate.ID]
		if !ok || strings.TrimSpace(v.Reason) == "" || len(v.Reason) > 1024 {
			continue
		}
		switch v.Status {
		case "supported", "conflict":
			// Some providers include typographic quotation marks inside the JSON string.
			v.Quote = strings.TrimSpace(v.Quote)
			if len(v.Quote) >= 2 && strings.HasPrefix(v.Quote, `"`) && strings.HasSuffix(v.Quote, `"`) {
				v.Quote = v.Quote[1 : len(v.Quote)-1]
			} else if strings.HasPrefix(v.Quote, "“") && strings.HasSuffix(v.Quote, "”") {
				v.Quote = strings.TrimSuffix(strings.TrimPrefix(v.Quote, "“"), "”")
			}
			if !slices.Contains(candidate.Citations, v.Source) || strings.TrimSpace(v.Quote) == "" || !strings.Contains(plain(sources[v.Source].Text), plain(v.Quote)) {
				continue
			}
		case "unsupported", "uncertain":
		default:
			continue
		}
		c := &claims[v.ID-1]
		c.Status, c.Reason = v.Status, v.Reason
	}
	return claims
}
