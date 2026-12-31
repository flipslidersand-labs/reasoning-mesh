package qdrant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/validate"
)

type Client struct {
	endpoint string
	http     *http.Client
}

// maxSearchResponseBytes caps the response body read for Search/GetByIDs so
// an oversized or malicious Qdrant response cannot exhaust memory.
const maxSearchResponseBytes = 16 << 20 // 16 MiB

// DefaultTimeout is the HTTP client timeout used when none is configured.
const DefaultTimeout = 30 * time.Second

func New(endpoint string) *Client {
	return NewWithTimeout(endpoint, DefaultTimeout)
}

// NewWithTimeout creates a Client with a configurable HTTP timeout.
// Use a longer timeout (e.g. 120s) when upserting large batches.
func NewWithTimeout(endpoint string, timeout time.Duration) *Client {
	return &Client{
		endpoint: endpoint,
		http:     &http.Client{Timeout: timeout},
	}
}

// apiKeyTransport adds Qdrant's api-key header to every request.
// The key is sent only to host (the configured endpoint), so a redirect to
// another host does not leak it.
type apiKeyTransport struct {
	key  string
	host string
	next http.RoundTripper
}

func (t apiKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context()) // RoundTripper must not mutate the caller's request
	if req.URL.Host == t.host {
		req.Header.Set("api-key", t.key)
	} else {
		req.Header.Del("api-key") // copied from the pre-redirect request
	}
	return t.next.RoundTrip(req)
}

// WithAPIKey makes the client send key as the "api-key" header on every
// request (Qdrant authentication). An empty key leaves the client unauthenticated.
func (c *Client) WithAPIKey(key string) *Client {
	if key == "" {
		return c
	}
	next := c.http.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	host := ""
	if u, err := url.Parse(c.endpoint); err == nil {
		host = u.Host
	}
	c.http.Transport = apiKeyTransport{key: key, host: host, next: next}
	return c
}

func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("qdrant ping: status %d: %s", resp.StatusCode, body)
	}
	return nil
}

// UpsertPoint is a single point for BulkUpsert.
type UpsertPoint struct {
	ID      string         `json:"id"`
	Vector  []float32      `json:"vector"`
	Payload map[string]any `json:"payload"`
}

type upsertRequest struct {
	Points []point `json:"points"`
}

type point struct {
	ID      string         `json:"id"`
	Vector  []float32      `json:"vector"`
	Payload map[string]any `json:"payload"`
}

// BulkUpsert writes multiple points in a single HTTP PUT request.
func (c *Client) BulkUpsert(ctx context.Context, collection string, pts []UpsertPoint) error {
	if err := validate.CollectionName(collection); err != nil {
		return err
	}
	if len(pts) == 0 {
		return nil
	}
	raw := make([]point, len(pts))
	for i, p := range pts {
		raw[i] = point(p)
	}
	body, err := json.Marshal(upsertRequest{Points: raw})
	if err != nil {
		return fmt.Errorf("marshal BulkUpsert: %w", err)
	}
	url := fmt.Sprintf("%s/collections/%s/points", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("qdrant bulk upsert: status %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) Upsert(ctx context.Context, collection, id string, vector []float32, payload map[string]any) error {
	if err := validate.CollectionName(collection); err != nil {
		return err
	}
	body, err := json.Marshal(upsertRequest{
		Points: []point{{ID: id, Vector: vector, Payload: payload}},
	})
	if err != nil {
		return fmt.Errorf("marshal %T: %w", upsertRequest{}, err)
	}
	url := fmt.Sprintf("%s/collections/%s/points", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rbody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("qdrant upsert: status %d: %s", resp.StatusCode, rbody)
	}
	return nil
}

type searchRequest struct {
	Vector      []float32      `json:"vector"`
	Limit       int            `json:"limit"`
	WithPayload bool           `json:"with_payload"`
	Filter      map[string]any `json:"filter,omitempty"`
}

type SearchResult struct {
	ID      string         `json:"id"`
	Score   float64        `json:"score"`
	Payload map[string]any `json:"payload"`
}

func (c *Client) Search(ctx context.Context, collection string, vector []float32, topK int, filter map[string]any) ([]SearchResult, error) {
	if err := validate.CollectionName(collection); err != nil {
		return nil, err
	}
	body, err := json.Marshal(searchRequest{
		Vector:      vector,
		Limit:       topK,
		WithPayload: true,
		Filter:      filter,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal %T: %w", searchRequest{}, err)
	}
	url := fmt.Sprintf("%s/collections/%s/points/search", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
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
		rbody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("qdrant search: status %d: %s", resp.StatusCode, rbody)
	}

	var result struct {
		Result []SearchResult `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSearchResponseBytes)).Decode(&result); err != nil {
		return nil, err
	}
	return result.Result, nil
}

// GetByID fetches a single point by its ID.
func (c *Client) GetByID(ctx context.Context, collection, id string) ([]SearchResult, error) {
	return c.GetByIDs(ctx, collection, []string{id})
}

// GetByIDs fetches multiple points by their IDs in a single HTTP request.
func (c *Client) GetByIDs(ctx context.Context, collection string, ids []string) ([]SearchResult, error) {
	if err := validate.CollectionName(collection); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{
		"ids":          ids,
		"with_payload": true,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal GetByIDs payload: %w", err)
	}
	url := fmt.Sprintf("%s/collections/%s/points", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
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
		rbody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("qdrant get: status %d: %s", resp.StatusCode, rbody)
	}

	var result struct {
		Result []SearchResult `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSearchResponseBytes)).Decode(&result); err != nil {
		return nil, err
	}
	return result.Result, nil
}

// collectionDistance is the distance metric EnsureCollection creates and expects.
const collectionDistance = "Cosine"

// maxCollectionInfoBytes caps the GET /collections/{name} body read.
const maxCollectionInfoBytes = 1 << 20 // 1 MiB

// checkCollectionVectors verifies that an existing collection's single
// (unnamed) vector config matches vectorDim and Cosine. Named-vector
// collections are rejected: this client upserts and searches unnamed vectors.
func checkCollectionVectors(collection string, body io.Reader, vectorDim int) error {
	var info struct {
		Result struct {
			Config struct {
				Params struct {
					Vectors json.RawMessage `json:"vectors"`
				} `json:"params"`
			} `json:"config"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxCollectionInfoBytes)).Decode(&info); err != nil {
		return fmt.Errorf("qdrant collection %s: decode info: %w", collection, err)
	}
	raw := info.Result.Config.Params.Vectors
	if len(raw) == 0 || string(raw) == "null" {
		return fmt.Errorf("qdrant collection %s: response has no config.params.vectors", collection)
	}
	var vec struct {
		Size     *int   `json:"size"`
		Distance string `json:"distance"`
	}
	if err := json.Unmarshal(raw, &vec); err != nil {
		return fmt.Errorf("qdrant collection %s: decode vectors config: %w", collection, err)
	}
	if vec.Size == nil {
		return fmt.Errorf("qdrant collection %s uses named vectors, which are not supported (expected a single unnamed vector, size %d, %s)", collection, vectorDim, collectionDistance)
	}
	if *vec.Size != vectorDim {
		return fmt.Errorf("qdrant collection %s has dim %d, config dim %d (embedder.dim)", collection, *vec.Size, vectorDim)
	}
	if vec.Distance != collectionDistance {
		return fmt.Errorf("qdrant collection %s has distance %s, expected %s", collection, vec.Distance, collectionDistance)
	}
	return nil
}

// EnsureCollection checks whether the named collection exists and creates it
// if not (dim=vectorDim, distance=Cosine). An existing collection must have a
// matching single-vector config, otherwise an error is returned so a
// dimension mismatch fails at startup rather than on every upsert/search.
// Safe to call on every startup.
func (c *Client) EnsureCollection(ctx context.Context, collection string, vectorDim int) error {
	if err := validate.CollectionName(collection); err != nil {
		return err
	}
	if vectorDim <= 0 {
		return fmt.Errorf("qdrant collection %s: vector dim must be > 0, got %d", collection, vectorDim)
	}
	url := fmt.Sprintf("%s/collections/%s", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		err := checkCollectionVectors(collection, resp.Body, vectorDim)
		// Drain and close to allow Keep-Alive connection reuse.
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("qdrant collection check: status %d", resp.StatusCode)
	}

	// Create the collection
	body, err := json.Marshal(map[string]any{
		"vectors": map[string]any{
			"size":     vectorDim,
			"distance": collectionDistance,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal create collection: %w", err)
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	// 409 Conflict: another process created the collection between our GET and PUT.
	// Treat as success to make EnsureCollection idempotent under concurrent startup.
	if resp.StatusCode == http.StatusConflict {
		return nil
	}
	rbody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("qdrant create collection: status %d: %s", resp.StatusCode, rbody)
}

func (c *Client) UpdatePayload(ctx context.Context, collection, id string, payload map[string]any) error {
	if err := validate.CollectionName(collection); err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{
		"payload": payload,
		"points":  []string{id},
	})
	if err != nil {
		return fmt.Errorf("marshal UpdatePayload payload: %w", err)
	}
	url := fmt.Sprintf("%s/collections/%s/points/payload", c.endpoint, collection)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rbody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("qdrant update payload: status %d: %s", resp.StatusCode, rbody)
	}
	return nil
}
