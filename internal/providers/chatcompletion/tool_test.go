package chatcompletion

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"nadir/internal/core/conversation/generation"
)

func TestDocumentToolStream(t *testing.T) {
	stream := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"search_documents","arguments":"{\"query\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"rent\"}"}}]},"finish_reason":"tool_calls"}],"x_groq":{"usage":{"prompt_tokens":41,"completion_tokens":12}}}

data: [DONE]

`
	var got []generation.Event
	err := readCompletion(strings.NewReader(stream), true, func(ev generation.Event) bool { got = append(got, ev); return true })
	if err != nil || len(got) != 2 || got[0].InputTokens != 41 || got[1].Kind != generation.EventSearch || got[1].Text != "rent" {
		t.Fatalf("%v %+v", err, got)
	}
	for _, bad := range []string{strings.Replace(stream, "search_documents", "unknown", 1), strings.Replace(stream, "query", "workspace", 1), strings.Replace(stream, "index\":0", "index\":1", 1), strings.Replace(stream, "finish_reason\":\"tool_calls", "finish_reason\":\"length", 1)} {
		if err := readCompletion(strings.NewReader(bad), true, func(generation.Event) bool { return true }); err == nil {
			t.Fatal("accepted invalid tool call", bad)
		}
	}
	if err := readCompletion(strings.NewReader(stream), false, func(generation.Event) bool { return true }); err == nil {
		t.Fatal("accepted disabled tool")
	}
}

type completionTransport func(*http.Request) (*http.Response, error)

func (f completionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConversationToolAvailability(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, available := range []bool{false, true} {
		http.DefaultTransport = completionTransport(func(r *http.Request) (*http.Response, error) {
			var body request
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			if !body.Stream || (body.ToolChoice == "auto") != available || (len(body.Tools) > 0) != available || len(body.Messages) != 4 || body.Messages[2].Role != "assistant" || body.Messages[3].Content != "new" {
				t.Errorf("unexpected request %+v", body)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")), Header: make(http.Header)}, nil
		})
		stream, err := New("https://example.invalid", "fake", "model", time.Second, 512).Converse(t.Context(), generation.Conversation{Query: "new", Instructions: "system", History: []generation.Exchange{{Question: "old", Answer: "old reply"}}, Search: available})
		if err != nil {
			t.Fatal(err)
		}
		if ev := <-stream; ev.Kind != generation.EventToken || ev.Text != "hello" {
			t.Fatalf("%+v", ev)
		}
		for range stream {
		}
	}
}
