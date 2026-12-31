package router

import (
	"context"
	"fmt"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/llamacpp"
)

// LlamaCppAdapter wraps the llama-server (OpenAI-compatible) client for a model.
type LlamaCppAdapter struct {
	client *llamacpp.Client
	model  string
}

// NewLlamaCppAdapter creates an adapter for the given llama-server model.
func NewLlamaCppAdapter(client *llamacpp.Client, model string) *LlamaCppAdapter {
	return &LlamaCppAdapter{client: client, model: model}
}

// Name returns a human-readable identifier.
func (a *LlamaCppAdapter) Name() string {
	return fmt.Sprintf("llamacpp/%s", a.model)
}

// Generate calls llama-server's /v1/chat/completions endpoint.
func (a *LlamaCppAdapter) Generate(ctx context.Context, prompt string) (Response, error) {
	full, err := a.client.GenerateFull(ctx, a.model, prompt)
	if err != nil {
		return Response{}, err
	}
	return Response{
		Text:         full.Text,
		PromptTokens: full.PromptTokens,
		TotalTokens:  full.PromptTokens + full.CompletionTokens,
		Model:        full.Model,
		Truncated:    full.Truncated(),
	}, nil
}
