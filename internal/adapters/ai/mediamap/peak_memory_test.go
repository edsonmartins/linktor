package mediamap_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/application/service"
)

// TestWorstCaseWirePeakMemory mede o pico de HeapAlloc de uma completion custom
// de pior caso (um anexo de 64 MiB => data URL de 85,33 MiB) para confirmar o
// teto de 640 MiB/completion que sustenta AdmissionLimit = 2. Deve rodar antes
// de P1–P5; se o teto for excedido, o limite é reavaliado pelo controller.
func TestWorstCaseWirePeakMemory(t *testing.T) {
	const ceiling = 640 << 20
	const raw = 64 << 20
	minBody := int64(base64.StdEncoding.EncodedLen(raw)) // 4 × ceil(67.108.864 / 3) = 89.478.488 bytes
	var gets, posts, bodyBytes atomic.Int64
	var postHeap atomic.Uint64
	payload := make([]byte, raw)
	copy(payload, []byte("\x89PNG\r\n\x1a\n"))
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "expected GET", http.StatusMethodNotAllowed)
			return
		}
		gets.Add(1)
		_, _ = w.Write(payload)
	}))
	defer mediaSrv.Close()
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		posts.Add(1)
		// Antes de drenar o POST, o cliente ainda retém o JSON serializado.
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		postHeap.Store(m.HeapAlloc)
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			http.Error(w, "incomplete POST", http.StatusInternalServerError)
			return
		}
		bodyBytes.Store(n)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-peak","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer apiSrv.Close()

	p := openai.NewProvider(&openai.ProviderConfig{
		APIKey:              "sk-peak",
		BaseURL:             apiSrv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
	req := &service.CompletionRequest{
		Model: "m",
		Messages: []service.Message{{
			Role:    "user",
			Content: "olha",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/png", Filename: "grande.png", URL: mediaSrv.URL + "/grande.png",
			}},
		}},
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	baseline := before.HeapAlloc

	var wg sync.WaitGroup
	var peak, samples uint64
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				samples++
				peak = max(peak, m.HeapAlloc)
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := p.Complete(ctx, req)
	close(done)
	wg.Wait()
	require.NoError(t, err)
	require.Equal(t, int64(1), gets.Load())
	require.Equal(t, int64(1), posts.Load())
	require.GreaterOrEqual(t, bodyBytes.Load(), minBody, "POST sem a mídia de 64 MiB")
	require.Positive(t, samples, "nenhuma amostra periódica durante Complete")
	require.Greater(t, postHeap.Load(), baseline, "sem aumento de HeapAlloc durante o POST")

	got := max(peak, postHeap.Load()) - baseline
	t.Logf("pico HeapAlloc na completion de pior caso (64 MiB): %.1f MiB (teto %d MiB)",
		float64(got)/(1<<20), ceiling>>20)
	require.LessOrEqual(t, got, uint64(ceiling),
		"pico real excedeu o teto de 640 MiB que sustenta AdmissionLimit = 2; reavaliar o limite antes de P1–P5")
}
