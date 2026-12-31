package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/eval"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/prompt"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/router"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/server"
)

// stubRetriever returns a fixed set of KnowledgeItems.
type stubRetriever struct {
	items []eval.KnowledgeItem
}

func (s *stubRetriever) Retrieve(_ context.Context, _ string, _ eval.TaskType, _ int) ([]eval.KnowledgeItem, error) {
	return s.items, nil
}

func buildInferServer(t *testing.T, retriever server.InferRetriever, token string) http.Handler {
	t.Helper()
	stub := &stubAdapter{name: "stub-model"}
	r := mustRouter(t, router.Config{Default: stub})
	srv, pending := server.Build(server.Config{
		Router:      r,
		Retriever:   retriever,
		BearerToken: token,
	})
	t.Cleanup(pending.Stop)
	return srv
}

// --- POST /v1/infer ---

func TestInfer_OK_NoRAG(t *testing.T) {
	srv := buildInferServer(t, nil, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "implement auth middleware", TaskType: "implementation"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d — %s", rec.Code, rec.Body.String())
	}
	var resp server.InferResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Answer == "" {
		t.Error("expected non-empty answer")
	}
	if resp.Model != "stub-model" {
		t.Errorf("want model stub-model, got %q", resp.Model)
	}
	// ナレッジが 0 件のときは feedback で参照できる ID が無いので request_id は空(#313)。
	if resp.RequestID != "" {
		t.Errorf("want empty request_id when no knowledge was used, got %q", resp.RequestID)
	}
}

// RAG が有効でも検索結果が 0 件なら pending を消費させないため request_id を返さない(#313)。
func TestInfer_EmptyRetrieval_NoRequestID(t *testing.T) {
	srv := buildInferServer(t, &stubRetriever{}, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "implement auth middleware", TaskType: "implementation"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d — %s", rec.Code, rec.Body.String())
	}
	var resp server.InferResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.RequestID != "" {
		t.Errorf("want empty request_id for 0 retrieved items, got %q", resp.RequestID)
	}
}

// スタイル文はちょうど 1 回、スタイル → 関連ナレッジ → 本文 の順で付く。
func TestInfer_ResponseStyle_OnceAndOrdered(t *testing.T) {
	retriever := &stubRetriever{items: []eval.KnowledgeItem{{ID: "ki-001", Content: "use sync.Mutex"}}}
	srv := buildInferServer(t, retriever, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "fix race condition", TaskType: "debugging"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d — %s", rec.Code, rec.Body.String())
	}
	var resp server.InferResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)

	// stubAdapter echoes the prompt it received as "answer:" + prompt.
	if n := strings.Count(resp.Answer, prompt.ResponseStyle); n != 1 {
		t.Fatalf("style appears %d times, want 1: %q", n, resp.Answer)
	}
	iStyle := strings.Index(resp.Answer, prompt.ResponseStyle)
	iKnow := strings.Index(resp.Answer, "## 関連ナレッジ")
	iBody := strings.Index(resp.Answer, "fix race condition")
	if iStyle < 0 || iKnow < 0 || iBody < 0 || !(iStyle < iKnow && iKnow < iBody) {
		t.Errorf("want style < knowledge < body, got %d, %d, %d in %q", iStyle, iKnow, iBody, resp.Answer)
	}
}

func TestInfer_OK_WithRAG(t *testing.T) {
	retriever := &stubRetriever{items: []eval.KnowledgeItem{
		{ID: "ki-001", Content: "use sync.Mutex for concurrency"},
		{ID: "ki-002", Content: "prefer context.WithTimeout"},
	}}
	srv := buildInferServer(t, retriever, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "fix race condition", TaskType: "debugging", TopK: 2})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d — %s", rec.Code, rec.Body.String())
	}
	var resp server.InferResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.KnowledgeIDs) != 2 {
		t.Errorf("want 2 knowledge_ids, got %d", len(resp.KnowledgeIDs))
	}
	if resp.KnowledgeIDs[0] != "ki-001" {
		t.Errorf("first knowledge_id = %q, want ki-001", resp.KnowledgeIDs[0])
	}
}

func TestInfer_DefaultTaskType(t *testing.T) {
	// task_type omitted → defaults to implementation
	srv := buildInferServer(t, nil, "")
	body, _ := json.Marshal(map[string]string{"prompt": "add a login endpoint"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
}

func TestInfer_EmptyPrompt(t *testing.T) {
	srv := buildInferServer(t, nil, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "   "})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestInfer_BadJSON(t *testing.T) {
	srv := buildInferServer(t, nil, "")
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader([]byte("{bad")))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestInfer_MethodNotAllowed(t *testing.T) {
	srv := buildInferServer(t, nil, "")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/infer", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("want 405, got %d", rec.Code)
	}
}

func TestInfer_BearerAuth(t *testing.T) {
	srv := buildInferServer(t, nil, "tok")
	body, _ := json.Marshal(server.InferRequest{Prompt: "hello"})

	// no token → 401
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}

	// correct token → 200
	req = httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 with token, got %d", rec.Code)
	}
}

func TestInfer_BodyTooLarge(t *testing.T) {
	srv := buildInferServer(t, nil, "")

	// Build a payload larger than 1 MiB.
	large := make([]byte, (1<<20)+1)
	for i := range large {
		large[i] = 'x'
	}
	body := `{"prompt":"` + string(large) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d", rec.Code)
	}
}

func TestInfer_InvalidTaskType(t *testing.T) {
	srv := buildInferServer(t, nil, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "hello", TaskType: "unknown-type"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for invalid task_type, got %d", rec.Code)
	}
}

// errRetriever always fails, simulating a Qdrant/embedder outage.
type errRetriever struct{}

func (errRetriever) Retrieve(_ context.Context, _ string, _ eval.TaskType, _ int) ([]eval.KnowledgeItem, error) {
	return nil, errors.New("qdrant down")
}

func TestInfer_RAGError_LoggedAndDegraded(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	srv := buildInferServer(t, errRetriever{}, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "fix race condition", TaskType: "debugging"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 (inference continues without RAG), got %d", rec.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["degraded"] != true {
		t.Errorf("want degraded=true, body = %s", rec.Body.String())
	}
	if m["answer"] == "" {
		t.Error("expected answer to still be returned")
	}
	if !strings.Contains(logBuf.String(), "qdrant down") {
		t.Errorf("RAG error not logged: %q", logBuf.String())
	}
}

func TestInfer_OK_NotDegraded(t *testing.T) {
	srv := buildInferServer(t, &stubRetriever{}, "")
	body, _ := json.Marshal(server.InferRequest{Prompt: "x", TaskType: "debugging"})
	req := httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "degraded") {
		t.Errorf("degraded must be omitted on success: %s", rec.Body.String())
	}
}

type truncAdapter struct{ truncated bool }

func (a truncAdapter) Name() string { return "trunc" }
func (a truncAdapter) Generate(context.Context, string) (router.Response, error) {
	return router.Response{Text: "cut", Model: "trunc", Truncated: a.truncated}, nil
}

func TestInfer_TruncatedFlag(t *testing.T) {
	for _, trunc := range []bool{true, false} {
		r := mustRouter(t, router.Config{Default: truncAdapter{truncated: trunc}})
		srv, pending := server.Build(server.Config{Router: r})
		t.Cleanup(pending.Stop)
		body, _ := json.Marshal(server.InferRequest{Prompt: "x", TaskType: "debugging"})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/infer", bytes.NewReader(body)))
		has := strings.Contains(rec.Body.String(), `"truncated":true`)
		if has != trunc || (!trunc && strings.Contains(rec.Body.String(), "truncated")) {
			t.Errorf("trunc=%v body=%s", trunc, rec.Body.String())
		}
	}
}
