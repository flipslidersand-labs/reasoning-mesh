package trigger_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/eval"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/knowledge"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/qdrant"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/trigger"
)

// validUUID is a well-formed UUID v4 used throughout feedback tests.
const validUUID1 = "550e8400-e29b-41d4-a716-446655440000"
const validUUID2 = "6ba7b810-9dad-41d1-80b4-00c04fd430c8"
const validUUID3 = "f47ac10b-58cc-4372-a567-0e02b2c3d479"

func boolPtr(b bool) *bool { return &b }

func newTestUpdater() *knowledge.ScoreUpdater {
	return knowledge.NewScoreUpdater((*qdrant.Client)(nil), "test", 8)
}

// feedbackRequest builds a POST /v1/feedback request with the shared test
// TestMain (in handler_test.go) sets LLMO_TRIGGER_TOKEN to "test-token" for
// the whole test binary, so authorized requests carry that bearer token.
func feedbackRequest(body []byte, token string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/feedback", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestFeedbackHandler_OK(t *testing.T) {
	u := newTestUpdater()
	u.Start()
	defer u.Stop()

	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{
		KnowledgeIDs: []string{validUUID1},
		Outcome:      boolPtr(true),
		Evaluator:    "ci",
	})
	req := feedbackRequest(body, "test-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("want 202, got %d", rec.Code)
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp["status"] != "accepted" {
		t.Errorf("status = %v", resp["status"])
	}
}

func TestFeedbackHandler_Unauthorized_MissingToken(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: []string{validUUID1}, Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestFeedbackHandler_Unauthorized_WrongToken(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: []string{validUUID1}, Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "wrong-token"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestFeedbackHandler_DedicatedToken(t *testing.T) {
	t.Setenv("LLMO_FEEDBACK_TOKEN", "fb-token")
	u := newTestUpdater()
	u.Start()
	defer u.Stop()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: []string{validUUID1}, Outcome: boolPtr(true)})

	// The trigger token must no longer be accepted once a dedicated token is set.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("trigger token with feedback token set: want 401, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "fb-token"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("feedback token: want 202, got %d", rec.Code)
	}
}

func TestFeedbackHandler_FallbackToTriggerToken(t *testing.T) {
	t.Setenv("LLMO_FEEDBACK_TOKEN", "")
	u := newTestUpdater()
	u.Start()
	defer u.Stop()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: []string{validUUID1}, Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("fallback: want 202, got %d", rec.Code)
	}
}

func TestFeedbackHandler_MissingIDs(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: nil, Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestFeedbackHandler_InvalidKnowledgeID(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{
		KnowledgeIDs: []string{"id-001"}, // not a UUID
		Outcome:      boolPtr(true),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for invalid knowledge_id, got %d", rec.Code)
	}
}

func TestFeedbackHandler_Evaluator(t *testing.T) {
	u := knowledge.NewScoreUpdater(nil, "test", 8)
	h := trigger.NewFeedbackHandler(u, nil)

	body, _ := json.Marshal(trigger.FeedbackRequest{
		KnowledgeIDs: []string{validUUID1},
		Outcome:      boolPtr(false),
		Evaluator:    "eval",
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("want 202, got %d", rec.Code)
	}
}

func TestFeedbackHandler_MethodNotAllowed(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/feedback", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("want 405, got %d", rec.Code)
	}
}

func TestFeedbackHandler_BadJSON(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest([]byte("{bad"), "test-token"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestFeedbackHandler_ResponseCountMatchesIDs(t *testing.T) {
	u := newTestUpdater()
	u.Start()
	defer u.Stop()

	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{
		KnowledgeIDs: []string{validUUID1, validUUID2, validUUID3},
		Outcome:      boolPtr(true),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))

	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if count, _ := resp["count"].(float64); int(count) != 3 {
		t.Errorf("want count=3, got %v", resp["count"])
	}
}

// stubPending is a minimal PendingLookup for testing request_id resolution.
type stubPending struct{ ids []string }

func (s *stubPending) Claim(_ string) ([]string, bool) { return s.ids, false }
func (s *stubPending) Commit(_ string)                 {}
func (s *stubPending) Release(_ string)                {}

func TestFeedbackHandler_RequestIDResolution(t *testing.T) {
	u := newTestUpdater()
	u.Start()
	defer u.Stop()

	// IDs from the pending store are already internally generated — they bypass
	// the UUID validation (only directly provided knowledge_ids are validated).
	pending := &stubPending{ids: []string{"id-from-store"}}
	h := trigger.NewFeedbackHandler(u, pending)
	body, _ := json.Marshal(trigger.FeedbackRequest{RequestID: "req-001", Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("want 202, got %d — %s", rec.Code, rec.Body.String())
	}
}

func TestFeedbackHandler_RequestIDNotFound(t *testing.T) {
	u := newTestUpdater()
	h := trigger.NewFeedbackHandler(u, &stubPending{ids: nil})
	body, _ := json.Marshal(trigger.FeedbackRequest{RequestID: "unknown", Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 when request_id not found, got %d", rec.Code)
	}
}

// consumingPending mimics server.PendingStore: Claim reserves the entry,
// Commit removes it, Release keeps it for a retry.
type consumingPending struct{ m map[string][]string }

func (c *consumingPending) Claim(id string) ([]string, bool) { return c.m[id], false }
func (c *consumingPending) Commit(id string)                 { delete(c.m, id) }
func (c *consumingPending) Release(_ string)                 {}

// busyPending always reports the request_id as in flight.
type busyPending struct{}

func (busyPending) Claim(_ string) ([]string, bool) { return nil, true }
func (busyPending) Commit(_ string)                 {}
func (busyPending) Release(_ string)                { panic("Release must not be called when busy") }

// A busy request_id must yield 503 (retryable) and never reach the updater.
func TestFeedbackHandler_BusyRequestID503(t *testing.T) {
	u := knowledge.NewScoreUpdater((*qdrant.Client)(nil), "test", 1) // not started
	defer u.Stop()
	h := trigger.NewFeedbackHandler(u, busyPending{})
	body, _ := json.Marshal(trigger.FeedbackRequest{RequestID: "req-1", Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
	// The single buffer slot must still be free: Send was not called.
	if !u.Send(knowledge.FeedbackEvent{KnowledgeIDs: []string{validUUID1}, Outcome: true}) {
		t.Fatal("updater buffer was consumed; Send must not be called when busy")
	}
}

// Regression for #257: a 503 (buffer full) must not burn the request_id, so a
// retry with the same request_id succeeds once the buffer has room; after a
// success the request_id is consumed (no double submission).
func TestFeedbackHandler_RequestIDRetryAfter503(t *testing.T) {
	u := knowledge.NewScoreUpdater((*qdrant.Client)(nil), "test", 1) // not started: buffer stays full
	defer u.Stop()
	pending := &consumingPending{m: map[string][]string{"req-1": {"id-from-store"}}}
	h := trigger.NewFeedbackHandler(u, pending)

	do := func(b trigger.FeedbackRequest) int {
		body, _ := json.Marshal(b)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
		return rec.Code
	}

	// Fill the single buffer slot with a direct-ID feedback.
	if code := do(trigger.FeedbackRequest{KnowledgeIDs: []string{validUUID1}, Outcome: boolPtr(true)}); code != http.StatusAccepted {
		t.Fatalf("fill: want 202, got %d", code)
	}
	if code := do(trigger.FeedbackRequest{RequestID: "req-1", Outcome: boolPtr(true)}); code != http.StatusServiceUnavailable {
		t.Fatalf("full buffer: want 503, got %d", code)
	}

	u.Start() // drain the buffer (asynchronously)
	code := 0
	for i := 0; i < 100; i++ {
		if code = do(trigger.FeedbackRequest{RequestID: "req-1", Outcome: boolPtr(true)}); code != http.StatusServiceUnavailable {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code != http.StatusAccepted {
		t.Fatalf("retry after 503: want 202, got %d", code)
	}
	if code := do(trigger.FeedbackRequest{RequestID: "req-1", Outcome: boolPtr(true)}); code != http.StatusBadRequest {
		t.Fatalf("after success: want 400 (consumed), got %d", code)
	}
}

// A sha256-derived (hyphen-less, non-v4) ID must be accepted and reach Qdrant
// in the hyphenated lowercase form Qdrant uses as point ID.
func TestFeedbackHandler_DeterministicIDRoundTrip(t *testing.T) {
	raw := knowledge.ExportedDeterministicID(eval.TaskType("debugging"), "content")
	var mu sync.Mutex
	var got []string
	qs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			IDs []string `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, b.IDs...)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"result":[]}`))
	}))
	defer qs.Close()

	u := knowledge.NewScoreUpdater(qdrant.New(qs.URL), "test", 8)
	u.Start()
	h := trigger.NewFeedbackHandler(u, nil)
	body, _ := json.Marshal(trigger.FeedbackRequest{KnowledgeIDs: []string{raw}, Outcome: boolPtr(true)})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, feedbackRequest(body, "test-token"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("want 202 for sha256-derived id, got %d", rec.Code)
	}
	want := raw[0:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:]
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	u.Stop()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("qdrant got ids %v, want [%s]", got, want)
	}
}

// Regression for #266: a missing/null/typo'd outcome must be rejected with 400
// (not recorded as a failure) and must not consume the pending request_id, so
// the client can resend a corrected body.
func TestFeedbackHandler_InvalidOutcomeRejectedWithoutConsumingPending(t *testing.T) {
	cases := map[string]string{
		"omitted":       `{"request_id":"req-1"}`,
		"null":          `{"request_id":"req-1","outcome":null}`,
		"typo_field":    `{"request_id":"req-1","outcom":true}`,
		"unknown_extra": `{"request_id":"req-1","outcome":true,"bogus":1}`,
		"wrong_type":    `{"request_id":"req-1","outcome":"true"}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			u := newTestUpdater()
			u.Start()
			defer u.Stop()
			pending := &consumingPending{m: map[string][]string{"req-1": {"id-from-store"}}}
			h := trigger.NewFeedbackHandler(u, pending)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, feedbackRequest([]byte(raw), "test-token"))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d", rec.Code)
			}
			if len(pending.m["req-1"]) != 1 {
				t.Fatalf("pending was consumed by a rejected request")
			}

			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, feedbackRequest([]byte(`{"request_id":"req-1","outcome":false}`), "test-token"))
			if rec.Code != http.StatusAccepted {
				t.Fatalf("resend with valid body: want 202, got %d", rec.Code)
			}
		})
	}
}
