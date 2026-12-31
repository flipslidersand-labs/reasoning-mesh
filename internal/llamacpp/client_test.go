package llamacpp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const okBody = `{"model":"gemma","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`

func TestGenerateFull_RequestAndResponse(t *testing.T) {
	var gotPath string
	var got chatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()

	c := New(srv.URL+"/", 5).WithMaxTokens(77)
	r, err := c.GenerateFull(context.Background(), "gemma", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %s", gotPath)
	}
	if got.Model != "gemma" || got.Stream || got.MaxTokens != 77 ||
		len(got.Messages) != 1 || got.Messages[0].Role != "user" || got.Messages[0].Content != "hello" {
		t.Errorf("request = %+v", got)
	}
	if r.Text != "hi" || r.PromptTokens != 3 || r.CompletionTokens != 2 || r.Truncated() {
		t.Errorf("response = %+v", r)
	}
}

func TestGenerate_DefaultMaxTokens(t *testing.T) {
	var got chatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()

	text, err := New(srv.URL, 5).WithMaxTokens(0).Generate(context.Background(), "m", "p")
	if err != nil || text != "hi" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if got.MaxTokens != DefaultMaxTokens {
		t.Errorf("max_tokens = %d, want %d", got.MaxTokens, DefaultMaxTokens)
	}
}

func TestGenerateFull_Truncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Replace(okBody, `"stop"`, `"length"`, 1)))
	}))
	defer srv.Close()

	r, err := New(srv.URL, 5).GenerateFull(context.Background(), "m", "p")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Truncated() {
		t.Error("Truncated() = false, want true for finish_reason=length")
	}
}

func TestGenerateFull_ErrorsNotRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := New(srv.URL, 5).GenerateFull(context.Background(), "m", "p")
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("err = %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestGenerateFull_EmptyChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, 5)
	c.retryWait = time.Millisecond
	_, err := c.GenerateFull(context.Background(), "m", "p")
	if err == nil || !strings.Contains(err.Error(), "empty response") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateFull_RetriesEmptyThenSucceeds(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"choices":[]}`))
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	c := New(srv.URL, 5)
	c.retryWait = time.Millisecond
	r, err := c.GenerateFull(context.Background(), "m", "p")
	if err != nil || r.Text != "hi" {
		t.Fatalf("r=%+v err=%v", r, err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func TestGenerateFull_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	c := New(srv.URL, 1)
	start := time.Now()
	_, err := c.GenerateFull(context.Background(), "m", "p")
	if err == nil {
		t.Fatal("want timeout error")
	}
	if time.Since(start) > 2500*time.Millisecond {
		t.Errorf("took %v, timeout not applied", time.Since(start))
	}
}

func TestPing(t *testing.T) {
	var gotPath string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := New(srv.URL, 5)
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/health" {
		t.Errorf("path = %s", gotPath)
	}
	status = http.StatusServiceUnavailable
	if err := c.Ping(context.Background()); err == nil {
		t.Error("want error on 503 (model loading)")
	}
}

func TestHasModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gemma"},{"id":"other"}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, 5)
	if ok, err := c.HasModel(context.Background(), "gemma"); err != nil || !ok {
		t.Errorf("gemma: ok=%v err=%v", ok, err)
	}
	if ok, err := c.HasModel(context.Background(), "missing"); err != nil || ok {
		t.Errorf("missing: ok=%v err=%v", ok, err)
	}
}

func TestHasModel_StatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if _, err := New(srv.URL, 5).HasModel(context.Background(), "x"); err == nil {
		t.Error("want error")
	}
}
