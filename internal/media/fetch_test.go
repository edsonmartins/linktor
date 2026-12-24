package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingReader struct {
	remaining int
	read      int
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if n > r.remaining {
		n = r.remaining
	}
	for i := 0; i < n; i++ {
		p[i] = 'x'
	}
	r.remaining -= n
	r.read += n
	return n, nil
}

func TestFetchMediaWithPolicyLimit_BoundsRead(t *testing.T) {
	cr := &countingReader{remaining: 1 << 20}
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(cr)}
	_, _, err := readMediaResponse(resp, "https://cdn.example/a.png", "", 10)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Equal(t, 11, cr.read, "a leitura para no limite mais um byte")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	data, _, err := FetchMediaWithPolicyLimit(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true}, 10)
	require.NoError(t, err)
	assert.Equal(t, "0123456789", string(data))
	_, _, err = FetchMediaWithPolicyLimit(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true}, 9)
	require.ErrorIs(t, err, ErrTooLarge)
}

func TestFetchMediaWithPolicy_ActualLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		block := strings.Repeat("x", 1<<20)
		for i := 0; i < 64; i++ {
			if _, err := io.WriteString(w, block); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, "x")
	}))
	t.Cleanup(srv.Close)
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.ErrorIs(t, err, ErrTooLarge)
}

func TestFetchMediaReturnsBytesAndFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNGDATA"))
	}))
	defer srv.Close()

	data, name, err := FetchMedia(context.Background(), srv.URL+"/media/pic.png", "")
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data))
	assert.Equal(t, "pic.png", name)

	_, name, err = FetchMedia(context.Background(), srv.URL+"/media/pic.png", "custom.bin")
	require.NoError(t, err)
	assert.Equal(t, "custom.bin", name)
}

func TestFetchMediaErrorsOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	_, _, err := FetchMedia(context.Background(), srv.URL, "")
	assert.Error(t, err)
}

func TestFetchMediaErrorsOnInvalidURL(t *testing.T) {
	_, _, err := FetchMedia(context.Background(), "ftp://example.com/a.png", "")
	assert.ErrorIs(t, err, ErrInvalidURL)
	assert.Equal(t, "invalid_url", ErrorReason(err))
}

func TestFetchMediaWithPolicy_BlocksLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: false})
	assert.Error(t, err)
	assert.Equal(t, "fetch_failed", ErrorReason(err))
}

func TestFetchMediaWithPolicy_AllowsLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	data, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.NoError(t, err)
	assert.Equal(t, "ok", string(data))
}

func TestFetchMedia_TransportErrorSanitized(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	closedURL := srv.URL + "/media/a.png?exp=1&sig=secret"
	srv.Close()

	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"legacy", func() error {
			_, _, err := FetchMedia(context.Background(), closedURL, "")
			return err
		}},
		{"policy", func() error {
			_, _, err := FetchMediaWithPolicy(context.Background(), closedURL, "", egress.Policy{AllowLocal: true})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			assert.Equal(t, "media fetch failed", err.Error())
			assert.NotContains(t, err.Error(), "secret")
			assert.Equal(t, "fetch_failed", ErrorReason(err))
		})
	}
}

func TestFetchMediaWithPolicy_ContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := FetchMediaWithPolicy(ctx, srv.URL, "", egress.Policy{AllowLocal: true})
	assert.Error(t, err)
}

func TestErrorReason(t *testing.T) {
	assert.Equal(t, "", ErrorReason(nil))
	assert.Equal(t, "too_large", ErrorReason(ErrTooLarge))
	assert.Equal(t, "invalid_url", ErrorReason(ErrInvalidURL))
	assert.Equal(t, "fetch_failed", ErrorReason(errors.New("boom https://secret.example/x")))
}
