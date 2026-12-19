package cloudhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderAdmissionCoversEntireStream(t *testing.T) {
	c := New("https://provider.example", "key", time.Second)
	active, remaining, sent := 0, 2, 0
	c.Policy = Policy{
		Acquire: func(ctx context.Context) (func(), error) {
			if active != 0 {
				return nil, errors.New("busy")
			}
			active++
			return func() { active-- }, nil
		},
		Reserve: func(ctx context.Context) error {
			if remaining == 0 {
				return errors.New("exhausted")
			}
			remaining--
			return nil
		},
	}
	status := 200
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	ctx := context.Background()
	resp, err := c.Do(ctx, http.MethodGet, "/models", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if active != 0 || remaining != 2 {
		t.Fatal("metadata consumed budget")
	}
	stream, err := c.Post(ctx, "/stream", "prompt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Post(ctx, "/stream", "prompt"); err == nil || remaining != 1 {
		t.Fatal("overlapping stream admitted")
	}
	stream.Body.Close()
	status = 503
	if _, err = c.Post(ctx, "/stream", "prompt"); err == nil || active != 0 || remaining != 0 {
		t.Fatal("upstream error must release capacity but retain charge")
	}
	if _, err = c.Post(ctx, "/stream", "prompt"); err == nil || active != 0 || sent != 3 {
		t.Fatal("attempt sent without budget or permit leaked")
	}
}
