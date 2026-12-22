package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// v6BodyBudget is the custom completion JSON body budget (R8): 88 MiB per
// direction, checked before POST on requests and bounded on response reads.
const v6BodyBudget = 88 << 20

const (
	v6ChatRequestPrefix = `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	v6CompletionPrefix  = `{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":1}}`
	v6HTTPSecret        = "sk-upstream-secret-42"
)

func TestV6HTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Non-200 bodies carrying a secret: the custom transport must expose the
	// status through the typed error (even after wrapping) without reflecting
	// the body, and the legacy custom routes must stay sanitized too.
	for _, status := range []int{http.StatusUnauthorized, http.StatusUnprocessableEntity, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("non-200 %d", status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = fmt.Fprintf(w, `{"error":{"message":"upstream said %s"}}`, v6HTTPSecret)
			}))
			defer srv.Close()

			c := v6HTTPClient(t, srv.URL)
			var dest json.RawMessage
			err := c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, false)
			require.Error(t, err)

			wrapped := fmt.Errorf("OpenAI completion failed: %w", err)
			var statusErr *APIStatusError
			require.ErrorAs(t, wrapped, &statusErr)
			assert.Equal(t, status, statusErr.StatusCode)
			assert.NotContains(t, wrapped.Error(), v6HTTPSecret)
			if status == http.StatusUnauthorized {
				assert.EqualError(t, err, "API error (401)")
			}

			_, legacyErr := c.CreateChatCompletion(ctx, &ChatCompletionRequest{Model: "m"})
			require.Error(t, legacyErr)
			assert.NotContains(t, legacyErr.Error(), v6HTTPSecret)
			_, embedErr := c.CreateEmbedding(ctx, &EmbeddingRequest{Model: "m", Input: "hi"})
			require.Error(t, embedErr)
			assert.NotContains(t, embedErr.Error(), v6HTTPSecret)
		})
	}

	t.Run("allowLocal mirrors config", func(t *testing.T) {
		for _, allowLocal := range []bool{true, false} {
			c := NewClient(&ClientConfig{
				APIKey:              "sk-test-key",
				BaseURL:             "http://127.0.0.1:1/v1/",
				CustomEndpoint:      true,
				AllowLocalEndpoints: allowLocal,
			})
			assert.Equal(t, allowLocal, c.allowLocal)
		}
	})

	// Request direction: valid JSON padded with spaces to exactly the budget
	// passes; one byte over is rejected before the request reaches the server.
	t.Run("request body budget", func(t *testing.T) {
		received := make(chan int64, 4)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n, _ := io.Copy(io.Discard, r.Body)
			received <- n
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, v6CompletionPrefix)
		}))
		defer srv.Close()

		c := v6HTTPClient(t, srv.URL)
		var dest json.RawMessage

		atLimit := v6PaddedBody(v6BodyBudget)
		require.Len(t, atLimit, v6BodyBudget)
		require.NoError(t, c.postCompletion(ctx, "/chat/completions", atLimit, &dest, false))
		assert.EqualValues(t, v6BodyBudget, <-received)

		over := v6PaddedBody(v6BodyBudget + 1)
		require.Len(t, over, v6BodyBudget+1)
		require.Error(t, c.postCompletion(ctx, "/chat/completions", over, &dest, false))
		select {
		case n := <-received:
			t.Fatalf("request over the budget reached the server (%d bytes)", n)
		default:
		}
	})

	t.Run("response body at budget passes", func(t *testing.T) {
		srv := v6PaddedResponseServer(t, v6BodyBudget)
		c := v6HTTPClient(t, srv.URL)
		var dest json.RawMessage
		require.NoError(t, c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, false))
		assert.NotEmpty(t, dest)
	})

	// The padded stream carries no Content-Length: the excess must still be
	// rejected by the bounded read alone.
	t.Run("response body over budget rejected without Content-Length", func(t *testing.T) {
		srv := v6PaddedResponseServer(t, v6BodyBudget+1)
		c := v6HTTPClient(t, srv.URL)
		var dest json.RawMessage
		require.Error(t, c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, false))
	})

	t.Run("legacy helper caps reads at 4 MiB", func(t *testing.T) {
		body := []byte(v6ChatRequestPrefix)
		var dest json.RawMessage

		acceptSrv := v6PaddedResponseServer(t, 4<<20)
		accept := v6HTTPClient(t, acceptSrv.URL)
		require.NoError(t, accept.postCustom(ctx, "/chat/completions", body, &dest))

		rejectSrv := v6PaddedResponseServer(t, 4<<20+1)
		reject := v6HTTPClient(t, rejectSrv.URL)
		require.Error(t, reject.postCustom(ctx, "/chat/completions", body, &dest))
	})

	// A 200 with no Content-Length and an 89 MiB counter body: the bounded
	// read must fail after exactly budget+1 bytes, not read the whole body.
	t.Run("oversized 200 body stops after budget+1 bytes", func(t *testing.T) {
		c := v6HTTPClient(t, "http://127.0.0.1:1")
		var read int64
		c.httpClient.Transport = &v6FixedResponseRT{body: &v6CountingBody{remaining: 89 << 20, read: &read}}

		var dest json.RawMessage
		require.Error(t, c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, false))
		assert.EqualValues(t, (88<<20)+1, read, "the read must stop exactly one byte past the budget")
	})

	// R9/revision 2: only canonical lowercase UUIDs may reach log fields; an
	// empty id, an uppercase UUID or a signed URL must not produce one.
	t.Run("logMessageIDField keeps only canonical UUIDs", func(t *testing.T) {
		const canonical = "550e8400-e29b-41d4-a716-446655440000"
		fields := logMessageIDField(canonical)
		require.Len(t, fields, 1)
		assert.Equal(t, "message_id", fields[0].Key)
		assert.Equal(t, canonical, fields[0].String)

		for _, rejected := range []string{
			"",
			"550E8400-E29B-41D4-A716-446655440000",
			"https://example.com/msg/" + canonical + "?X-Amz-Signature=deadbeef",
		} {
			assert.Empty(t, logMessageIDField(rejected), "input %q must not produce a field", rejected)
		}
	})

	// ScanCompletionJSON semantics before the decode (R8/R9): the 32.768-token
	// cap holds for both strict modes, a tokenless duplicate passes Chat but
	// fails Responses, and a reflected credential fails both.
	for _, sc := range []struct {
		name   string
		strict bool
	}{
		{"chat", false},
		{"responses", true},
	} {
		t.Run("token cap at 32766 tokens passes/"+sc.name, func(t *testing.T) {
			srv := v6ScanServer(t, v6ZeroArray(32766))
			c := v6HTTPClient(t, srv.URL)
			var dest json.RawMessage
			require.NoError(t, c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, sc.strict))
			assert.NotEmpty(t, dest)
		})

		t.Run("token cap over fails before decode/"+sc.name, func(t *testing.T) {
			srv := v6ScanServer(t, v6ZeroArray(32767))
			c := v6HTTPClient(t, srv.URL)
			var dest json.RawMessage
			err := c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, sc.strict)
			require.ErrorIs(t, err, custombody.ErrInvalidResponse)
			assert.Empty(t, dest, "the scan must reject before the decode fills the destination")
		})

		t.Run("tokenless duplicate key/"+sc.name, func(t *testing.T) {
			srv := v6ScanServer(t, []byte(`{"a":1,"a":2}`))
			c := v6HTTPKeylessClient(t, srv.URL)
			var dest json.RawMessage
			err := c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, sc.strict)
			if sc.strict {
				require.ErrorIs(t, err, custombody.ErrInvalidResponse)
				assert.Empty(t, dest)
			} else {
				require.NoError(t, err)
				assert.Equal(t, json.RawMessage(`{"a":1,"a":2}`), dest)
			}
		})

		t.Run("reflected key/"+sc.name, func(t *testing.T) {
			srv := v6ScanServer(t, []byte(`{"model":"m","note":"sk-test-key"}`))
			c := v6HTTPClient(t, srv.URL)
			var dest json.RawMessage
			err := c.postCompletion(ctx, "/chat/completions", []byte(v6ChatRequestPrefix), &dest, sc.strict)
			require.ErrorIs(t, err, custombody.ErrCredentialLeak)
			assert.Empty(t, dest)
		})
	}
}

func v6HTTPClient(t *testing.T, serverURL string) *Client {
	t.Helper()
	return NewClient(&ClientConfig{
		APIKey:              "sk-test-key",
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             2 * time.Minute,
	})
}

func v6HTTPKeylessClient(t *testing.T, serverURL string) *Client {
	t.Helper()
	return NewClient(&ClientConfig{
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             2 * time.Minute,
	})
}

func v6ScanServer(t *testing.T, body []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func v6PaddedResponseServer(t *testing.T, total int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v6WritePaddedJSON(w, v6CompletionPrefix, total)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// v6PaddedBody builds valid JSON padded with spaces to exactly total bytes.
func v6PaddedBody(total int) []byte {
	body := []byte(v6ChatRequestPrefix)
	padded := make([]byte, total)
	copy(padded, body)
	for i := len(body); i < len(padded); i++ {
		padded[i] = ' '
	}
	return padded
}

// v6ZeroArray builds [0,0,...] with the given number of elements.
func v6ZeroArray(elements int) []byte {
	buf := make([]byte, 0, elements+2)
	buf = append(buf, '[')
	for i := 0; i < elements; i++ {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, '0')
	}
	return append(buf, ']')
}

// v6WritePaddedJSON writes a valid JSON object padded with spaces to exactly
// total bytes. It flushes right after the prefix so the server streams the
// body chunked, with no Content-Length.
func v6WritePaddedJSON(w http.ResponseWriter, prefix string, total int) {
	_, _ = io.WriteString(w, prefix)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	_, _ = io.CopyN(w, v6SpaceReader{}, int64(total-len(prefix)))
}

type v6SpaceReader struct{}

func (v6SpaceReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

// v6CountingBody streams remaining bytes as spaces and counts every byte the
// client reads from it.
type v6CountingBody struct {
	remaining int64
	read      *int64
}

func (b *v6CountingBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	for i := range p {
		p[i] = ' '
	}
	*b.read += int64(len(p))
	b.remaining -= int64(len(p))
	return len(p), nil
}

func (b *v6CountingBody) Close() error { return nil }

// v6FixedResponseRT answers every request with one fabricated 200 response
// carrying no Content-Length, so the test controls the exact body stream.
type v6FixedResponseRT struct {
	body io.ReadCloser
}

func (rt *v6FixedResponseRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       rt.body,
		Request:    req,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
	}, nil
}
