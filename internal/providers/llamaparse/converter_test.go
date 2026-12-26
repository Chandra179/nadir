package llamaparse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPDFConversionUsesAgenticAndPollsHostedJob(t *testing.T) {
	for _, scenario := range []struct{ name, result, wantError string }{
		{"success", `{"job":{"status":"COMPLETED"},"markdown":{"pages":[{"markdown":"# One"},{"markdown":"# Two"}]}}`, ""},
		{"failed", `{"job":{"status":"FAILED","error_message":"private corpus text"}}`, "failed"},
		{"empty", `{"job":{"status":"COMPLETED"},"markdown":{"pages":[]}}`, "empty Markdown"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer pdf-key" {
					t.Error("missing provider credential")
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /api/v1/beta/files":
					file, header, err := r.FormFile("file")
					if err != nil {
						t.Error(err)
						w.WriteHeader(400)
						return
					}
					defer file.Close()
					body, _ := io.ReadAll(file)
					if string(body) != "%PDF" || header.Filename != "document.pdf" ||
						header.Header.Get("Content-Type") != "application/pdf" ||
						r.FormValue("purpose") != "parse" {
						t.Errorf("unexpected PDF upload config: %v", header.Header)
					}
					fmt.Fprint(w, `{"id":"file-123"}`)
				case "POST /api/v2/parse":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["file_id"] != "file-123" ||
						body["tier"] != "agentic" || body["version"] != "latest" {
						t.Errorf("unexpected parse job request: %v, %v", body, err)
					}
					fmt.Fprint(w, `{"id":"job-123","status":"PENDING"}`)
				case "GET /api/v2/parse/job-123":
					if r.URL.Query().Get("expand") != "markdown" {
						t.Error("Markdown expansion missing")
					}
					if polls.Add(1) == 1 {
						fmt.Fprint(w, `{"job":{"status":"RUNNING"}}`)
						return
					}
					fmt.Fprint(w, scenario.result)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			converter := New(server.URL, "pdf-key", time.Second)
			converter.pollInterval = time.Millisecond
			got, err := converter.Convert(context.Background(), "source/document.pdf", []byte("%PDF"))
			if scenario.wantError != "" {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(scenario.wantError)) ||
					strings.Contains(err.Error(), "private corpus text") {
					t.Fatalf("unexpected conversion error: %v", err)
				}
			} else if string(got) != "<!-- Page 1 -->\n# One\n\n<!-- Page 2 -->\n# Two" || err != nil {
				t.Fatalf("markdown = %q, %v", got, err)
			}
			if polls.Load() != 2 {
				t.Fatalf("polls = %d, want 2", polls.Load())
			}
		})
	}
}

func TestSlowPDFJobUsesOneDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"job-123","status":"PENDING"}`)
	}))
	defer server.Close()
	converter := New(server.URL, "pdf-key", 40*time.Millisecond)
	converter.pollInterval = time.Millisecond
	_, err := converter.Convert(context.Background(), "document.pdf", []byte("%PDF"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("conversion error = %v, want deadline exceeded", err)
	}
}
