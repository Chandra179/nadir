package verification

import (
	"context"
	"nadir/internal/core/conversation/history"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	turn := history.Turn{Answer: "A. [1] B [1, 2][1]. C [2]. D [1]. E. F [3]. 未知 [9]。", Citations: []history.Citation{
		{Number: 1, FilePath: "a", SourceSHA: "1", Text: "15 minutes"},
		{Number: 2, FilePath: "b", SourceSHA: "2", Text: "30 minutes"},
		{Number: 3, FilePath: "a", SourceSHA: "old", Text: "secret"},
	}}
	versions := map[string]string{"a": "1", "b": "2"}
	calls := 0
	claims := Check(t.Context(), turn, versions, func(_ context.Context, input string) (string, error) {
		calls++
		if strings.Contains(input, "secret") {
			t.Fatal(input)
		}
		return `[{"id":1,"status":"supported","source":1,"quote":"\"15 minutes\"","reason":"yes"},
  {"id":2,"status":"conflict","source":2,"quote":"30 minutes","reason":"differs"},
  {"id":3,"status":"unsupported","reason":"absent"},
  {"id":4,"status":"supported","source":1,"quote":"fabricated","reason":"bad"},
  {"id":5,"status":"supported","source":1,"quote":"15 minutes","reason":"bad"}]`, nil
	})
	want := []string{"supported", "conflict", "unsupported", "uncertain", "uncited", "uncertain", "uncertain"}
	if calls != 1 || len(claims) != len(want) || len(claims[1].Citations) != 2 {
		t.Fatal(claims)
	}
	for i, c := range claims {
		if c.Status != want[i] {
			t.Fatal(c)
		}
	}
}
func TestNoFalseSupport(t *testing.T) {
	turn := history.Turn{Answer: "15 minutes [1].", Citations: []history.Citation{{Number: 1, FilePath: "a", SourceSHA: "1", Text: "15 minutes"}}}
	for _, raw := range []string{"oops", "[]", `[{"id":1,"status":"supported","reason":"true","source":1,"quote":"15 minutes"},{"id":1}]`} {
		got := Check(t.Context(), turn, map[string]string{"a": "1"}, func(context.Context, string) (string, error) { return raw, nil })
		if got[0].Status != "uncertain" {
			t.Fatal(got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	Check(ctx, turn, map[string]string{"a": "1"}, func(context.Context, string) (string, error) { t.Fatal("cancelled"); return "", nil })
}
