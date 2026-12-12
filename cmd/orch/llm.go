package main

import (
	"context"
	"fmt"
	"log"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/config"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/knowledge"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/llamacpp"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/ollama"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/router"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/server"
)

// llmBackend is the provider-selected LLM wiring (config provider).
type llmBackend struct {
	pinger     server.Pinger
	gen        knowledge.Generator
	routerLLM  router.ModelAdapter // debugging / testing / default
	knowledgeL router.ModelAdapter // implementation
	routerName string              // model name used by the structurizer
}

// newLLMBackend builds the backend for cfg.Provider, pings it, and (for
// llamacpp) verifies the configured model is served via /v1/models.
func newLLMBackend(ctx context.Context, cfg *config.Config) (*llmBackend, error) {
	if cfg.UsesLlamaCpp() {
		c := llamacpp.New(cfg.LlamaCpp.Endpoint, cfg.LlamaCpp.TimeoutSeconds).WithMaxTokens(cfg.LlamaCpp.MaxTokens)
		if err := c.Ping(ctx); err != nil {
			return nil, fmt.Errorf("llamacpp unreachable: %w", err)
		}
		ok, err := c.HasModel(ctx, cfg.LlamaCpp.Model)
		if err != nil {
			return nil, fmt.Errorf("llamacpp model check: %w", err)
		}
		if !ok {
			return nil, fmt.Errorf("llamacpp model %q not served (see /v1/models)", cfg.LlamaCpp.Model)
		}
		log.Printf("llamacpp OK (%s, model %s)", cfg.LlamaCpp.Endpoint, cfg.LlamaCpp.Model)
		a := router.NewLlamaCppAdapter(c, cfg.LlamaCpp.Model)
		return &llmBackend{pinger: c, gen: c, routerLLM: a, knowledgeL: a,
			routerName: cfg.LlamaCpp.Model}, nil
	}

	c := ollama.New(cfg.Ollama.Endpoint, cfg.Ollama.TimeoutSeconds).WithNumPredict(cfg.Ollama.NumPredict)
	if err := c.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ollama unreachable: %w", err)
	}
	log.Printf("ollama OK (%s)", cfg.Ollama.Endpoint)
	return &llmBackend{
		pinger:     c,
		gen:        c,
		routerLLM:  router.NewOllamaAdapter(c, cfg.Ollama.Models["router"]),
		knowledgeL: router.NewOllamaAdapter(c, cfg.Ollama.Models["knowledge"]),
		routerName: cfg.Ollama.Models["router"],
	}, nil
}
