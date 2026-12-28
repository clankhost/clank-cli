package api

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

// Client is the Clank API HTTP client.
type Client struct {
	BaseURL    string
	Token      string
	TeamID     string
	HTTPClient *http.Client
}

// New creates a new API client.
func New(baseURL, token string) *Client {
	baseURL = strings.TrimRight(baseURL, "/")
	return &Client{
		BaseURL: baseURL,
		Token:   token,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// apiErrorBody is the error response shape from FastAPI.
type apiErrorBody struct {
	Detail    json.RawMessage `json:"detail"`
	ErrorType string          `json:"error_type"`
	Message   string          `json:"message"`
}

const maxErrorBodyBytes = 64 * 1024

// parseAPIError reads a non-2xx HTTP response and converts it into a structured
// APIError with clean validation formatting, HTML gateway detection, and hints.
func parseAPIError(resp *http.Response) *APIError {
	if resp.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return &APIError{
			StatusCode: http.StatusUnauthorized,
			Detail:     "session expired or invalid — run 'clank login' or use 'clank config set token <api-key>'",
		}
	}

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	trimmed := strings.TrimSpace(string(respBody))

	// Detect HTML gateway responses (e.g. Cloudflare/nginx 502/503/504 pages).
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	lowerBody := strings.ToLower(trimmed)
	if strings.Contains(ct, "text/html") ||
		strings.HasPrefix(lowerBody, "<!doctype html") ||
		strings.HasPrefix(lowerBody, "<html") {
		statusText := http.StatusText(resp.StatusCode)
		if statusText == "" {
			statusText = "gateway error"
		}
		return &APIError{
			StatusCode: resp.StatusCode,
			Detail:     fmt.Sprintf("gateway error (%d %s)", resp.StatusCode, statusText),
			Hint:       hintForAPIError(resp.StatusCode, ""),
		}
	}

	detail := trimmed
	errorType := ""

	var errBody apiErrorBody
	if len(respBody) > 0 && json.Unmarshal(respBody, &errBody) == nil {
		errorType = errBody.ErrorType
		if parsed := formatErrorDetail(errBody.Detail); parsed != "" {
			detail = parsed
		} else if errBody.Message != "" {
			detail = errBody.Message
		}
	}

	if detail == "" {
		detail = http.StatusText(resp.StatusCode)
	}

	return &APIError{
		StatusCode: resp.StatusCode,
		Detail:     detail,
		ErrorType:  errorType,
		Hint:       hintForAPIError(resp.StatusCode, errorType),
	}
}

// formatErrorDetail decodes FastAPI's flexible `detail` field, supporting plain
// strings, 422 validation error arrays, and structured detail objects.
func formatErrorDetail(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}

	// Case 1: simple string detail
	var str string
	if json.Unmarshal(trimmed, &str) == nil {
		return str
	}

	// Case 2: FastAPI 422 validation error array: [{"loc": [...], "msg": "..."}]
	var items []struct {
		Loc []any  `json:"loc"`
		Msg string `json:"msg"`
	}
	if json.Unmarshal(trimmed, &items) == nil && len(items) > 0 {
		parts := make([]string, 0, len(items))
		for _, item := range items {
			var locParts []string
			for i, seg := range item.Loc {
				s := fmt.Sprintf("%v", seg)
				if i == 0 && (s == "body" || s == "query" || s == "path") {
					continue
				}
				locParts = append(locParts, s)
			}
			msg := strings.TrimSpace(item.Msg)
			if len(locParts) > 0 && msg != "" {
				parts = append(parts, fmt.Sprintf("%s: %s", strings.Join(locParts, "."), msg))
			} else if msg != "" {
				parts = append(parts, msg)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}

	// Case 3: structured object with message/detail
	var obj struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(trimmed, &obj) == nil {
		if obj.Message != "" {
			return obj.Message
		}
		if obj.Detail != "" {
			return obj.Detail
		}
	}

	return string(trimmed)
}

func wrapNetworkError(ctx context.Context, prefix, baseURL string, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w\nHint: check your network connection and API URL (%s) with 'clank config show'", prefix, err, baseURL)
}

// do performs an HTTP request and decodes the JSON response.
func (c *Client) do(method, path string, body any, result any) error {
	return c.doContext(context.Background(), method, path, body, result)
}

// setHeaders adds the headers every JSON API request needs.
func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")

	// Auth: API keys use Authorization header; sessions use cookie.
	if c.Token != "" {
		if strings.HasPrefix(c.Token, "clank_") {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		} else {
			req.Header.Set("Cookie", "clank_session="+c.Token)
		}
	}

	if c.TeamID != "" {
		req.Header.Set("X-Team-Id", c.TeamID)
	}
}

// doContext performs a context-bound HTTP request and decodes the JSON response.
func (c *Client) doContext(ctx context.Context, method, path string, body any, result any) error {
	url := c.BaseURL + path

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshaling request body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}

	c.setHeaders(req)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return wrapNetworkError(ctx, "request failed", c.BaseURL, err)
	}
	defer resp.Body.Close()

	// Handle non-2xx responses.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Special case: 204 No Content is success with no body.
		if resp.StatusCode == 204 {
			return nil
		}

		return parseAPIError(resp)
	}

	// 204 No Content — nothing to decode.
	if resp.StatusCode == 204 {
		return nil
	}

	if result != nil {
		if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
			return fmt.Errorf("decoding response: %w", err)
		}
	}

	return nil
}

func (c *Client) get(path string, result any) error {
	return c.do(http.MethodGet, path, nil, result)
}

func (c *Client) getContext(ctx context.Context, path string, result any) error {
	return c.doContext(ctx, http.MethodGet, path, nil, result)
}

func (c *Client) post(path string, body any, result any) error {
	return c.do(http.MethodPost, path, body, result)
}

func (c *Client) patch(path string, body any, result any) error {
	return c.do(http.MethodPatch, path, body, result)
}

func (c *Client) delete(path string) error {
	return c.do(http.MethodDelete, path, nil, nil)
}

// SSEStream opens a GET request for Server-Sent Events and returns the
// raw response body. The caller must close it when done.
func (c *Client) SSEStream(path string) (io.ReadCloser, error) {
	return c.SSEStreamContext(context.Background(), path)
}

// SSEStreamContext opens a GET request for Server-Sent Events bound to ctx.
// Cancelling ctx aborts the request and unblocks readers on the returned body.
func (c *Client) SSEStreamContext(ctx context.Context, path string) (io.ReadCloser, error) {
	url := c.BaseURL + path

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating SSE request: %w", err)
	}

	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	if c.Token != "" {
		if strings.HasPrefix(c.Token, "clank_") {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		} else {
			req.Header.Set("Cookie", "clank_session="+c.Token)
		}
	}

	if c.TeamID != "" {
		req.Header.Set("X-Team-Id", c.TeamID)
	}

	// No timeout for SSE — streams are long-lived.
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, wrapNetworkError(ctx, "SSE request failed", c.BaseURL, err)
	}

	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		return nil, parseAPIError(resp)
	}

	return resp.Body, nil
}
