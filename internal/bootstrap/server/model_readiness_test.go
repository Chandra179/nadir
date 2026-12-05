package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nadir/internal/bootstrap/readiness"
	"nadir/internal/providers/chatcompletion"
)

func TestReadinessUsesHostedCatalogWithoutInference(t *testing.T) {
	calls := make(chan string, 3)
	endpoint := func(model string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" {
				t.Errorf("unexpected readiness request: %s %s", r.Method, r.URL.Path)
			}
			calls <- model
			fmt.Fprintf(w, `{"data":[{"id":%q}]}`, model)
		}))
	}
	generator := endpoint("answers")
	defer generator.Close()
	rewriter := endpoint("another-model")
	defer rewriter.Close()
	gen := chatcompletion.New(generator.URL+"/v1", "test-key", "answers", time.Second, 512)
	rw := chatcompletion.New(rewriter.URL+"/v1", "test-key", "followups", time.Second, 128)
	deps := []readiness.Dependency{
		{Name: "generator", Probe: hostedModel("answers", "", gen.Check)},
		{Name: "rewriter", Probe: hostedModel("followups", "", rw.Check)},
	}
	report := readiness.NewDependencies(readiness.DependenciesConfig{Dependencies: deps}).Check(context.Background())
	if report.Ready || !report.Checks["generator"].Ready || report.Checks["generator"].Model != "answers" ||
		!strings.Contains(report.Checks["rewriter"].Error, "followups") || len(calls) != 2 {
		t.Fatalf("unexpected hosted readiness report: %+v", report)
	}
	<-calls
	<-calls
	deps[1].Disabled = true
	report = readiness.NewDependencies(readiness.DependenciesConfig{Dependencies: deps}).Check(context.Background())
	if !report.Ready || len(calls) != 1 || <-calls != "answers" {
		t.Fatalf("disabled role was probed: %+v", report)
	}
}
