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
	resp, err := c.start(ctx, []message{{"user", prompt}}, true, 0)
	if err != nil {
		return nil, err
	}

	events := make(chan generation.Event, 16)
	go func() {
		defer close(events)
		defer resp.Body.Close()
		err := readStream(resp.Body, func(delta string) bool {
			return emit(ctx, events, generation.Event{Kind: generation.EventToken, Text: delta})
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			emit(ctx, events, generation.Event{Kind: generation.EventError, Err: err})
			return
		}
		emit(ctx, events, generation.Event{Kind: generation.EventDone})
	}()
	return events, nil
}

func readStream(body io.Reader, token func(string) bool) error {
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
				Delta        message `json:"delta"`
				FinishReason string  `json:"finish_reason"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return errors.New("chat stream contains malformed data")
		}
		if len(chunk.Error) != 0 && string(chunk.Error) != "null" {
			return errors.New("provider reported a chat stream error")
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				hasAnswer = true
				if !token(choice.Delta.Content) {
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
