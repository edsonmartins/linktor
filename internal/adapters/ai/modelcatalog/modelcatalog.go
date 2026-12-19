// Package modelcatalog fetches and caches the public model catalog of an
// OpenAI-compatible gateway (GET /models), with a startup fetch and a guarded
// lazy retry so a gateway outage degrades to an empty list instead of
// hammering the endpoint.
package modelcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/egress"
)

// maxCatalogBytes caps how much of a /models response is read into memory.
const maxCatalogBytes = 1 << 20 // 1 MiB

// FetchError is a fixed catalog fetch diagnostic: it never renders the URL or
// the underlying cause, which stays reachable through Unwrap.
type FetchError struct {
	StatusCode int // HTTP status when the gateway answered a non-200 response
	cause      error
}

// Error returns the fixed diagnostic, adding the status when the gateway
// answered a non-200 response.
func (e *FetchError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("model catalog fetch failed: unexpected status %d", e.StatusCode)
	}
	return "model catalog fetch failed"
}

// Unwrap exposes the cause for errors.Is/As checks; the rendered message stays
// fixed.
func (e *FetchError) Unwrap() error { return e.cause }

// Catalog caches the model ids exposed by a gateway's public /models endpoint.
type Catalog struct {
	modelsURL  string
	userAgent  string
	httpClient *http.Client

	mu            sync.Mutex
	models        []string
	lastAttempt   time.Time
	retryInterval time.Duration
}

// NewCatalog returns a catalog for modelsURL (public, unauthenticated).
// userAgent, when non-empty, is sent as User-Agent on every GET; no
// credentials or Authorization header are ever sent. The fetch timeout is 5s;
// the lazy retry guard is 1 minute.
func NewCatalog(modelsURL, userAgent string) *Catalog {
	return &Catalog{
		modelsURL:     modelsURL,
		userAgent:     userAgent,
		httpClient:    &http.Client{Timeout: 5 * time.Second, CheckRedirect: egress.SameOriginRedirect},
		retryInterval: time.Minute,
	}
}

// Refresh fetches modelsURL and caches the model ids on success only. Payload
// shape: {"data":[{"id":"..."},...]}; empty ids are skipped.
func (c *Catalog) Refresh(ctx context.Context) error {
	c.mu.Lock()
	c.lastAttempt = time.Now()
	c.mu.Unlock()

	models, err := c.fetch(ctx)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.models = models
	c.mu.Unlock()
	return nil
}

// Models returns the cached ids (empty slice when none). When empty and the
// retry guard elapsed, it reserves the attempt under the mutex, fetches
// outside the lock and stores on success; concurrent callers during an
// attempt return the empty list without issuing another GET.
func (c *Catalog) Models() []string {
	c.mu.Lock()
	models := c.models
	if len(models) > 0 {
		c.mu.Unlock()
		return append([]string{}, models...)
	}
	if time.Since(c.lastAttempt) < c.retryInterval {
		c.mu.Unlock()
		return []string{}
	}
	c.lastAttempt = time.Now()
	c.mu.Unlock()

	if refreshed, err := c.fetch(context.Background()); err == nil {
		c.mu.Lock()
		c.models = refreshed
		c.mu.Unlock()
	}

	c.mu.Lock()
	models = c.models
	c.mu.Unlock()
	return append([]string{}, models...)
}

// ModelsWithoutKey excludes IDs containing the inference credential before
// they are exposed to callers. Catalog requests themselves remain unauthenticated.
func (c *Catalog) ModelsWithoutKey(apiKey string) []string {
	keyForms := upstreamerr.NewKeyForms(apiKey)
	return slices.DeleteFunc(c.Models(), func(id string) bool {
		return keyForms.Contains(id)
	})
}

// fetch GETs modelsURL and parses {"data":[{"id":"..."},...]}, skipping empty
// ids. The request is public: User-Agent is sent only when configured and no
// Authorization header is ever set.
func (c *Catalog) fetch(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.modelsURL, nil)
	if err != nil {
		return nil, &FetchError{cause: err}
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &FetchError{cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &FetchError{StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err != nil {
		return nil, &FetchError{cause: err}
	}
	if len(body) > maxCatalogBytes {
		return nil, &FetchError{}
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, &FetchError{cause: err}
	}
	models := make([]string, 0, len(payload.Data))
	for _, entry := range payload.Data {
		if entry.ID != "" {
			models = append(models, entry.ID)
		}
	}
	return models, nil
}
