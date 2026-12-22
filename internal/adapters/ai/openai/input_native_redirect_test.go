package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
)

func TestNativeRedirectRejectsCrossHost(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"307", http.StatusTemporaryRedirect},
		{"308", http.StatusPermanentRedirect},
	} {
		t.Run("post_"+tc.name+"_host_externo", func(t *testing.T) {
			var targetHits, originHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, ntvChatOK)
			}))
			t.Cleanup(target.Close)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				originHits.Add(1)
				http.Redirect(w, r, target.URL+r.URL.Path, tc.status)
			}))
			t.Cleanup(origin.Close)

			mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
			p := ntvProvider(t, origin.URL, true)
			resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "o POST não pode seguir para outro host")
			assert.Equal(t, int32(1), originHits.Load(), "redirect externo não dispara retry")
			assert.Equal(t, 1, mediaSrv.getsTotal(), "o anexo é buscado uma vez antes do POST")
			assert.EqualError(t, err, "OpenAI completion failed: transport error")
			for _, forbidden := range []string{target.URL, origin.URL, "127.0.0.1", ntvKey, "Location"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}

	t.Run("texto_only_host_externo", func(t *testing.T) {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, ntvChatOK)
		}))
		t.Cleanup(target.Close)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}))
		t.Cleanup(origin.Close)

		p := ntvProvider(t, origin.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.Zero(t, targetHits.Load())
		assert.EqualError(t, err, "OpenAI completion failed: transport error")
	})
}

func TestNativeRedirectAllowsSameOrigin(t *testing.T) {
	var mu sync.Mutex
	var paths, bodies []string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if r.URL.Path == "/v1/chat/completions" {
			http.Redirect(w, r, "/v1/alt", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, ntvChatOK)
	}))
	t.Cleanup(origin.Close)

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, origin.URL, true)
	resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, 1, mediaSrv.getsTotal())
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"/v1/chat/completions", "/v1/alt"}, paths)
	require.Len(t, bodies, 2)
	assert.Contains(t, bodies[1], "data:image/png;base64,", "307 same-origin reenvia o corpo")
}
