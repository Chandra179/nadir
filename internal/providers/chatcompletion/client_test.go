package chatcompletion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"nadir/internal/core/conversation/generation"
	"nadir/internal/core/conversation/rewriting"
	"nadir/internal/core/observability"
)

func TestReasoningEffortByModel(t *testing.T) {
	for model, want := range map[string]string{
		"openai/gpt-oss-20b":  "low",
		"openai/gpt-oss-120b": "low",
		"qwen/qwen3.8-27b":    "none",
		"custom-model":        "",
	} {
		t.Run(model, func(t *testing.T) {
			client := New("https://example.com", "fake", model, time.Second, 512)
			data, err := json.Marshal(client.buildRequest([]message{{"user", "question"}}, true, 0))
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err := json.Unmarshal(data, &body); err != nil {
				t.Fatal(err)
			}
			got, present := body["reasoning_effort"]
			if present != (want != "") || (present && got != want) {
				t.Errorf("reasoning_effort = %v, present = %v, want %q", got, present, want)
			}
		})
	}
}

func TestHostedChatRoles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" ||
			r.Header.Get("Authorization") != "Bearer fake" || body.Model != "qwen/qwen3.8-27b" ||
			body.ReasoningEffort != "none" || body.MaxCompletionTokens != 512 {
			t.Errorf("unexpected request: %s %s %+v", r.Method, r.URL.Path, body)
		}
		switch {
		case body.Stream:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning\":\"hidden\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"Answer\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\" here\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		case strings.HasPrefix(body.Messages[1].Content, "Conversation:"):
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Query: How does Redis cache data?"}}]}`)
		default:
			if body.Messages[1].Content != "Document excerpt:\nCache overview\n\nChunk:\nSets expiry." {
				t.Errorf("unexpected enrichment prompt: %q", body.Messages[1].Content)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Redis configures cache expiry."}}]}`)
		}
	}))
	defer server.Close()
	client := New(server.URL+"/v1", "fake", "qwen/qwen3.8-27b", time.Second, 512)
	ctx := context.Background()
	events, err := client.Generate(ctx, "question")
	if err != nil {
		t.Fatal(err)
	}
	var got []generation.Event
	for event := range events {
		got = append(got, event)
	}
	want := []generation.Event{{Kind: generation.EventToken, Text: "Answer"}, {Kind: generation.EventToken, Text: " here"}, {Kind: generation.EventDone}}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	if text, err := client.Rewrite(ctx, []rewriting.Turn{{Query: "What is Redis?"}}, "How does it cache data?"); err != nil || text != "How does Redis cache data?" {
		t.Fatalf("rewrite = %q, %v", text, err)
	}
	if text, err := client.ContextualIntro(ctx, "Cache overview", "Sets expiry."); err != nil || text != "Redis configures cache expiry." {
		t.Fatalf("contextual intro = %q, %v", text, err)
	}
}

func TestCancelHostedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial answer\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client := New(server.URL, "fake", "model", 2*time.Second, 512)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := client.Generate(ctx, "question")
	if err != nil {
		t.Fatal(err)
	}
	if event := <-events; event.Text != "partial answer" || event.Kind != generation.EventToken {
		t.Fatalf("first event = %+v", event)
	}
	cancel()
	select {
	case event, open := <-events:
		if open {
			t.Fatalf("unexpected event after cancellation: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("provider stream remains open")
	}
}

func TestHostedChatQuotaAndTruncatedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, "secret from upstream")
	}))
	defer server.Close()
	_, err := New(server.URL, "fake", "model", time.Second, 512).Generate(context.Background(), "question")
	if observability.ErrorLabel(err) != "provider_quota" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected quota error: %v", err)
	}
	err = readStream(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"), func(string) bool { return true })
	if err == nil {
		t.Fatal("truncated stream was marked complete")
	}
}
