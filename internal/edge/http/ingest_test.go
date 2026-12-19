package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

type uploadRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *uploadRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func TestUploadReadTimeout(t *testing.T) {
	const budget = 2 * time.Minute
	d := NewDependencies(DependenciesConfig{UploadReadTimeout: budget, DocumentsPaths: []string{"unused"}})
	r := httptest.NewRequest(http.MethodPost, RouteDocuments, iotest.ErrReader(os.ErrDeadlineExceeded))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	w := &uploadRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	d.Ingest(w, r)
	if w.deadline.Before(start.Add(budget)) || w.deadline.After(time.Now().Add(budget)) {
		t.Fatalf("unexpected upload deadline %v", w.deadline)
	}
	if w.Code != http.StatusRequestTimeout || !strings.Contains(w.Body.String(), "Upload timed out") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}
