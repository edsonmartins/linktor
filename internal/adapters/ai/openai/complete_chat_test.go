package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	v6ccKey   = "sk-v12-key"
	v6ccModel = "v12-modelo"

	// v6ccRespModel é o modelo devolvido nos corpos 200: diferente do
	// modelo pedido, para provar que a execução propaga o modelo retornado.
	v6ccRespModel = "v12-modelo-resposta"

	// v6ccImageURL é a URL do anexo com query assinada: nenhum corpo de
	// retry pode levar a URL nem a query.
	v6ccImageURL    = "https://cdn.v12.example/foto.png?sig=v12_signed_query"
	v6ccSignedQuery = "v12_signed_query"

	// v6ccOutputImageURL e v6ccOKImageURL são as imagens de resposta por URL.
	v6ccOutputImageURL = "https://cdn.v12.example/gerada.png"
	v6ccOKImageURL     = "https://cdn.v12.example/ok.png"

	// v6ccEchoSecret é a sentinela do corpo do 415: o erro final nunca a
	// ecoa (R9).
	v6ccEchoSecret = "v12-corpo-segredo"

	// v6ccOKBody é o 200 rico após o retry: content string e imagem via
	// message.images (alias pinado na Task 10), usage 3/2/5.
	v6ccOKBody = `{"id":"chatcmpl-v12","object":"chat.completion","created":1,"model":"` + v6ccRespModel + `","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ola resposta","images":[{"image_url":"` + v6ccOutputImageURL + `","filename":"gerada.png"}]}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

	// v6ccEmptyBody não tem texto nem mídia: o decoder rejeita a resposta
	// inteira e a execução não pode fazer um novo POST.
	v6ccEmptyBody = `{"model":"` + v6ccRespModel + `","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":""}}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`

	// v6ccMixedBody é o 200 misto: texto, imagem por URL e áudio com base64
	// inválido. Só mídia conta como candidato: a imagem é 1 e o áudio é 2,
	// logo o descarte é {2, invalid_media} e o texto não é candidato.
	v6ccMixedBody = `{"model":"` + v6ccRespModel + `","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[` +
		`{"type":"text","text":"ola"},` +
		`{"type":"image_url","image_url":{"url":"` + v6ccOKImageURL + `"},"filename":"ok.png"},` +
		`{"type":"audio","data":"!!not-base64!!"}` +
		`]}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

	// v6ccFailBody é o corpo do 415 com a sentinela de eco.
	v6ccFailBody = `{"error":{"message":"` + v6ccEchoSecret + `"}}`
)

// v6ccCall registra uma requisição que chegou ao servidor.
type v6ccCall struct {
	method string
	path   string
	body   string
}

// v6ccReply é uma resposta roteirizada por índice de chegada.
type v6ccReply struct {
	status int
	body   string
}

// v6ccServer responde cada requisição com a próxima resposta da lista (a
// última repete) e registra todas, para o teste contar tentativas e comparar
// os corpos enviados.
type v6ccServer struct {
	mu      sync.Mutex
	calls   []v6ccCall
	replies []v6ccReply
	srv     *httptest.Server
}

func newV6CCServer(replies ...v6ccReply) *v6ccServer {
	s := &v6ccServer{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, v6ccCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.mu.Unlock()

		reply := s.replies[len(s.replies)-1]
		if index < len(s.replies) {
			reply = s.replies[index]
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	return s
}

func (s *v6ccServer) close() { s.srv.Close() }

func (s *v6ccServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *v6ccServer) all() []v6ccCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6ccCall(nil), s.calls...)
}

func v6ccProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6ccKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		CustomAPIStyle:      entity.CustomAPIStyleChatCompletions,
	})
}

func v6ccCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6ccTextReq é a entrada textual dos cenários de falha: sem anexos não há
// parte enviada, logo nenhum retry é possível.
func v6ccTextReq() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:    v6ccModel,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	}
}

// v6ccImageReq é a entrada com um anexo imagem por URL: a primeira tentativa
// envia parte de mídia e o 415 autoriza o único retry texto-only.
func v6ccImageReq() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: v6ccModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: "ola",
			Attachments: []service.MediaAttachment{{
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      v6ccImageURL,
			}},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

// v6ccWire decodifica o corpo capturado como mapa cru: max_tokens e
// temperatura são conferidos como bytes originais, sem reserializar.
func v6ccWire(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(body), &wire), body)
	return wire
}

// v6ccMessage é uma mensagem do corpo capturado, com o content cru.
type v6ccMessage struct {
	Role    string
	Content json.RawMessage
}

// v6ccMessages decodifica as mensagens (papel + content cru) do corpo.
func v6ccMessages(t *testing.T, body string) []v6ccMessage {
	t.Helper()
	var env struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &env), body)
	msgs := make([]v6ccMessage, 0, len(env.Messages))
	for _, m := range env.Messages {
		msgs = append(msgs, v6ccMessage{Role: m.Role, Content: m.Content})
	}
	return msgs
}

// v6ccFailSingle conduz uma chamada textual contra uma única resposta e exige
// o erro exato e um POST único: corpo falho nunca é refeito. Devolve o erro
// para conferências adicionais.
func v6ccFailSingle(t *testing.T, reply v6ccReply, wantErr string) error {
	t.Helper()
	srv := newV6CCServer(reply)
	defer srv.close()
	p := v6ccProvider(srv.srv.URL)

	_, err := p.completeCustomChat(v6ccCtx(t), v6ccTextReq(), v6ccModel, 3, 0.9, time.Now())
	require.EqualError(t, err, wantErr)
	assert.Equal(t, 1, srv.count(), "falha nunca refaz o POST")
	return err
}

// TestV6CompleteChat fixa a execução da completion custom Chat
// (R3–R6/R9 → A1–A3): POST /v1/chat/completions com max_tokens 3 (sem
// clamp) e temperatura; partes texto+imagem; um único retry texto-only com
// nota em 415 com parte enviada; content string e extração de
// message.images; 200 sem conteúdo nem mídia é erro sem novo POST; array
// misto preserva texto/mídia/issue; erro HTTP final com o prefixo
// "OpenAI completion failed: " e sem eco. GREEN: task 27.
func TestV6CompleteChat(t *testing.T) {
	t.Run("retry_415_para_200", func(t *testing.T) {
		srv := newV6CCServer(
			v6ccReply{http.StatusUnsupportedMediaType, v6ccFailBody},
			v6ccReply{http.StatusOK, v6ccOKBody},
		)
		defer srv.close()
		p := v6ccProvider(srv.srv.URL)

		start := time.Now()
		resp, err := p.completeCustomChat(v6ccCtx(t), v6ccImageReq(), v6ccModel, 3, 0.9, start)
		require.NoError(t, err)

		calls := srv.all()
		require.Len(t, calls, 2, "415 com parte enviada permite um retry; depois 200")
		for _, call := range calls {
			assert.Equal(t, http.MethodPost, call.method)
			assert.Equal(t, "/v1/chat/completions", call.path)
		}

		// Corpo 1: multimodal. max_tokens=3 sem clamp, temperatura presente
		// e texto antes da parte de imagem com a URL original.
		wire1 := v6ccWire(t, calls[0].body)
		assert.Equal(t, `"v12-modelo"`, string(wire1["model"]))
		assert.Equal(t, "3", string(wire1["max_tokens"]), "Chat não aplica clamp")
		assert.Equal(t, "0.9", string(wire1["temperature"]))

		msgs1 := v6ccMessages(t, calls[0].body)
		require.Len(t, msgs1, 1)
		assert.Equal(t, "user", msgs1[0].Role)
		content := msgs1[0].Content
		require.NotEmpty(t, content)
		require.Equal(t, byte('['), content[0], "com anexo o content é array de partes")
		var parts []map[string]any
		require.NoError(t, json.Unmarshal(content, &parts))
		require.Len(t, parts, 2, "texto + imagem")
		assert.Equal(t, "text", parts[0]["type"])
		assert.Equal(t, "ola", parts[0]["text"])
		assert.Equal(t, "image_url", parts[1]["type"])
		imageObj, ok := parts[1]["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no Chat: %v", parts[1])
		assert.Equal(t, v6ccImageURL, imageObj["url"], "imagem vai por URL original")

		// Corpo 2: retry texto-only com nota por parte retirada, história
		// preservada e sem URL/query assinada do anexo.
		wire2 := v6ccWire(t, calls[1].body)
		assert.Equal(t, `"v12-modelo"`, string(wire2["model"]))
		msgs2 := v6ccMessages(t, calls[1].body)
		require.Len(t, msgs2, 1)
		retryContent := msgs2[0].Content
		require.NotEmpty(t, retryContent)
		require.Equal(t, byte('"'), retryContent[0], "retry é texto-only: content string")
		var retryText string
		require.NoError(t, json.Unmarshal(retryContent, &retryText))
		assert.True(t, strings.HasPrefix(retryText, "ola"), "história preservada no retry: %q", retryText)
		assert.NotEqual(t, "ola", retryText, "nota por parte retirada")
		assert.False(t, strings.Contains(calls[1].body, v6ccImageURL), "retry não leva URL do anexo")
		assert.False(t, strings.Contains(calls[1].body, v6ccSignedQuery), "retry não leva query assinada")

		// Mapeamento do 200: content string, imagem via message.images,
		// modelo retornado, usage 3/2/5, finish_reason e latência não
		// negativa.
		assert.Equal(t, "ola resposta", resp.Content)
		assert.Equal(t, v6ccRespModel, resp.Model, "modelo retornado")
		assert.Equal(t, "stop", resp.FinishReason)
		assert.Equal(t, 3, resp.PromptTokens)
		assert.Equal(t, 2, resp.CompTokens)
		assert.Equal(t, 5, resp.TokensUsed)
		assert.GreaterOrEqual(t, resp.LatencyMs, int64(0))
		assert.Equal(t,
			[]service.MediaAttachment{{Type: "image", Filename: "gerada.png", URL: v6ccOutputImageURL}},
			resp.Attachments, "imagem extraída de message.images")
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("vazio_sem_midia_sem_novo_post", func(t *testing.T) {
		v6ccFailSingle(t,
			v6ccReply{http.StatusOK, v6ccEmptyBody},
			"OpenAI completion failed: invalid custom OpenAI response")
	})

	t.Run("texto_only_misto_com_descarte", func(t *testing.T) {
		srv := newV6CCServer(v6ccReply{http.StatusOK, v6ccMixedBody})
		defer srv.close()
		p := v6ccProvider(srv.srv.URL)

		resp, err := p.completeCustomChat(v6ccCtx(t), v6ccTextReq(), v6ccModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ola", resp.Content, "texto preservado")
		require.Len(t, resp.Attachments, 1, "a mídia válida sobrevive ao descarte")
		assert.Equal(t,
			service.MediaAttachment{Type: "image", Filename: "ok.png", URL: v6ccOKImageURL},
			resp.Attachments[0])
		assert.Equal(t,
			[]service.OutputAttachmentIssue{{Index: 2, Reason: "invalid_media"}},
			resp.AttachmentIssues, "descarte 1-based contando só candidatos de mídia")
	})

	t.Run("erro_http_final_sem_eco", func(t *testing.T) {
		// 4xx sem parte enviada não faz retry: o erro final é só do status,
		// com o prefixo "OpenAI completion failed: " e sem eco de corpo,
		// credencial ou URL (R9).
		err := v6ccFailSingle(t,
			v6ccReply{http.StatusUnsupportedMediaType, v6ccFailBody},
			"OpenAI completion failed: API error (415)")
		for _, forbidden := range []string{v6ccEchoSecret, v6ccKey, "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro sem eco de corpo, credencial ou URL (R9)")
		}
	})
}
