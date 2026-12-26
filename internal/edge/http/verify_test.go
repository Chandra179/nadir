package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nadir/internal/core/conversation/history"
	"nadir/internal/providers/memory"
)

func TestVerifyOnlySavedVersion(t *testing.T) {
	h := &memory.History{}
	turn := history.Turn{Query: "q", Answer: "A [1].", Citations: []history.Citation{{Number: 1, FilePath: "a", SourceSHA: "v1", Text: "A"}}}
	if err := h.AppendTurn(t.Context(), "s", turn, "title"); err != nil {
		t.Fatal(err)
	}
	sha := "v1"
	calls := 0
	d := NewDependencies(DependenciesConfig{History: h, DocumentVersions: func(context.Context) (map[string]string, error) { return map[string]string{"a": sha}, nil }, Verification: func(context.Context, string) (string, error) {
		calls++
		return `[{"id":1,"status":"supported","reason":"exact","source":1,"quote":"A"}]`, nil
	}})
	mux := NewRouter(http.NewServeMux(), d)
	run := func(body string, code int, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", RouteVerifyClaims, strings.NewReader(body)))
		if w.Code != code || !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	const body = `{"session_id":"s","query":"q","answer":"A [1]."}`
	run(body, 200, "supported")
	run(strings.Replace(body, "A ", "B ", 1), 404, "")
	run(strings.Replace(body, `"s"`, `"other"`, 1), 404, "")
	run(body+body, 400, "")
	sha = "v2"
	run(body, 200, "uncertain")
	turn.Citations = nil
	if err := h.AppendTurn(t.Context(), "s", turn, "title"); err != nil {
		t.Fatal(err)
	}
	run(body, 409, "")
	if err := h.TruncateSession(t.Context(), "s", 0); err != nil {
		t.Fatal(err)
	}
	run(body, 404, "")
	if calls != 1 {
		t.Fatal(calls)
	}
}
