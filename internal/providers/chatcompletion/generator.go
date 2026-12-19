package chatcompletion

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"nadir/internal/core/conversation/generation"
)

func (c *Client) Generate(ctx context.Context, prompt string) (<-chan generation.Event, error) {
	return c.stream(ctx, c.buildRequest([]message{{"user", prompt}}, true, 0))
}

func (c *Client) Converse(ctx context.Context, in generation.Conversation) (<-chan generation.Event, error) {
	messages := []message{{"system", in.Instructions}}
	for _, h := range in.History {
		messages = append(messages, message{"user", h.Question}, message{"assistant", h.Answer})
	}
	messages = append(messages, message{"user", in.Query})
	r := c.buildRequest(messages, true, 0)
	if in.Search {
		r.Tools = json.RawMessage(`[{"type":"function","function":{"name":"search_documents","description":"Find evidence in the user's indexed files. Resolve follow-ups into one standalone search query preserving exact names and constraints.","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}}}]`)
		r.ToolChoice = "auto"
	}
	return c.stream(ctx, r)
}

type streamUsage struct {
	Input  int `json:"prompt_tokens"`
	Output int `json:"completion_tokens"`
}

func (c *Client) stream(ctx context.Context, r request) (<-chan generation.Event, error) {
	resp, err := c.http.Post(ctx, "/chat/completions", r)
	if err != nil {
		return nil, err
	}

	events := make(chan generation.Event, 16)
	go func() {
		defer close(events)

		var call generation.Event
		err := readCompletion(resp.Body, len(r.Tools) > 0, func(ev generation.Event) bool {
			if ev.Kind == generation.EventSearch {
				call = ev
				return true
			}
			return emit(ctx, events, ev)
		})
		resp.Body.Close() // Release the gate before the next completion.
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			emit(ctx, events, generation.Event{Kind: generation.EventError, Err: err})
			return
		}
		if call.Kind == generation.EventSearch {
			emit(ctx, events, call)
		}
		emit(ctx, events, generation.Event{Kind: generation.EventDone})
	}()
	return events, nil
}

func readStream(body io.Reader, token func(string) bool) error {
	return readCompletion(body, false, func(ev generation.Event) bool { return ev.Kind != generation.EventToken || token(ev.Text) })
}

func readCompletion(body io.Reader, allowSearch bool, send func(generation.Event) bool) error {
	var name, args strings.Builder
	var usage streamUsage
	var called, finished bool
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var data []string
	hasAnswer := false
	completed := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			continue
		}
		if line != "" || len(data) == 0 {
			continue
		}
		payload := strings.Join(data, "\n")
		data = data[:0]
		if payload == "[DONE]" {
			completed = true
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
					Calls   []struct {
						Index    int                              `json:"index"`
						Function struct{ Name, Arguments string } `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *streamUsage `json:"usage"`
			Groq  struct {
				Usage *streamUsage `json:"usage"`
			} `json:"x_groq"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return errors.New("chat stream contains malformed data")
		}
		if len(chunk.Error) != 0 && string(chunk.Error) != "null" {
			return errors.New("provider reported a chat stream error")
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		} else if chunk.Groq.Usage != nil {
			usage = *chunk.Groq.Usage
		}
		for _, choice := range chunk.Choices {
			for _, call := range choice.Delta.Calls {
				if !allowSearch || hasAnswer || call.Index != 0 || finished || len(choice.Delta.Calls) != 1 {
					return errors.New("unexpected tool call")
				}
				called = true
				name.WriteString(call.Function.Name)
				args.WriteString(call.Function.Arguments)
				if name.Len() > 64 || args.Len() > 32768 {
					return errors.New("oversized tool request")
				}
			}
			if choice.FinishReason == "tool_calls" {
				finished = true
				completed = true
			}

			if choice.Delta.Content != "" {
				if called {
					return errors.New("mixed tool and answer")
				}
				hasAnswer = true
				if !send(generation.Event{Kind: generation.EventToken, Text: choice.Delta.Content}) {
					return context.Canceled
				}
			}
			if choice.FinishReason == "stop" || choice.FinishReason == "length" {
				completed = true
			}
			if choice.FinishReason == "content_filter" {
				return errors.New("chat stream output was filtered")
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !completed {
		return io.ErrUnexpectedEOF
	}
	if usage.Input > 0 || usage.Output > 0 {
		send(generation.Event{Kind: generation.EventUsage, InputTokens: usage.Input, OutputTokens: usage.Output})
	}
	if called || finished {
		var params map[string]string
		if !finished || name.String() != "search_documents" || json.Unmarshal([]byte(args.String()), &params) != nil || len(params) != 1 || strings.TrimSpace(params["query"]) == "" {
			return errors.New("invalid document tool request")
		}
		send(generation.Event{Kind: generation.EventSearch, Text: strings.TrimSpace(params["query"])})
		return nil
	}
	if !hasAnswer {
		return errors.New("chat stream ended without answer content")
	}
	return nil
}

func emit(ctx context.Context, events chan<- generation.Event, ev generation.Event) bool {
	select {
	case events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
