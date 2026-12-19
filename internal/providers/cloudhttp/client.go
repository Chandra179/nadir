// Package cloudhttp contains the HTTP behavior shared by hosted adapters.
package cloudhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Policy gates provider POSTs at dispatch, including retries and background work.
// GETs only check metadata or poll existing jobs.
type Policy struct {
	Reserve func(context.Context) error
	Acquire func(context.Context) (func(), error)
}

type leasedBody struct {
	io.ReadCloser
	release func()
}

func (b leasedBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}

type Client struct {
	Policy Policy
	addr   string
	key    string
	http   *http.Client
}

func New(addr, key string, timeout time.Duration) *Client {
	return &Client{
		addr: strings.TrimRight(addr, "/"),
		key:  key,
		http: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type StatusError struct {
	Code int
}

func (e *StatusError) Error() string {
	switch e.Code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("provider authentication failed (HTTP %d)", e.Code)
	case http.StatusTooManyRequests, http.StatusPaymentRequired:
		return fmt.Sprintf("provider quota or rate limit reached (HTTP %d)", e.Code)
	default:
		return fmt.Sprintf("provider returned HTTP status %d", e.Code)
	}
}

// HTTPStatus lets the use cases classify failures without importing adapters.
func (e *StatusError) HTTPStatus() int { return e.Code }

func (c *Client) Do(ctx context.Context, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.addr+path, body)
	if err != nil {
		return nil, fmt.Errorf("build provider request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.key))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	var release func()
	if method == http.MethodPost {
		if c.Policy.Acquire != nil {
			release, err = c.Policy.Acquire(ctx)
			if err != nil {
				return nil, err
			}
		}
		if c.Policy.Reserve != nil {
			if err = c.Policy.Reserve(ctx); err != nil {
				if release != nil {
					release()
				}
				return nil, err
			}
		}
	}
	resp, err := c.http.Do(req)
	if release != nil {
		if err != nil {
			release()
		} else {
			resp.Body = leasedBody{resp.Body, release}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("send provider request: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode}
	}
	return resp, nil
}

func (c *Client) Post(ctx context.Context, path string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode provider request: %w", err)
	}
	return c.Do(ctx, http.MethodPost, path, "application/json", bytes.NewReader(body))
}

func Decode(resp *http.Response, result any) error {
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(result); err != nil {
		return fmt.Errorf("decode provider response: %w", err)
	}
	return nil
}
