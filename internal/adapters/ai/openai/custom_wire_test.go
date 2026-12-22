package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

// Respostas textuais válidas por rota: nenhum caso depende de mídia real ou
// de rede externa.
const (
	v6wChatOK      = `{"id":"chatcmpl-v6w","object":"chat.completion","created":1,"model":"modelo-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	v6wResponsesOK = `{"id":"resp-v6w","model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
)

// v6wRequest é a última requisição capturada pelo servidor de teste.
type v6wRequest struct {
	calls  int
	method string
	path   string
	body   []byte
	err    error
}

type v6wCapture struct {
	mu      sync.Mutex
	lastReq v6wRequest
}

func (c *v6wCapture) record(r *http.Request, body []byte, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastReq.calls++
	c.lastReq.method = r.Method
	c.lastReq.path = r.URL.Path
	c.lastReq.body = body
	c.lastReq.err = err
}

func (c *v6wCapture) last() v6wRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastReq
}

// v6wFixturePNG é o payload servido no GET do anexo de imagem inline.
var v6wFixturePNG = []byte("\x89PNG\r\n\x1a\nv6w-png")

// v6wDownloadServer serves payload for any request and counts arrivals: the
// count proves one inline download or zero downloads. The URL carries a signed
// query that no request body may echo.
func v6wDownloadServer(t *testing.T, payload []byte) (string, func() int) {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/media?sig=v6w_signed_query", func() int {
		mu.Lock()
		defer mu.Unlock()
		return gets
	}
}

// v6wAssertInlineDataURL checks that raw is a canonical base64 data URL with
// the expected prefix decoding to payload.
func v6wAssertInlineDataURL(t *testing.T, raw, prefix string, payload []byte) {
	t.Helper()
	require.True(t, strings.HasPrefix(raw, prefix), "prefixo do data URL %q: %q", prefix, raw)
	require.NotContains(t, raw, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, raw, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(raw, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	assert.Equal(t, payload, decoded, "data URL inline decodifica para o payload servido")
}

// v6wComplete executa um p.Complete contra um servidor de captura com a
// fixture comum (BaseURL terminado em /v1/, taxa alta, contexto com prazo) e
// devolve a requisição capturada. custom=false monta o provedor nativo;
// allowLocal controla o egress de loopback do GET de mídia (m3).
func v6wComplete(t *testing.T, custom, allowLocal bool, style string, req *service.CompletionRequest) v6wRequest {
	t.Helper()
	cap := &v6wCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		cap.record(r, raw, err)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_, _ = w.Write([]byte(v6wResponsesOK))
		} else {
			_, _ = w.Write([]byte(v6wChatOK))
		}
	}))
	t.Cleanup(srv.Close)

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-v6w-credential",
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      custom,
		AllowLocalEndpoints: allowLocal,
		RateLimit:           100000,
		CustomAPIStyle:      style,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	_, err := p.Complete(ctx, req)
	require.NoError(t, err, "resposta textual válida por rota deve bastar para Complete")

	got := cap.last()
	require.NoError(t, got.err, "leitura do corpo capturado")
	require.Equal(t, 1, got.calls, "esperado exatamente uma chamada")
	return got
}

func v6wMustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal do oráculo: %v", err)
	}
	return b
}

// v6wLastContent devolve o JSON cru do content da última mensagem ("messages"
// no Chat, "input" no Responses).
func v6wLastContent(t *testing.T, body []byte) json.RawMessage {
	t.Helper()
	var wire struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Input []struct {
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("corpo capturado não é JSON válido: %v (%s)", err, body)
	}
	msgs := wire.Messages
	if len(msgs) == 0 {
		msgs = wire.Input
	}
	if len(msgs) == 0 {
		t.Fatalf("corpo capturado sem mensagens: %s", body)
	}
	return msgs[len(msgs)-1].Content
}

// v6wParts decodifica o content como array de partes; devolve nil quando o
// content ainda é string (texto-only ou somente com notas).
func v6wParts(t *testing.T, content json.RawMessage) []map[string]json.RawMessage {
	t.Helper()
	if len(content) == 0 || content[0] != '[' {
		return nil
	}
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(content, &parts); err != nil {
		t.Fatalf("content array não decodifica: %v (%s)", err, content)
	}
	return parts
}

// v6wFindPart devolve a parte com o type dado, falhando o teste quando não
// existe.
func v6wFindPart(t *testing.T, parts []map[string]json.RawMessage, wantType string) map[string]json.RawMessage {
	t.Helper()
	for _, part := range parts {
		var partType string
		if raw, ok := part["type"]; ok && json.Unmarshal(raw, &partType) == nil && partType == wantType {
			return part
		}
	}
	t.Fatalf("nenhuma parte com type=%q em %v", wantType, parts)
	return nil
}

func v6wField(t *testing.T, part map[string]json.RawMessage, key string) json.RawMessage {
	t.Helper()
	raw, ok := part[key]
	if !ok {
		t.Fatalf("parte sem a chave %q: %v", key, part)
	}
	return raw
}

// TestV6Wire congela o wire texto-only e o isolamento do nativo (R1/R3): o
// corpo capturado sem reserializar é byte a byte idêntico ao json.Marshal dos
// structs #16 (ChatCompletionRequest/ResponsesRequest) preenchidos
// independentemente — system, histórico user/assistant, texto vazio/escapado,
// sem mensagens ([]), defaults, MaxTokens=3, temperatura custom, sem IDs
// locais; Responses store:false, mínimo 16 e sem temperatura; nativo mesmo
// com estilo Responses e anexo mantém Chat textual sem GET. GREEN: task 30.
func TestV6Wire(t *testing.T) {
	t.Run("chat_bytes_congelados", func(t *testing.T) {
		cases := []struct {
			name string
			req  *service.CompletionRequest
			want *ChatCompletionRequest
		}{
			{
				name: "system_historico_max3_temperatura_custom",
				req: &service.CompletionRequest{
					Model:        "modelo-1",
					SystemPrompt: "sys",
					Messages: []service.Message{
						{Role: "user", Content: "u1"},
						{Role: "assistant", Content: "a1"},
						{Role: "user", Content: "u2"},
					},
					MaxTokens:   3,
					Temperature: 0.25,
				},
				want: &ChatCompletionRequest{
					Model: "modelo-1",
					Messages: []ChatMessage{
						{Role: "system", Content: "sys"},
						{Role: "user", Content: "u1"},
						{Role: "assistant", Content: "a1"},
						{Role: "user", Content: "u2"},
					},
					MaxTokens:   3,
					Temperature: 0.25,
				},
			},
			{
				name: "texto_vazio",
				req: &service.CompletionRequest{
					Model:    "modelo-1",
					Messages: []service.Message{{Role: "user", Content: ""}},
				},
				want: &ChatCompletionRequest{
					Model:       "modelo-1",
					Messages:    []ChatMessage{{Role: "user", Content: ""}},
					MaxTokens:   64000,
					Temperature: 0.7,
				},
			},
			{
				name: "texto_escapado",
				req: &service.CompletionRequest{
					Model:    "modelo-1",
					Messages: []service.Message{{Role: "user", Content: "ele disse \"olá\" e \\ barra\nlinha2\ttab 漢字 🎧"}},
				},
				want: &ChatCompletionRequest{
					Model:       "modelo-1",
					Messages:    []ChatMessage{{Role: "user", Content: "ele disse \"olá\" e \\ barra\nlinha2\ttab 漢字 🎧"}},
					MaxTokens:   64000,
					Temperature: 0.7,
				},
			},
			{
				name: "sem_mensagens",
				req:  &service.CompletionRequest{Model: "modelo-1"},
				want: &ChatCompletionRequest{
					Model:       "modelo-1",
					Messages:    []ChatMessage{},
					MaxTokens:   64000,
					Temperature: 0.7,
				},
			},
			{
				name: "defaults",
				req: &service.CompletionRequest{
					Model:    "modelo-1",
					Messages: []service.Message{{Role: "user", Content: "oi"}},
				},
				want: &ChatCompletionRequest{
					Model:       "modelo-1",
					Messages:    []ChatMessage{{Role: "user", Content: "oi"}},
					MaxTokens:   64000,
					Temperature: 0.7,
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := v6wComplete(t, true, true, "", tc.req)
				assert.Equal(t, http.MethodPost, got.method)
				assert.Equal(t, "/v1/chat/completions", got.path)
				assert.Equal(t, v6wMustMarshal(t, tc.want), got.body,
					"bytes texto-only devem ser idênticos ao json.Marshal do struct #16")
			})
		}
	})

	t.Run("responses_store_false_minimo16_sem_temperatura", func(t *testing.T) {
		cases := []struct {
			name string
			req  *service.CompletionRequest
			want *ResponsesRequest
		}{
			{
				name: "minimo_16",
				req: &service.CompletionRequest{
					Model:        "modelo-1",
					SystemPrompt: "sys",
					Messages:     []service.Message{{Role: "user", Content: "olá"}},
					MaxTokens:    3,
				},
				// Store zero-value serializa "store":false e o struct não
				// tem campo de temperatura: a igualdade prova os dois.
				want: &ResponsesRequest{
					Model: "modelo-1",
					Input: []ChatMessage{
						{Role: "system", Content: "sys"},
						{Role: "user", Content: "olá"},
					},
					MaxOutputTokens: 16,
				},
			},
			{
				name: "defaults_64000",
				req: &service.CompletionRequest{
					Model:    "modelo-1",
					Messages: []service.Message{{Role: "user", Content: "oi"}},
				},
				want: &ResponsesRequest{
					Model:           "modelo-1",
					Input:           []ChatMessage{{Role: "user", Content: "oi"}},
					MaxOutputTokens: 64000,
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := v6wComplete(t, true, true, entity.CustomAPIStyleResponses, tc.req)
				assert.Equal(t, http.MethodPost, got.method)
				assert.Equal(t, "/v1/responses", got.path)
				assert.Equal(t, v6wMustMarshal(t, tc.want), got.body,
					"bytes Responses devem ser idênticos ao json.Marshal do struct #16 (store:false, mínimo 16, sem temperatura)")
			})
		}
	})

	t.Run("sem_ids_locais", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:          "modelo-1",
			MessageID:      "v6w-msg-id-sentinel",
			ConversationID: "v6w-conv-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, true, true, "", req)
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-conv-id-sentinel", "v6w-att-id-sentinel"} {
			assert.NotContains(t, string(got.body), sentinel, "IDs locais nunca podem ir para o wire")
		}
		assert.Equal(t, 1, downloads(), "a imagem inline é baixada uma vez")
		assert.NotContains(t, string(got.body), attURL, "o corpo não leva a URL do Linktor")
		assert.NotContains(t, string(got.body), "127.0.0.1", "o corpo não leva o host do Linktor")

		parts := v6wParts(t, v6wLastContent(t, got.body))
		part := v6wFindPart(t, parts, "image_url")
		var imageURL struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
		v6wAssertInlineDataURL(t, imageURL.URL, "data:image/png;base64,", v6wFixturePNG)
	})

	t.Run("nativo_estilo_responses_com_anexo_e_egress_local", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:     "modelo-1",
			MessageID: "v6w-msg-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, false, true, entity.CustomAPIStyleResponses, req)
		assert.Equal(t, http.MethodPost, got.method)
		assert.True(t, strings.HasSuffix(got.path, "/chat/completions"),
			"nativo permanece no Chat, nunca em /responses: %s", got.path)
		assert.Equal(t, 1, downloads(), "a imagem inline é baixada uma vez")
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-att-id-sentinel", attURL, "127.0.0.1"} {
			assert.NotContains(t, string(got.body), sentinel)
		}
		parts := v6wParts(t, v6wLastContent(t, got.body))
		part := v6wFindPart(t, parts, "image_url")
		var imageURL struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
		v6wAssertInlineDataURL(t, imageURL.URL, "data:image/png;base64,", v6wFixturePNG)
		var text string
		require.NoError(t, json.Unmarshal(v6wField(t, v6wFindPart(t, parts, "text"), "text"), &text))
		assert.Equal(t, "olha", text, "parte texto com o conteúdo original")
	})

	t.Run("nativo_com_anexo_politica_restritiva_degrada_sem_get", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:     "modelo-1",
			MessageID: "v6w-msg-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, false, false, entity.CustomAPIStyleResponses, req)
		assert.Equal(t, http.MethodPost, got.method)
		assert.True(t, strings.HasSuffix(got.path, "/chat/completions"),
			"nativo permanece no Chat com política restritiva: %s", got.path)
		assert.Zero(t, downloads(), "política restritiva bloqueia o GET de loopback")
		body := string(got.body)
		assert.Empty(t, v6wParts(t, v6wLastContent(t, got.body)), "sem parte de mídia: content string")
		assert.NotContains(t, body, "data:", "degradado não leva mídia inline")
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-att-id-sentinel", attURL, "127.0.0.1"} {
			assert.NotContains(t, body, sentinel)
		}
		content := v6wLastContent(t, got.body)
		require.NotEmpty(t, content)
		require.Equal(t, byte('"'), content[0], "tudo degradado mantém content string")
		var text string
		require.NoError(t, json.Unmarshal(content, &text))
		assert.Contains(t, text, "olha", "texto original preservado")
		assert.Contains(t, text, "falha ao obter o arquivo", "nota do motivo fechado fetch_failed")
	})
}

// TestV6InlineSize pins the 64 MiB media cap through the declared SizeBytes
// without allocating 64 MiB: a small payload served locally inlines for
// SizeBytes 0 and up to 64 MiB (data URL decodes to the payload, zero Linktor
// URL in the body) across both styles and both image and file; SizeBytes
// 64 MiB+1 degrades as too_large before any GET, with a size note and the
// original text preserved.
func TestV6InlineSize(t *testing.T) {
	const limit = int64(64) * 1024 * 1024
	const msgText = "olha o anexo"

	pngPayload := []byte("\x89PNG\r\n\x1a\nv6w-png")
	pdfPayload := []byte("%PDF-1.4\nv6w-pdf\n")

	cases := []struct {
		name     string
		style    string
		attType  string
		mimeType string
		filename string
		payload  []byte
		size     int64
	}{
		{"chat_image_0", "", "image", "image/png", "foto.png", pngPayload, 0},
		{"chat_image_64mib", "", "image", "image/png", "foto.png", pngPayload, limit},
		{"chat_image_64mib_plus_1", "", "image", "image/png", "foto.png", pngPayload, limit + 1},
		{"responses_image_0", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, 0},
		{"responses_image_64mib", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, limit},
		{"responses_image_64mib_plus_1", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, limit + 1},
		{"chat_file_0", "", "document", "application/pdf", "doc.pdf", pdfPayload, 0},
		{"chat_file_64mib", "", "document", "application/pdf", "doc.pdf", pdfPayload, limit},
		{"chat_file_64mib_plus_1", "", "document", "application/pdf", "doc.pdf", pdfPayload, limit + 1},
		{"responses_file_0", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, 0},
		{"responses_file_64mib", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, limit},
		{"responses_file_64mib_plus_1", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, limit + 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			attURL, downloads := v6wDownloadServer(t, tc.payload)
			req := &service.CompletionRequest{
				Model:          "modelo-1",
				MessageID:      "v6w-msg-id-sentinel",
				ConversationID: "v6w-conv-id-sentinel",
				Messages: []service.Message{{
					Role:    "user",
					Content: msgText,
					Attachments: []service.MediaAttachment{{
						ID: "v6w-att-id-sentinel", Type: tc.attType,
						MimeType: tc.mimeType, Filename: tc.filename,
						URL: attURL, SizeBytes: tc.size,
					}},
				}},
			}
			got := v6wComplete(t, true, true, tc.style, req)
			if tc.style == entity.CustomAPIStyleResponses {
				assert.Equal(t, "/v1/responses", got.path)
			} else {
				assert.Equal(t, "/v1/chat/completions", got.path)
			}
			body := got.body
			for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-conv-id-sentinel", "v6w-att-id-sentinel"} {
				assert.NotContains(t, string(body), sentinel, "IDs locais nunca podem ir para o wire")
			}
			assert.NotContains(t, string(body), attURL, "o corpo nunca leva a URL do Linktor")
			assert.NotContains(t, string(body), "file_url", "wire de entrada nunca emite file_url")

			parts := v6wParts(t, v6wLastContent(t, body))
			if tc.size > limit {
				assert.Empty(t, parts, "anexo acima do teto não pode virar parte: %s", body)
				assert.Zero(t, downloads(), "acima do teto é recusado antes do GET")
				assert.NotContains(t, string(body), "data:", "degradado não leva mídia inline")
				assert.Contains(t, string(body), tc.filename, "nota de tamanho deve identificar o anexo")
				assert.Contains(t, string(body), "tamanho acima do limite", "nota de tamanho")
				assert.Contains(t, string(body), msgText, "texto original deve ser preservado junto da nota")
				return
			}

			assert.Equal(t, 1, downloads(), "anexo inline baixado uma vez")
			require.NotEmpty(t, parts, "anexo dentro do teto deve virar parte no content: %s", body)
			prefix := "data:" + tc.mimeType + ";base64,"
			switch {
			case tc.attType == "image" && tc.style == entity.CustomAPIStyleResponses:
				part := v6wFindPart(t, parts, "input_image")
				var imageURL string
				require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
				v6wAssertInlineDataURL(t, imageURL, prefix, tc.payload)
			case tc.attType == "image":
				part := v6wFindPart(t, parts, "image_url")
				var imageURL struct {
					URL string `json:"url"`
				}
				require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
				v6wAssertInlineDataURL(t, imageURL.URL, prefix, tc.payload)
			case tc.style == entity.CustomAPIStyleResponses:
				part := v6wFindPart(t, parts, "input_file")
				var fileData, filename string
				require.NoError(t, json.Unmarshal(v6wField(t, part, "file_data"), &fileData))
				require.NoError(t, json.Unmarshal(v6wField(t, part, "filename"), &filename))
				v6wAssertInlineDataURL(t, fileData, prefix, tc.payload)
				assert.Equal(t, tc.filename, filename)
			default: // arquivo no Chat
				part := v6wFindPart(t, parts, "file")
				var file struct {
					FileData string `json:"file_data"`
					Filename string `json:"filename"`
				}
				require.NoError(t, json.Unmarshal(v6wField(t, part, "file"), &file))
				v6wAssertInlineDataURL(t, file.FileData, prefix, tc.payload)
				assert.Equal(t, tc.filename, file.Filename)
			}
		})
	}
}
