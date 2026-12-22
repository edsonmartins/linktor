package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 16 fixa os limites de R7/R8 no caminho público p.Complete (A4/A5):
// orçamento de 88 MiB por direção apenas em completion custom (leitura de
// resposta limitada a 4 MiB elsewhere permanece para embeddings/Chat direto
// custom), varredura de 32.768 tokens JSON e o slot único por processo.
const (
	v6bgKey    = "sk-v6bg-key"
	v6bgModel  = "v6bg-model"
	v6bgBudget = 88 << 20 // R8: orçamento de completion custom por direção

	// v6bgAbove4MiB cruza o teto de leitura de 4 MiB das demais rotas custom.
	v6bgAbove4MiB = 4<<20 + 64<<10
)

// v6bgPNG: assinatura PNG hexadecimal (89504e470d0a1a0a) + IHDR + padding até
// ultrapassar 4 MiB. O autocheque no topo de TestV6Budget confirma
// media.DetectMIME antes de qualquer asserção (regra de fixtures).
var v6bgPNG = append(
	append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, []byte("IHDR")...),
	make([]byte, (4<<20)+4096-12)...,
)

// v6bgChatOK monta o envelope de completion Chat com o conteúdo dado.
func v6bgChatOK(content string) string {
	return `{"id":"chatcmpl-v6bg","object":"chat.completion","created":1,"model":"v6bg-resp","choices":[{"index":0,"message":{"role":"assistant","content":"` + content + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
}

// v6bgChatInlinePNG monta o envelope Chat com PNG inline >4 MiB via
// message.images (alias de data URL pinado na Task 10).
func v6bgChatInlinePNG(pngB64 string) string {
	return `{"id":"chatcmpl-v6bg","object":"chat.completion","created":1,"model":"v6bg-resp","choices":[{"index":0,"message":{"role":"assistant","content":"ola","images":[{"url":"data:image/png;base64,` + pngB64 + `","filename":"inline.png"}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
}

// v6bgResponsesOK monta o envelope Responses com apenas output_text.
func v6bgResponsesOK(content string) string {
	return `{"id":"resp_v6bg","model":"v6bg-resp","status":"completed","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5},"output":[{"type":"message","content":[{"type":"output_text","text":"` + content + `"}]}]}`
}

// v6bgResponsesInlinePNG monta o envelope Responses com PNG inline >4 MiB via
// output_image com data URL em image_url (forma validada no custombody).
func v6bgResponsesInlinePNG(pngB64 string) string {
	return `{"id":"resp_v6bg","model":"v6bg-resp","status":"completed","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5},"output":[{"type":"message","content":[{"type":"output_text","text":"ola"},{"type":"output_image","image_url":"data:image/png;base64,` + pngB64 + `","mime_type":"image/png","filename":"inline.png"}]}]}`
}

// v6bgTokenEnvelope monta o envelope Chat com um array pad de N zeros: N
// números + vírgulas + colchetes estouram com folga o teto de 32.768 tokens
// JSON sem aproximar o limite de bytes.
func v6bgTokenEnvelope(elements int) string {
	var b strings.Builder
	b.WriteString(`{"id":"chatcmpl-v6bg","object":"chat.completion","created":1,"model":"v6bg-resp","choices":[{"index":0,"message":{"role":"assistant","content":"ola"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5},"pad":[`)
	for i := 0; i < elements; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('0')
	}
	b.WriteString("]}")
	return b.String()
}

// v6bgEnvelope devolve o envelope válido de um estilo.
func v6bgEnvelope(style, content string) string {
	if style == entity.CustomAPIStyleResponses {
		return v6bgResponsesOK(content)
	}
	return v6bgChatOK(content)
}

// v6bgProvider cria um provider custom apontando para srvURL + /v1/.
func v6bgProvider(srvURL, style string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6bgKey,
		BaseURL:             srvURL + "/v1/",
		DefaultModel:        v6bgModel,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             2 * time.Minute,
		CustomAPIStyle:      style,
	})
}

// v6bgServer sobe um httptest.Server com cleanup registrado.
func v6bgServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// v6bgRequest monta a requisição de completion com uma única mensagem.
func v6bgRequest(content string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:    v6bgModel,
		Messages: []service.Message{{Role: "user", Content: content}},
	}
}

// v6bgAssertResponseConfere o contrato público da resposta com PNG inline:
// exatamente um anexo, bytes idênticos ao fixture, tamanho declarado coerente
// e MIME detectável image/png nos bytes.
func v6bgAssertResponseWithPNG(t *testing.T, resp *service.CompletionResponse) {
	t.Helper()
	require.NotNil(t, resp)
	require.Len(t, resp.Attachments, 1, "PNG inline >4 MiB deve virar um anexo")
	att := resp.Attachments[0]
	assert.True(t, bytes.Equal(att.Data, v6bgPNG), "bytes do anexo devem ser os do PNG inline")
	assert.Equal(t, int64(len(v6bgPNG)), att.SizeBytes, "tamanho declarado deve bater com os bytes")
	detected, ok := media.DetectMIME(att.Data)
	assert.True(t, ok, "bytes do anexo devem ser detectáveis")
	assert.Equal(t, "image/png", detected)
	assert.Equal(t, "ola", resp.Content)
}

func TestV6Budget(t *testing.T) {
	// Autocheque da fixture antes de qualquer asserção (regra de fixtures).
	require.Greater(t, len(v6bgPNG), 4<<20, "o PNG fixture deve ultrapassar 4 MiB")
	detected, ok := media.DetectMIME(v6bgPNG)
	require.True(t, ok, "o PNG fixture deve ser detectável por media.DetectMIME")
	require.Equal(t, "image/png", detected)

	// Em ambos estilos, texto-only >4 MiB deve ser aceito e a resposta com PNG
	// inline >4 MiB deve atravessar o orçamento de 88 MiB da completion custom.
	pngB64 := base64.StdEncoding.EncodeToString(v6bgPNG)
	for _, tc := range []struct {
		name     string
		style    string
		envelope func(string) string
	}{
		{"chat", "", v6bgChatInlinePNG},
		{"responses", entity.CustomAPIStyleResponses, v6bgResponsesInlinePNG},
	} {
		t.Run(tc.name+"_texto_grande_aceita_png_inline_acima_4mib", func(t *testing.T) {
			srv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.envelope(pngB64))
			})
			p := v6bgProvider(srv.URL, tc.style)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			resp, err := p.Complete(ctx, v6bgRequest(strings.Repeat("a", 5<<20)))
			require.NoError(t, err, "texto-only >4 MiB e resposta >4 MiB devem caber no orçamento de 88 MiB")
			v6bgAssertResponseWithPNG(t, resp)
		})
	}

	// Corpo JSON de entrada >88 MiB: rejeitado antes da rede, mesmo sem anexos.
	t.Run("entrada_json_acima_88mib_nao_chega_rede", func(t *testing.T) {
		var posts int64
		srv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt64(&posts, 1)
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, v6bgChatOK("ola"))
		})
		p := v6bgProvider(srv.URL, "")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		_, err := p.Complete(ctx, v6bgRequest(strings.Repeat("a", v6bgBudget+(1<<20))))
		require.Error(t, err, "corpo JSON >88 MiB deve falhar antes de chegar à rede")
		assert.Zero(t, atomic.LoadInt64(&posts), "nenhum POST pode chegar ao servidor")
	})

	// Resposta >88 MiB em streaming (padding por streaming, sem
	// Content-Length): erro na leitura limitada e a próxima completion curta
	// passa no mesmo client/provider.
	t.Run("resposta_acima_88mib_stream_da_erro_e_curta_passa", func(t *testing.T) {
		var mu sync.Mutex
		calls := 0
		prefix := v6bgChatOK("ola")
		chunk := bytes.Repeat([]byte(" "), 1<<20)
		srv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			calls++
			first := calls == 1
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if !first {
				_, _ = io.WriteString(w, v6bgChatOK("ola"))
				return
			}
			_, _ = io.WriteString(w, prefix)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			remaining := int64(v6bgBudget+(1<<20)) - int64(len(prefix))
			for remaining > 0 {
				n := int64(len(chunk))
				if n > remaining {
					n = remaining
				}
				if _, err := w.Write(chunk[:n]); err != nil {
					return
				}
				remaining -= n
			}
		})
		p := v6bgProvider(srv.URL, "")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		_, err := p.Complete(ctx, v6bgRequest("ola"))
		require.Error(t, err, "resposta >88 MiB deve falhar na leitura limitada")
		resp, err := p.Complete(ctx, v6bgRequest("ola"))
		require.NoError(t, err, "a próxima completion curta deve passar")
		assert.Equal(t, "ola", resp.Content)
	})

	// Resposta >32.768 tokens JSON (corpo pequeno, acima do teto de tokens da
	// varredura de completion): erro antes do decode e a próxima curta passa.
	t.Run("resposta_acima_32768_tokens_da_erro_e_curta_passa", func(t *testing.T) {
		var mu sync.Mutex
		calls := 0
		srv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			calls++
			first := calls == 1
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if first {
				_, _ = io.WriteString(w, v6bgTokenEnvelope(40000))
				return
			}
			_, _ = io.WriteString(w, v6bgChatOK("ola"))
		})
		p := v6bgProvider(srv.URL, "")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		_, err := p.Complete(ctx, v6bgRequest("ola"))
		require.Error(t, err, "resposta com mais de 32.768 tokens deve falhar na varredura")
		resp, err := p.Complete(ctx, v6bgRequest("ola"))
		require.NoError(t, err, "a próxima completion curta deve passar")
		assert.Equal(t, "ola", resp.Content)
	})

	// Demais leituras custom seguem limitadas a 4 MiB: o mesmo servidor com
	// envelope válido e espaços >4 MiB falha em embeddings e em Chat direto
	// custom; o nativo (instância separada, OpenRouter intocado) com texto
	// >8 MiB mantém sucesso.
	t.Run("custom_4mib_embeddings_e_chat_direto_falham_nativo_acima_8mib_passa", func(t *testing.T) {
		padTo := func(s string, total int) string {
			if len(s) >= total {
				return s
			}
			return s + strings.Repeat(" ", total-len(s))
		}
		srv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/chat/completions":
				_, _ = io.WriteString(w, padTo(v6bgChatOK("ola"), v6bgAbove4MiB))
			case "/v1/embeddings":
				_, _ = io.WriteString(w, padTo(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`, v6bgAbove4MiB))
			case "/native/v1/chat/completions":
				_, _ = io.WriteString(w, v6bgChatOK(strings.Repeat(" ", 9<<20)))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		custom := NewClient(&ClientConfig{
			APIKey:              v6bgKey,
			BaseURL:             srv.URL + "/v1/",
			CustomEndpoint:      true,
			AllowLocalEndpoints: true,
			RateLimit:           100000,
			Timeout:             2 * time.Minute,
		})
		_, errChat := custom.CreateChatCompletion(ctx, &ChatCompletionRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: "oi"}},
		})
		require.Error(t, errChat, "Chat direto custom com leitura >4 MiB deve falhar")
		_, errEmbed := custom.CreateEmbedding(ctx, &EmbeddingRequest{Model: "m", Input: "oi"})
		require.Error(t, errEmbed, "embeddings custom com leitura >4 MiB deve falhar")

		native := NewClient(&ClientConfig{
			APIKey:    "sk-v6bg-native",
			BaseURL:   srv.URL + "/native/v1",
			RateLimit: 100000,
			Timeout:   2 * time.Minute,
		})
		resp, err := native.CreateChatCompletion(ctx, &ChatCompletionRequest{
			Model:    "m",
			Messages: []ChatMessage{{Role: "user", Content: strings.Repeat("a", 9<<20)}},
		})
		require.NoError(t, err, "nativo com texto >8 MiB deve manter sucesso")
		require.Len(t, resp.Choices, 1)
		assert.Greater(t, len(resp.Choices[0].Message.Content), 8<<20, "o texto devolvido deve ultrapassar 8 MiB")
	})
}

// v6psCounts conta por canal (método) as requisições que chegam a um servidor.
type v6psCounts struct {
	mu    sync.Mutex
	total int
	gets  int
	posts int
}

func (c *v6psCounts) add(method string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total++
	switch method {
	case http.MethodGet:
		c.gets++
	case http.MethodPost:
		c.posts++
	}
}

func (c *v6psCounts) snapshot() (total, gets, posts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total, c.gets, c.posts
}

// TestV6PublicSlot fixa o slot único por processo (R7) no caminho público
// p.Complete: enquanto um POST custom segura o slot, outra completion custom
// — mesmo em outro servidor, outro provider e sem anexos — deve vencer o
// prazo com context.DeadlineExceeded e não tocar a rede. Após liberar o
// holder, a segunda requisição com contexto novo deve passar com zero GET e
// um POST. Os dois estilos são cobertos (holder Chat/Responses e vice-versa).
func TestV6PublicSlot(t *testing.T) {
	run := func(t *testing.T, holderStyle, blockedStyle string) {
		t.Helper()

		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		holderPath := "/v1/chat/completions"
		if holderStyle == entity.CustomAPIStyleResponses {
			holderPath = "/v1/responses"
		}

		holderSrv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if r.Method == http.MethodPost && r.URL.Path == holderPath {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, v6bgEnvelope(holderStyle, "ola"))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})
		counts := &v6psCounts{}
		blockedSrv := v6bgServer(t, func(w http.ResponseWriter, r *http.Request) {
			counts.add(r.Method)
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, v6bgEnvelope(blockedStyle, "ola"))
		})
		// Cleanup registrado depois dos servers: desbloqueia antes de
		// qualquer Close, mesmo em falha (require aborta via Goexit).
		t.Cleanup(unblock)

		pHolder := v6bgProvider(holderSrv.URL, holderStyle)
		pBlocked := v6bgProvider(blockedSrv.URL, blockedStyle)

		// Holder: primeiro POST com imagem por URL, bloqueado por canal.
		reqHolder := &service.CompletionRequest{
			Model: v6bgModel,
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha a imagem",
				Attachments: []service.MediaAttachment{{
					Type:     "image",
					MimeType: "image/png",
					Filename: "imagem.png",
					URL:      "https://cdn.v6ps.example/imagem.png",
				}},
			}},
		}
		reqBlocked := v6bgRequest("ola")

		ctxHolder, cancelHolder := context.WithTimeout(context.Background(), time.Minute)
		defer cancelHolder()
		type holderResult struct {
			resp *service.CompletionResponse
			err  error
		}
		done := make(chan holderResult, 1)
		go func() {
			resp, err := pHolder.Complete(ctxHolder, reqHolder)
			done <- holderResult{resp: resp, err: err}
		}()

		select {
		case <-entered:
		case <-time.After(30 * time.Second):
			t.Fatal("o holder não chegou ao handler")
		}

		// Outro servidor, outro provider, sem anexos, prazo curto: o slot
		// está ocupado, então a requisição deve vencer o prazo sem rede.
		ctxBlocked, cancelBlocked := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_, errBlocked := pBlocked.Complete(ctxBlocked, reqBlocked)
		cancelBlocked()
		require.ErrorIs(t, errBlocked, context.DeadlineExceeded, "completion custom concorrente deve aguardar o slot e vencer o prazo")
		total, gets, posts := counts.snapshot()
		assert.Zero(t, total, "zero requisições (GET/POST) enquanto o slot está ocupado")
		assert.Zero(t, gets, "zero GET enquanto o slot está ocupado")
		assert.Zero(t, posts, "zero POST enquanto o slot está ocupado")

		// Libera o holder e aguarda o sucesso.
		unblock()
		select {
		case res := <-done:
			require.NoError(t, res.err)
			require.NotNil(t, res.resp)
			assert.Equal(t, "ola", res.resp.Content)
		case <-time.After(30 * time.Second):
			t.Fatal("o holder não concluiu após a liberação")
		}

		// Segunda requisição com contexto novo: sucesso, zero GET e um POST.
		ctxSecond, cancelSecond := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelSecond()
		respSecond, errSecond := pBlocked.Complete(ctxSecond, reqBlocked)
		require.NoError(t, errSecond, "com o slot livre, a completion deve passar")
		require.NotNil(t, respSecond)
		assert.Equal(t, "ola", respSecond.Content)
		total, gets, posts = counts.snapshot()
		assert.Zero(t, gets, "zero GET na segunda requisição")
		assert.Equal(t, 1, posts, "um POST na segunda requisição")
		assert.Equal(t, 1, total, "exatamente uma requisição na segunda tentativa")
	}

	t.Run("chat_segura_responses", func(t *testing.T) {
		run(t, "", entity.CustomAPIStyleResponses)
	})
	t.Run("responses_segura_chat", func(t *testing.T) {
		run(t, entity.CustomAPIStyleResponses, "")
	})
}
