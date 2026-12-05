package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"nadir/internal/bootstrap/gates"
	"nadir/internal/core/retrieval/search"
)

func TestWorkersAIEmbeddingPreservesInputOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake" || r.URL.Path != "/ai/run/@cf/google/embeddinggemma-2" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		var request struct {
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Dimensions != 768 || !reflect.DeepEqual(request.Input, []string{"first", "second"}) {
			t.Errorf("wrong embedding request: %+v", request)
		}
		vec := make([]float32, 768)
		vec[0] = 7
		second := append([]float32(nil), vec...)
		second[0]++
		fmt.Fprint(w, `{"success":true,"result":`)
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"index": 1, "embedding": second},
			map[string]any{"index": 0, "embedding": vec},
		}})
		fmt.Fprint(w, "}")
	}))
	defer server.Close()
	e := NewEmbedder(New(server.URL+"/ai", "fake", "@cf/google/embeddinggemma-2", time.Second), 768)
	got, err := e.EmbedBatch(context.Background(), []string{"first", "second"})
	if err != nil || len(got) != 2 || got[0][0] != 7 || got[1][0] != 8 {
		t.Fatalf("embedding batch count = %d, err = %v", len(got), err)
	}
}

func TestWorkersAIRejectsInvalidEmbeddingResults(t *testing.T) {
	for name, data := range map[string]string{
		"invalid dimensions": `{"data":[{"index":0,"embedding":[1]}]}`,
		"missing index":      `{"data":[{"embedding":[1,2]}]}`,
		"out of range":       `{"data":[{"index":1,"embedding":[1,2]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, data) }))
			defer server.Close()
			e := NewEmbedder(New(server.URL, "fake", "model", time.Second), 2)
			if _, err := e.Embed(context.Background(), "text"); err == nil {
				t.Fatal("accepted invalid provider response")
			}
		})
	}
}

func TestWorkersAIRerankMapsScoresToCandidates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query    string
			Contexts []struct{ Text string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Query != "question" || len(body.Contexts) != 3 ||
			body.Contexts[0].Text != "window text" || body.Contexts[1].Text != "chunk text" {
			t.Errorf("unexpected rerank request: %+v", body)
		}
		fmt.Fprint(w, `{"success":true,"result":{"response":[{"id":2,"score":0.4},{"id":1,"score":0.8},{"id":0,"score":0.4}]}}`)
	}))
	defer server.Close()
	r := NewReranker(New(server.URL, "fake", "@cf/baai/bge-reranker-base", time.Second), gates.NewGate(1, time.Second).Acquire)
	candidates := []search.SearchCandidate{{FilePath: "a", Text: "first", WindowText: "window text"}, {FilePath: "b", Text: "chunk text"}, {FilePath: "c", Text: "third"}}
	rows, err := r.Rerank(context.Background(), "question", candidates)
	if err != nil || len(rows) != 3 || rows[0].FilePath != "b" || rows[1].FilePath != "a" || rows[2].FilePath != "c" || rows[0].Score != .8 || candidates[0].Score != 0 {
		t.Fatalf("unexpected ranked rows: %+v, %v", rows, err)
	}
}
