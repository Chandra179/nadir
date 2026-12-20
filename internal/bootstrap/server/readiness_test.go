package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nadir/internal/edge/http"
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
	deps := readinessChecks{
		{Name: "generator", Probe: hostedModel("answers", "", gen.Check)},
		{Name: "rewriter", Probe: hostedModel("followups", "", rw.Check)},
	}
	report := deps.check(context.Background())
	if report.Ready || !report.Checks["generator"].Ready || report.Checks["generator"].Model != "answers" ||
		!strings.Contains(report.Checks["rewriter"].Error, "followups") || len(calls) != 2 {
		t.Fatalf("unexpected hosted readiness report: %+v", report)
	}
	<-calls
	<-calls
	deps[1].Disabled = true
	report = deps.check(context.Background())
	if !report.Ready || len(calls) != 1 || <-calls != "answers" {
		t.Fatalf("disabled role was probed: %+v", report)
	}
}

func TestCheckerReportsAllDependencies(t *testing.T) {
	checker := readinessChecks{
		{
			Name: "qdrant",
			Probe: func(context.Context) (api.ReadinessCheck, error) {
				return api.ReadinessCheck{Details: "reachable"}, nil
			},
		},
		{Name: "reranker", Disabled: true},
		{
			Name: "embedding",
			Probe: func(context.Context) (api.ReadinessCheck, error) {
				return api.ReadinessCheck{Model: "embed", Error: "model unavailable"}, errors.New("model unavailable")
			},
		},
	}

	report := checker.check(context.Background())
	if report.Ready {
		t.Fatal("report is ready despite a failed dependency")
	}
	if !report.Checks["qdrant"].Ready {
		t.Fatal("qdrant should be ready")
	}
	if !report.Checks["reranker"].Ready || report.Checks["reranker"].Details != "disabled" {
		t.Fatalf("disabled reranker check = %+v", report.Checks["reranker"])
	}
	if report.Checks["embedding"].Ready || report.Checks["embedding"].Error == "" {
		t.Fatalf("embedding check = %+v", report.Checks["embedding"])
	}
}

func TestCheckerReportsReadyWhenNoDependenciesFail(t *testing.T) {
	report := readinessChecks{{Name: "qdrant", Disabled: true}}.check(context.Background())
	if !report.Ready {
		t.Fatalf("report = %+v, want ready", report)
	}
}

func TestCheckerTreatsMissingRequiredProbeAsNotReady(t *testing.T) {
	report := readinessChecks{{Name: "qdrant"}}.check(context.Background())
	if report.Ready {
		t.Fatalf("report = %+v, want not ready", report)
	}
	check := report.Checks["qdrant"]
	if check.Ready || check.Error != "readiness probe is not configured" {
		t.Fatalf("qdrant check = %+v, want missing-probe error", check)
	}
}
