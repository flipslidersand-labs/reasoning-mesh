// Package llamacpp is a client for llama-server's OpenAI-compatible API
// (/v1/chat/completions, /v1/models, /health). It replaces internal/ollama
// when config provider is "llamacpp".
package llamacpp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// DefaultMaxTokens is the generation token cap sent as max_tokens when the
// config does not set llamacpp.max_tokens.
const DefaultMaxTokens = 2048

// maxBodyBytes bounds how much of a response body is read (16 MiB).
const maxBodyBytes = 16 << 20

type Client struct {
	endpoint  string
	http      *http.Client
	maxTokens int
	// retryWait is the first backoff between retries; it doubles each time.
	retryWait time.Duration
}

func New(endpoint string, timeoutSec int) *Client {
	return &Client{
		endpoint:  strings.TrimRight(endpoint, "/"),
		http:      &http.Client{Timeout: time.Duration(timeoutSec) * time.Second},
		maxTokens: DefaultMaxTokens,
		retryWait: 5 * time.Second,
	}
}

// WithMaxTokens overrides the max_tokens cap. n <= 0 keeps the default.
func (c *Client) WithMaxTokens(n int) *Client {
	if n > 0 {
		c.maxTokens = n
	}
	return c
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model     string        `json:"model"`
	Messages  []ChatMessage `json:"messages"`
	Stream    bool          `json:"stream"`
	MaxTokens int           `json:"max_tokens,omitempty"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      ChatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// GenerateResponse is the first choice of a chat completion.
type GenerateResponse struct {
	Model            string
	Text             string
	FinishReason     string
	PromptTokens     int
	CompletionTokens int
}

// Truncated reports whether generation stopped at the max_tokens cap
// (finish_reason=length), i.e. Text is likely cut off mid-answer.
func (r *GenerateResponse) Truncated() bool {
	return r.FinishReason == "length"
}

// isTransient returns true for connection-level errors worth retrying
// (llama-server restarting).
func isTransient(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "connection refused") ||
		strings.Contains(s, "connection reset") ||
		strings.Contains(s, "EOF") ||
		strings.Contains(s, "read tcp") ||
		strings.Contains(s, "empty response")
}

// GenerateFull sends prompt as a single user message and returns the first
// choice. Transient connection errors are retried with backoff.
func (c *Client) GenerateFull(ctx context.Context, model, prompt string) (*GenerateResponse, error) {
	const maxRetries = 3
	wait := c.retryWait
	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			log.Printf("llamacpp: retry %d/%d after %v (err: %v)", attempt, maxRetries-1, wait, lastErr)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			wait *= 2
		}
		result, err := c.generateOnce(ctx, model, prompt)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if !isTransient(err) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("llamacpp generate: %w (after %d retries)", lastErr, maxRetries)
}

func (c *Client) generateOnce(ctx context.Context, model, prompt string) (*GenerateResponse, error) {
	body, err := json.Marshal(chatRequest{
		Model:     model,
		Messages:  []ChatMessage{{Role: "user", Content: prompt}},
		Stream:    false,
		MaxTokens: c.maxTokens,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal chat request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llamacpp generate: status %d", resp.StatusCode)
	}

	var cr chatResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&cr); err != nil {
		return nil, err
	}
	if len(cr.Choices) == 0 || cr.Choices[0].Message.Content == "" {
		return nil, fmt.Errorf("llamacpp generate: empty response")
	}
	out := &GenerateResponse{
		Model:            cr.Model,
		Text:             cr.Choices[0].Message.Content,
		FinishReason:     cr.Choices[0].FinishReason,
		PromptTokens:     cr.Usage.PromptTokens,
		CompletionTokens: cr.Usage.CompletionTokens,
	}
	if out.Truncated() {
		log.Printf("llamacpp: response truncated (finish_reason=length, model=%s, completion_tokens=%d, max_tokens=%d)", model, out.CompletionTokens, c.maxTokens)
	}
	return out, nil
}

// Generate returns only the response text.
func (c *Client) Generate(ctx context.Context, model, prompt string) (string, error) {
	r, err := c.GenerateFull(ctx, model, prompt)
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

// Ping checks that llama-server is up via GET /health.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("llamacpp ping: status %d", resp.StatusCode)
	}
	return nil
}

// HasModel reports whether /v1/models lists model (the #88 existence check
// for the llamacpp provider).
func (c *Client) HasModel(ctx context.Context, model string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/v1/models", nil)
	if err != nil {
		return false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("llamacpp models: status %d", resp.StatusCode)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&list); err != nil {
		return false, err
	}
	for _, m := range list.Data {
		if m.ID == model {
			return true, nil
		}
	}
	return false, nil
}
