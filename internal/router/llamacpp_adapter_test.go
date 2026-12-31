package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/llamacpp"
)

func TestLlamaCppAdapter_Generate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"gemma","choices":[{"message":{"role":"assistant","content":"out"},"finish_reason":"length"}],"usage":{"prompt_tokens":4,"completion_tokens":6}}`))
	}))
	defer srv.Close()

	var a ModelAdapter = NewLlamaCppAdapter(llamacpp.New(srv.URL, 5), "gemma")
	if a.Name() != "llamacpp/gemma" {
		t.Errorf("Name = %q", a.Name())
	}
	resp, err := a.Generate(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "out" || resp.PromptTokens != 4 || resp.TotalTokens != 10 || resp.Model != "gemma" || !resp.Truncated {
		t.Errorf("resp = %+v", resp)
	}
}

func TestLlamaCppAdapter_GenerateError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	a := NewLlamaCppAdapter(llamacpp.New(srv.URL, 5), "gemma")
	if _, err := a.Generate(context.Background(), "p"); err == nil {
		t.Error("want error")
	}
}
