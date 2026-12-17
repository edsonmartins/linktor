package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// okChatBody is the minimal successful OpenAI-compatible completion returned
// by the test server on the 200 path.
const okChatBody = `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}]}`

func TestClient_Chat_OKDecodeErrorOmitsUpstreamValue(t *testing.T) {
	const value = "123456789012345678901234567890"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"usage":{"total_tokens":`+value+`}}`)
	}))
	defer srv.Close()

	c := newClient(srv.URL, "test-key", 0)
	_, err := c.chat(context.Background(), &chatRequest{}, "")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), value)
	var cause *json.UnmarshalTypeError
	require.ErrorAs(t, err, &cause)
	assert.Contains(t, cause.Value, value)
}

func TestClient_Chat_OKOversizedBodyStopsReading(t *testing.T) {
	const limit = 8 << 20
	body := okChatBody + strings.Repeat(" ", limit)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	var readBytes int64
	c := newClient(srv.URL, "test-key", 0)
	c.httpClient.Transport = &countingTransport{base: http.DefaultTransport, read: &readBytes}
	_, err := c.chat(context.Background(), &chatRequest{}, "")
	require.EqualError(t, err, "gateway response exceeds size limit")
	assert.EqualValues(t, limit+1, readBytes)
}

// newChatRequest builds the minimal chat request the client posts.
func newChatRequest() *chatRequest {
	return &chatRequest{
		Messages: []chatMessage{{Role: "user", Content: "ping"}},
	}
}

func TestClient_Chat_SendsAuthUAAndSession(t *testing.T) {
	tests := []struct {
		name       string
		sessionID  string
		wantHeader []string
	}{
		{name: "session header present", sessionID: "conv-1", wantHeader: []string{"conv-1"}},
		{name: "session header absent when empty", sessionID: "", wantHeader: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			captured := make(chan http.Header, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured <- r.Header.Clone()
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/chat/completions", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(okChatBody))
			}))
			defer srv.Close()

			c := newClient(srv.URL, "sk-oc-test", 0)
			resp, err := c.chat(context.Background(), newChatRequest(), tt.sessionID)

			require.NoError(t, err)
			require.NotNil(t, resp)
			require.Len(t, resp.Choices, 1)
			assert.Equal(t, "pong", resp.Choices[0].Message.Content)
			got := <-captured
			assert.Equal(t, "Bearer sk-oc-test", got.Get("Authorization"))
			assert.Equal(t, "linktor/1.0", got.Get("User-Agent"))
			assert.Equal(t, tt.wantHeader, got.Values("x-opencode-session"))
		})
	}
}

func TestClient_Chat_NormalizesEffectiveKeyAndWithholdsEcho(t *testing.T) {
	captured := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured <- r.Header.Clone()
		echo := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"AuthError","message":"invalid key %s"}}`, echo)
	}))
	defer srv.Close()

	c := newClient(srv.URL, "sk-oc-secret \t ", 0)
	_, err := c.chat(context.Background(), newChatRequest(), "conv-1")

	require.Error(t, err)
	got := <-captured
	assert.Equal(t, "Bearer sk-oc-secret", got.Get("Authorization"))
	msg := err.Error()
	assert.Contains(t, msg, "API error (401)")
	assert.Contains(t, msg, "AuthError")
	assert.Contains(t, msg, "message withheld: free text not redactable")
	assert.NotContains(t, msg, "[redacted]")
	assert.NotContains(t, msg, "invalid key")
	assert.NotContains(t, msg, "sk-oc-secret")
}

func TestClient_Chat_ParsesErrorEnvelope(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantErr    []string
		wantAbsent []string
	}{
		{
			name:       "entitlement error keeps type",
			status:     http.StatusForbidden,
			body:       `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`,
			wantErr:    []string{"API error (403)", "EntitlementError", "message withheld: free text not redactable"},
			wantAbsent: []string{"OpenCode Go subscription required."},
		},
		{
			name:       "missing session keeps type",
			status:     http.StatusBadRequest,
			body:       `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing x-opencode-session and cannot be routed efficiently."}}`,
			wantErr:    []string{"API error (400)", "MissingSessionID", "message withheld: free text not redactable"},
			wantAbsent: []string{"Request is missing x-opencode-session and cannot be routed efficiently."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			c := newClient(srv.URL, "sk-oc-test", 0)
			_, err := c.chat(context.Background(), newChatRequest(), "conv-1")

			require.Error(t, err)
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			got := diag.SanitizedUpstreamDiagnostic()
			for _, want := range tt.wantErr {
				assert.Contains(t, got, want)
			}
			for _, absent := range tt.wantAbsent {
				assert.NotContains(t, got, absent)
			}
		})
	}
}

func TestClient_Chat_WithholdsKeyInErrorBody(t *testing.T) {
	const key = "sk-oc-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"AuthError","message":"key %s was rejected"}}`, key)
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.Equal(t, "API error (401): AuthError: message withheld: free text not redactable", got)
	assert.NotContains(t, got, "[redacted]")
	assert.NotContains(t, got, "was rejected")
	assert.NotContains(t, err.Error(), key)
}

func TestClient_Chat_DoesNotPublishRawBody(t *testing.T) {
	const rawBody = "upstream exploded: <html>internal error</html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(rawBody))
	}))
	defer srv.Close()

	c := newClient(srv.URL, "sk-oc-test", 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.Contains(t, got, "API error (500)")
	assert.Contains(t, got, "body unavailable")
	assert.NotContains(t, got, rawBody)
}

func TestClient_Chat_InterruptedBodyKeepsStatusWithoutPublishingBody(t *testing.T) {
	const key = "sk-oc-secret"
	const partial = `{"error":{"message":"quota exceeded for key \u0073\u006b-oc-secret"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // drain so the abort closes cleanly
		w.Header().Set("Content-Length", "256")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(partial))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("test server does not support hijacking")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack failed: %v", err)
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.Contains(t, got, "API error (403)")
	assert.Contains(t, got, "body unavailable")
	assert.NotContains(t, got, "quota exceeded for key")
	assert.NotContains(t, got, key)
}

func TestClient_Chat_OversizedBodyLimitsReadAndDoesNotPublishBody(t *testing.T) {
	const key = "sk-oc-secret"
	var readBytes int64
	const envelope = `{"error":{"message":"don't publish this"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		// The prefix fills the budget and parses; the extra byte makes it invalid.
		_, _ = fmt.Fprintf(w, "%s%sx", envelope, strings.Repeat(" ", upstreamerr.MaxErrorBodyBytes-len(envelope)))
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	c.httpClient.Transport = &countingTransport{base: http.DefaultTransport, read: &readBytes}

	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	assert.Equal(t, int64(upstreamerr.MaxErrorBodyBytes), readBytes)

	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, http.StatusTooManyRequests, ue.StatusCode)
	assert.Contains(t, ue.Body, "body unavailable")
	assert.NotContains(t, ue.Body, "don't publish this")
}

func TestClient_Chat_BlocksCrossOriginRedirect(t *testing.T) {
	const key = "sk-oc-secret"
	var targetHits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		_, _ = w.Write([]byte(okChatBody))
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	c := newClient(origin.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	assert.Zero(t, atomic.LoadInt32(&targetHits), "redirect target must not receive the request")
	assert.NotContains(t, err.Error(), key)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Contains(t, diag.SanitizedUpstreamDiagnostic(), "transport error")
	assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), target.URL)
	assert.NotContains(t, diag.SanitizedUpstreamDiagnostic(), key)
}

func TestClient_Chat_AllowsSameOriginRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/completions" {
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte(okChatBody))
	}))
	defer srv.Close()

	c := newClient(srv.URL, "sk-oc-test", 0)
	resp, err := c.chat(context.Background(), newChatRequest(), "")

	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "pong", resp.Choices[0].Message.Content)
}

func TestClient_Chat_TransportDiagnosticOmitsLocation(t *testing.T) {
	const key = "sk-oc-secret"
	const location = "http://%zz/%73%6b-oc-secret?private=query#private-fragment"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var cause *url.Error
	require.ErrorAs(t, err, &cause)
	assert.Contains(t, cause.Error(), location)
	assert.Equal(t, "transport error", err.Error())
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Equal(t, "transport error", diag.SanitizedUpstreamDiagnostic())
}

func TestClient_Chat_InterruptedMidKeyOmitsPartialKey(t *testing.T) {
	const key = "sk-oc-midsecret"
	const fragment = `\u0073\u006b-oc-midse\u00`
	partial := `{"error":{"message":"quota exceeded for key ` + fragment
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Length", "256")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(partial))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		hj := w.(http.Hijacker)
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack failed: %v", err)
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.NotContains(t, got, "quota exceeded for key")
	assert.NotContains(t, got, fragment)
}

func TestClient_Chat_ParsedEnvelopeWithholdsDecodedKey(t *testing.T) {
	const key = `sk-"esc"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payload, err := json.Marshal(map[string]any{
			"error": map[string]any{"type": "AuthError", "message": "bad key " + key},
		})
		require.NoError(t, err)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	assert.NotContains(t, err.Error(), key)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.Equal(t, "API error (401): AuthError: message withheld: free text not redactable", got)
	assert.NotContains(t, got, "[redacted]")
	assert.NotContains(t, got, "bad key")
	assert.NotContains(t, got, key)
}

func TestClient_Chat_EnvelopeWithholdsEncodedKeys(t *testing.T) {
	const key = `sk-"esc"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])

	tests := []struct {
		name     string
		status   int
		body     string
		wantDiag string
		absent   []string
	}{
		{
			name:     "raw key in message",
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"AuthError","message":"bad key sk-oc-secret"}}`,
			wantDiag: "API error (401): AuthError: message withheld: free text not redactable",
			absent:   []string{"sk-oc-secret", "bad key"},
		},
		{
			name:     "JSON-escaped key in message",
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"AuthError","message":"bad key ` + escaped + `"}}`,
			wantDiag: "API error (401): AuthError: message withheld: free text not redactable",
			absent:   []string{key, escaped, "bad key"},
		},
		{
			name:     "unicode-escaped key in message",
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"AuthError","message":"bad key \u0073\u006b-oc-secret"}}`,
			wantDiag: "API error (401): AuthError: message withheld: free text not redactable",
			absent:   []string{"sk-oc-secret", `\u0073\u006b`, "bad key"},
		},
		{
			name:     "percent-encoded key in message",
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"AuthError","message":"bad key %73%6b-oc-secret"}}`,
			wantDiag: "API error (401): AuthError: message withheld: free text not redactable",
			absent:   []string{"sk-oc-secret", "%73%6b", "bad key"},
		},
		{
			name:     "unknown type with key",
			status:   http.StatusUnauthorized,
			body:     `{"type":"error","error":{"type":"sk-oc-secret","message":"leaked sk-oc-secret"}}`,
			wantDiag: "API error (401): message withheld: free text not redactable",
			absent:   []string{"sk-oc-secret", "leaked"},
		},
		{
			name:     "unknown type without key",
			status:   http.StatusInternalServerError,
			body:     `{"type":"error","error":{"type":"CustomGatewayError","message":"internal details"}}`,
			wantDiag: "API error (500): message withheld: free text not redactable",
			absent:   []string{"CustomGatewayError", "internal details"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			c := newClient(srv.URL, "sk-oc-test", 0)
			_, err := c.chat(context.Background(), newChatRequest(), "")

			require.Error(t, err)
			var diag interface{ SanitizedUpstreamDiagnostic() string }
			require.ErrorAs(t, err, &diag)
			got := diag.SanitizedUpstreamDiagnostic()
			assert.Equal(t, tt.wantDiag, got)
			for _, absent := range tt.absent {
				assert.NotContains(t, got, absent)
				assert.NotContains(t, err.Error(), absent)
			}
		})
	}
}

func TestClient_Chat_UnrecognizedBodyDoesNotPublishUnicodeEscapes(t *testing.T) {
	const key = "sk-oc-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"bad key \u0073\u006b-oc-secret"}`))
	}))
	defer srv.Close()

	c := newClient(srv.URL, key, 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	got := diag.SanitizedUpstreamDiagnostic()
	assert.Equal(t, "API error (401): body unavailable: redaction not guaranteed", got)
	assert.NotContains(t, err.Error(), `\u0073\u006b-oc-secret`)
	assert.NotContains(t, got, key)
}

func TestClient_TimeoutDefaultAndConfigurable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(okChatBody))
	}))
	defer srv.Close()

	assert.Equal(t, 60*time.Second, newClient(srv.URL, "sk", 0).httpClient.Timeout)

	c := newClient(srv.URL, "sk", 20*time.Millisecond)
	_, err := c.chat(context.Background(), newChatRequest(), "")

	require.Error(t, err)
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr)
	assert.True(t, urlErr.Timeout(), "expected a timeout error, got %v", err)
	assert.Equal(t, "transport error", err.Error())
}

// countingTransport wraps resp.Body so the test can count the bytes the client
// reads and verify the read budget (upstreamerr.MaxErrorBodyBytes) by count.
type countingTransport struct {
	base http.RoundTripper
	read *int64
}

func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &countingReadCloser{ReadCloser: resp.Body, read: t.read}
	return resp, nil
}

type countingReadCloser struct {
	io.ReadCloser
	read *int64
}

func (r *countingReadCloser) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	*r.read += int64(n)
	return n, err
}
