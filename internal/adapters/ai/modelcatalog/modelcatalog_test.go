package modelcatalog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalog_Refresh_ParsesDataIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"a"},{"id":""},{"id":"b"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))
	assert.Equal(t, []string{"a", "b"}, c.Models())
}

func TestCatalog_Refresh_RedirectConfinedToOrigin(t *testing.T) {
	var destinationHits atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationHits.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"id":"other-origin"}]}`)
	}))
	defer destination.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/same-origin", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"same-origin"}]}`)
	})
	mux.HandleFunc("/models", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/same-origin", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/other-origin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	})
	gateway := httptest.NewServer(mux)
	defer gateway.Close()

	same := NewCatalog(gateway.URL+"/models", "")
	require.NoError(t, same.Refresh(context.Background()))
	assert.Equal(t, []string{"same-origin"}, same.Models())

	other := NewCatalog(gateway.URL+"/other-origin", "")
	err := other.Refresh(context.Background())
	assert.Zero(t, destinationHits.Load())
	require.Error(t, err)
	assert.Empty(t, other.Models())
}

func TestCatalog_Refresh_ErrorOnNonOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.Error(t, c.Refresh(context.Background()))
	models := c.Models()
	assert.NotNil(t, models)
	assert.Empty(t, models)
}

func TestCatalog_Refresh_CachesSuccessOnly(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"a"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.Error(t, c.Refresh(context.Background()))
	assert.Empty(t, c.Models())
	require.NoError(t, c.Refresh(context.Background()))
	assert.Equal(t, []string{"a"}, c.Models())
}

func TestCatalog_Models_LazyRetryGuard(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"a"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.Error(t, c.Refresh(context.Background()))
	require.EqualValues(t, 1, atomic.LoadInt32(&hits))

	models := c.Models()
	assert.NotNil(t, models)
	assert.Empty(t, models)
	assert.EqualValues(t, 1, atomic.LoadInt32(&hits), "Models() must not refetch while the retry guard is active")

	c.mu.Lock()
	c.lastAttempt = time.Now().Add(-2 * c.retryInterval)
	c.mu.Unlock()

	assert.Equal(t, []string{"a"}, c.Models())
	assert.EqualValues(t, 2, atomic.LoadInt32(&hits))
}

func TestCatalog_Models_CachedNoRefetch(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"a"},{"id":"b"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))
	require.EqualValues(t, 1, atomic.LoadInt32(&hits))

	for i := 0; i < 3; i++ {
		assert.Equal(t, []string{"a", "b"}, c.Models())
	}
	assert.EqualValues(t, 1, atomic.LoadInt32(&hits))
}

func TestCatalog_Models_ConcurrentRetrySingleFetch(t *testing.T) {
	const (
		callers  = 10
		watchdog = 10 * time.Second
	)

	var hits int32
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRetry) }) }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&hits, 1) {
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
		case 2:
			close(retryStarted)
			<-releaseRetry
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"a"}]}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(func() {
		release()
		srv.Close()
	})

	c := NewCatalog(srv.URL, "")
	c.httpClient.Timeout = 0
	require.Error(t, c.Refresh(context.Background()))

	c.mu.Lock()
	c.lastAttempt = time.Now().Add(-2 * c.retryInterval)
	c.mu.Unlock()

	first := make(chan []string, 1)
	go func() { first <- c.Models() }()

	select {
	case <-retryStarted:
	case <-time.After(watchdog):
		t.Fatal("deadlock: lazy retry GET never started")
	}

	start := make(chan struct{})
	results := make(chan []string, callers)
	for i := 0; i < callers; i++ {
		go func() {
			<-start
			results <- c.Models()
		}()
	}
	close(start)

	for i := 0; i < callers; i++ {
		select {
		case got := <-results:
			assert.NotNil(t, got)
			assert.Empty(t, got)
		case <-time.After(watchdog):
			t.Fatal("deadlock: concurrent Models() caller stuck while the retry GET is in flight")
		}
	}
	assert.EqualValues(t, 2, atomic.LoadInt32(&hits), "concurrent callers must not issue extra GETs")

	release()

	select {
	case got := <-first:
		assert.Equal(t, []string{"a"}, got)
	case <-time.After(watchdog):
		t.Fatal("deadlock: first Models() caller stuck after release")
	}

	assert.Equal(t, []string{"a"}, c.Models())
	assert.EqualValues(t, 2, atomic.LoadInt32(&hits))
}

func TestCatalog_Refresh_RejectsOversizedBody(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if atomic.AddInt32(&calls, 1) == 1 {
			io.WriteString(w, `{"data":[{"id":"a"}]}`)
			return
		}
		io.WriteString(w, `{"data":[{"id":"`+strings.Repeat("x", maxCatalogBytes)+`"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))
	require.Equal(t, []string{"a"}, c.Models())

	require.Error(t, c.Refresh(context.Background()))
	assert.Equal(t, []string{"a"}, c.Models(), "failed refresh must leave the cache unchanged")

	fresh := NewCatalog(srv.URL, "")
	require.Error(t, fresh.Refresh(context.Background()))
	assert.Empty(t, fresh.Models())
}

func TestCatalog_Refresh_RejectsTrailingGarbage(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if atomic.AddInt32(&calls, 1) == 1 {
			io.WriteString(w, `{"data":[{"id":"a"}]}`)
			return
		}
		io.WriteString(w, `{"data":[{"id":"b"}]} {"data":[{"id":"c"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))
	require.Equal(t, []string{"a"}, c.Models())

	require.Error(t, c.Refresh(context.Background()))
	assert.Equal(t, []string{"a"}, c.Models(), "failed refresh must leave the cache unchanged")

	fresh := NewCatalog(srv.URL, "")
	require.Error(t, fresh.Refresh(context.Background()))
	assert.Empty(t, fresh.Models())
}

func TestCatalog_Refresh_SendsUserAgentWithoutAuth(t *testing.T) {
	requests := make(chan *http.Request, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"a"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "linktor/1.0")
	require.NoError(t, c.Refresh(context.Background()))
	req := <-requests
	assert.Equal(t, "linktor/1.0", req.Header.Get("User-Agent"))
	assert.NotContains(t, req.Header, "Authorization")

	c = NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))
	req = <-requests
	assert.NotContains(t, req.Header, "Authorization")
}

func TestCatalog_Refresh_TransportErrorOmitsURLAndCause(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // connection refused: net/http's error carries the URL and cause

	c := NewCatalog(srv.URL+"/private-gateway-path?token=sk-catalog-secret", "")
	err := c.Refresh(context.Background())

	require.Error(t, err)
	assert.Equal(t, "model catalog fetch failed", err.Error())
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr, "cause must stay reachable programmatically")
	assert.Contains(t, urlErr.Error(), "private-gateway-path")
	for _, forbidden := range []string{srv.URL, "private-gateway-path", "sk-catalog-secret", "http://", "refused", "dial", "connect"} {
		assert.NotContains(t, err.Error(), forbidden)
	}
}

func TestCatalog_Refresh_RedirectErrorOmitsLocation(t *testing.T) {
	const location = "http://%zz/private-location?token=sk-catalog-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL+"/models", "")
	err := c.Refresh(context.Background())

	require.Error(t, err)
	assert.Equal(t, "model catalog fetch failed", err.Error())
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr)
	for _, forbidden := range []string{srv.URL, location, "private-location", "sk-catalog-secret", "%zz", "http://"} {
		assert.NotContains(t, err.Error(), forbidden)
	}
}

func TestCatalog_Refresh_NonOKOmitsURLKeepsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL+"/private-gateway-path", "")
	err := c.Refresh(context.Background())

	require.Error(t, err)
	assert.Equal(t, "model catalog fetch failed: unexpected status 500", err.Error())
	assert.NotContains(t, err.Error(), srv.URL)
	assert.NotContains(t, err.Error(), "private-gateway-path")
}

func TestCatalog_Refresh_DecodeErrorOmitsBodyAndURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `not json sk-catalog-secret`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL+"/private-gateway-path", "")
	err := c.Refresh(context.Background())

	require.Error(t, err)
	assert.Equal(t, "model catalog fetch failed", err.Error())
	var syntaxErr *json.SyntaxError
	require.ErrorAs(t, err, &syntaxErr, "cause must stay reachable programmatically")
	for _, forbidden := range []string{srv.URL, "private-gateway-path", "sk-catalog-secret", "not json", "invalid character"} {
		assert.NotContains(t, err.Error(), forbidden)
	}
}

func TestCatalog_ModelsWithoutKey_BlocksLiteralJSONAndURLForms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"sk-cat/secret"},{"id":"sk-cat\\/secret"},{"id":"sk-cat%2Fsecret"},{"id":"%73k-cat/secret"},{"id":"public"}]}`)
	}))
	defer srv.Close()

	c := NewCatalog(srv.URL, "")
	require.NoError(t, c.Refresh(context.Background()))

	assert.Equal(t, []string{"public"}, c.ModelsWithoutKey("sk-cat/secret \t"))
}
