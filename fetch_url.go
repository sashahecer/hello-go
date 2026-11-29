package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

var FetchURLDefinition = ToolDefinition{
	Name:        "fetch_url",
	Description: "Fetch a web page by URL over http or https and return its contents (HTML or text). The response is limited to 100000 bytes by default. Use this to read websites on the internet.",
	InputSchema: FetchURLInputSchema,
	Function:    FetchURL,
}

type FetchURLInput struct {
	URL      string `json:"url" jsonschema_description:"The full URL to fetch, including scheme (http:// or https://)"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema_description:"Optional limit on the number of bytes returned. Defaults to 100000."`
}

var FetchURLInputSchema = GenerateSchema[FetchURLInput]()

const (
	fetchURLDefaultLimit = 100000
	fetchURLTimeout      = 20 * time.Second
)

func FetchURL(input json.RawMessage) (string, error) {
	fetchInput := FetchURLInput{}
	err := json.Unmarshal(input, &fetchInput)
	if err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}

	if fetchInput.URL == "" {
		return "", fmt.Errorf("url is required")
	}

	parsedURL, err := url.Parse(fetchInput.URL)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", fmt.Errorf("only http and https schemes are supported")
	}

	limit := fetchInput.MaxBytes
	if limit <= 0 {
		limit = fetchURLDefaultLimit
	}

	ctx, cancel := context.WithTimeout(context.Background(), fetchURLTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchInput.URL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ShuburshunchicAgent/1.0)")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch url: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	truncated := false
	if len(body) > limit {
		body = body[:limit]
		truncated = true
	}

	header := fmt.Sprintf("status: %s\ncontent-type: %s\n", resp.Status, resp.Header.Get("Content-Type"))
	if truncated {
		header += fmt.Sprintf("note: content truncated to %d bytes\n", limit)
	}

	return header + "\n" + string(body), nil
}