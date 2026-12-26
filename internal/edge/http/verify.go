package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"nadir/internal/core/conversation/verification"
	"nadir/internal/edge/http/respond"
)

func (d *dependencies) VerifyClaims(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(code int, msg string) { respond.JSON(w, code, map[string]string{"error": msg}) }
	var req struct {
		Session string `json:"session_id"`
		Query   string `json:"query"`
		Answer  string `json:"answer"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Session == "" || req.Query == "" || strings.TrimSpace(req.Answer) == "" {
		fail(400, "Expected a saved session, question and answer.")
		return
	}
	if d.historyReader == nil || d.documentVersions == nil || d.verification == nil {
		fail(503, "Verification unavailable.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	turns, err := d.historyReader.ListTurns(ctx, req.Session)
	if err != nil {
		fail(404, "Saved session unavailable.")
		return
	}
	match := -1
	for i, t := range turns {
		if t.Failed || t.Error != "" || t.GenerateError != "" || t.Query != req.Query || strings.TrimSpace(t.Answer) != strings.TrimSpace(req.Answer) {
			continue
		}
		if match >= 0 && !slices.Equal(t.Citations, turns[match].Citations) {
			fail(409, "Multiple saved answers match different evidence. Check the individual sources.")
			return
		}
		match = i
	}
	if match < 0 {
		fail(404, "Saved answer unavailable. Try again after the turn finishes saving.")
		return
	}
	versions, err := d.documentVersions(ctx)
	if err != nil {
		fail(503, "Document inventory unavailable.")
		return
	}
	claims := verification.Check(ctx, turns[match], versions, d.verification)
	respond.JSON(w, 200, map[string]any{"claims": claims})
}
