// Package llamaparse implements hosted PDF-to-Markdown conversion.
package llamaparse

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
	"time"

	"nadir/internal/providers/cloudhttp"
)

type Converter struct {
	http         *cloudhttp.Client
	timeout      time.Duration
	pollInterval time.Duration
}

func New(addr, key string, timeout time.Duration) *Converter {
	return &Converter{http: cloudhttp.New(addr, key, timeout), timeout: timeout, pollInterval: time.Second}
}

// WithPolicy configures dispatch limits before this client is shared.
func (c *Converter) WithPolicy(policy cloudhttp.Policy) *Converter {
	c.http.Policy = policy
	return c
}

type job struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (c *Converter) Convert(ctx context.Context, name string, data []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	fileID, err := c.upload(ctx, name, data)
	if err != nil {
		return nil, fmt.Errorf("LlamaParse upload: %w", err)
	}
	id, err := c.start(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("LlamaParse start: %w", err)
	}
	markdown, err := c.wait(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("LlamaParse result: %w", err)
	}
	return markdown, nil
}

func (c *Converter) upload(ctx context.Context, name string, data []byte) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q; filename=%q", "file", path.Base(name)))
	header.Set("Content-Type", "application/pdf")
	part, err := form.CreatePart(header)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := form.WriteField("purpose", "parse"); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	resp, err := c.http.Do(ctx, http.MethodPost, "/api/v1/beta/files", form.FormDataContentType(), &body)
	if err != nil {
		return "", err
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := cloudhttp.Decode(resp, &result); err != nil {
		return "", err
	}
	if strings.TrimSpace(result.ID) == "" {
		return "", fmt.Errorf("missing uploaded file ID")
	}
	return result.ID, nil
}

func (c *Converter) start(ctx context.Context, fileID string) (string, error) {
	payload := struct {
		FileID  string `json:"file_id"`
		Tier    string `json:"tier"`
		Version string `json:"version"`
	}{fileID, "agentic", "latest"}
	resp, err := c.http.Post(ctx, "/api/v2/parse", payload)
	if err != nil {
		return "", err
	}
	var result job
	if err := cloudhttp.Decode(resp, &result); err != nil {
		return "", err
	}
	if strings.TrimSpace(result.ID) == "" || result.ID == "." || result.ID == ".." {
		return "", fmt.Errorf("missing or invalid parse job ID")
	}
	return result.ID, nil
}

// Check uses LlamaParse metadata without starting a parse job.
func (c *Converter) Check(ctx context.Context) error {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v2/parse/versions", "", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (c *Converter) wait(ctx context.Context, id string) ([]byte, error) {
	ticker := time.NewTicker(c.pollInterval)
	defer ticker.Stop()
	for {
		resp, err := c.http.Do(ctx, http.MethodGet, "/api/v2/parse/"+url.PathEscape(id)+"?expand=markdown", "", nil)
		if err != nil {
			return nil, err
		}
		var result struct {
			job
			Job      job             `json:"job"`
			Markdown json.RawMessage `json:"markdown"`
		}
		if err := cloudhttp.Decode(resp, &result); err != nil {
			return nil, err
		}
		status := result.Job.Status
		if status == "" {
			status = result.Status
		}
		switch strings.ToLower(status) {
		case "completed", "success":
			return parseMarkdown(result.Markdown)
		case "pending", "running", "processing", "queued":
		case "failed", "error", "cancelled", "canceled":
			return nil, fmt.Errorf("parse job ended in state %q", status)
		default:
			return nil, fmt.Errorf("unexpected parse job state")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func parseMarkdown(raw json.RawMessage) ([]byte, error) {
	var result struct {
		Pages []struct {
			Markdown string `json:"markdown"`
			Success  *bool  `json:"success"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("decode parse job Markdown: %w", err)
	}
	pages := make([]string, len(result.Pages))
	hasText := false
	for i, page := range result.Pages {
		if page.Success != nil && !*page.Success {
			return nil, fmt.Errorf("parse job failed to convert page %d", i+1)
		}
		hasText = hasText || strings.TrimSpace(page.Markdown) != ""
		// The chunker masks comments, preserving preview line numbers without
		// embedding the page markers as facts.
		pages[i] = fmt.Sprintf("<!-- Page %d -->\n%s", i+1, page.Markdown)
	}
	markdown := strings.Join(pages, "\n\n")
	if !hasText {
		return nil, fmt.Errorf("parse job returned empty Markdown")
	}
	return []byte(markdown), nil
}
