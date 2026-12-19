// Package cloudflare implements Workers AI embeddings and reranking.
package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"nadir/internal/providers/cloudhttp"
)

type Client struct {
	http  *cloudhttp.Client
	model string
}

func New(addr, key, model string, timeout time.Duration) *Client {
	return &Client{cloudhttp.New(addr, key, timeout), model}
}

// WithPolicy configures dispatch limits before this client is shared.
func (c *Client) WithPolicy(policy cloudhttp.Policy) *Client {
	c.http.Policy = policy
	return c
}

// run accepts both the Workers AI REST envelope and the model-native result.
func (c *Client) run(ctx context.Context, payload, result any) error {
	resp, err := c.http.Post(ctx, "/run/"+c.model, payload)
	if err != nil {
		return err
	}
	var data json.RawMessage
	if err := cloudhttp.Decode(resp, &data); err != nil {
		return err
	}
	var envelope struct {
		Success *bool           `json:"success"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("decode Workers AI result: %w", err)
	}
	if envelope.Success != nil && !*envelope.Success {
		return fmt.Errorf("Workers AI reported an unsuccessful request")
	}
	if len(envelope.Result) != 0 {
		data = envelope.Result
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("decode Workers AI model result: %w", err)
	}
	return nil
}

// Check reads model metadata without running inference.
func (c *Client) Check(ctx context.Context) error {
	resp, err := c.http.Do(ctx, http.MethodGet, "/models/search?search="+url.QueryEscape(c.model), "", nil)
	if err != nil {
		return err
	}
	var catalog struct {
		Success bool `json:"success"`
		Result  []struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := cloudhttp.Decode(resp, &catalog); err != nil {
		return err
	}
	if catalog.Success {
		for _, model := range catalog.Result {
			if model.Name == c.model {
				return nil
			}
		}
	}
	return fmt.Errorf("model %q is unavailable in the Workers AI catalog", c.model)
}
