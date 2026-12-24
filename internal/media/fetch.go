package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/egress"
)

var (
	// ErrTooLarge marks a media response above MaxMediaBytes.
	ErrTooLarge = errors.New("media exceeds maximum size")
	// ErrInvalidURL marks a malformed or non-http(s) media URL.
	ErrInvalidURL = errors.New("invalid media URL")
	// errFetchFailed is the sanitized transport error: it never wraps
	// *url.Error (which embeds the URL and any query signature).
	errFetchFailed = errors.New("media fetch failed")
)

// fetchClient is the legacy sender client (no egress policy).
var fetchClient = &http.Client{Timeout: 60 * time.Second}

// FetchMedia preserves the legacy sender behavior: a simple HTTP client and the
// 64 MiB cap, used by channel senders for Linktor-hosted media.
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error) {
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, "", errFetchFailed
	}
	return readMediaResponse(resp, mediaURL, fallbackName, MaxMediaBytes)
}

// FetchMediaWithPolicy downloads media through the egress policy client. The
// request honors ctx cancellation/deadline; the client timeout is only an
// upper bound for one request.
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error) {
	return FetchMediaWithPolicyLimit(ctx, mediaURL, fallbackName, policy, MaxMediaBytes)
}

// FetchMediaWithPolicyLimit downloads media through the egress policy client
// with a byte cap of limit (clamped to MaxMediaBytes). A larger body returns
// ErrTooLarge without being read in full.
func FetchMediaWithPolicyLimit(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy, limit int) ([]byte, string, error) {
	if limit < 0 {
		limit = 0
	}
	if limit > MaxMediaBytes {
		limit = MaxMediaBytes
	}
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	client := egress.NewHTTPClient(policy, 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errFetchFailed
	}
	return readMediaResponse(resp, mediaURL, fallbackName, limit)
}

func newFetchRequest(ctx context.Context, mediaURL string) (*http.Request, error) {
	u, err := url.Parse(strings.TrimSpace(mediaURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrInvalidURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrInvalidURL
	}
	return req, nil
}

func readMediaResponse(resp *http.Response, mediaURL, fallbackName string, limit int) ([]byte, string, error) {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("media fetch returned %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", fmt.Errorf("media read failed")
	}
	if len(data) > limit {
		return nil, "", fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, limit)
	}
	return data, mediaFilename(mediaURL, fallbackName), nil
}

func mediaFilename(mediaURL, fallbackName string) string {
	if fallbackName != "" {
		return fallbackName
	}
	if u, err := url.Parse(mediaURL); err == nil {
		if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
			return base
		}
	}
	return "file"
}

// ErrorReason maps a fetch error to a bounded, URL-free reason for logs.
func ErrorReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrInvalidURL):
		return "invalid_url"
	default:
		return "fetch_failed"
	}
}
