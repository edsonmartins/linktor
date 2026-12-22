package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

type ntvCancelAfter400RoundTripper struct {
	cancel context.CancelFunc
	calls  atomic.Int32
}

func (rt *ntvCancelAfter400RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	rt.cancel()
	return &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(ntvFailBody)),
		Request:    req,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
	}, nil
}

func (rt *ntvCancelAfter400RoundTripper) count() int { return int(rt.calls.Load()) }

func TestNativeRetry(t *testing.T) {
	t.Run("400_para_200_retry_texto_only_unico", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{
			"/clip.mp4":  ntvMP4,
			"/foto1.png": ntvPNG,
			"/foto2.png": []byte("\x89PNG\r\n\x1a\nntv-png-2"),
		})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := &service.CompletionRequest{
			Model:          ntvModel,
			MessageID:      ntvMessageID,
			ConversationID: ntvConvID,
			SystemPrompt:   "sys",
			Messages: []service.Message{
				{Role: "user", Content: "antes"},
				{Role: "assistant", Content: "resposta"},
				{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
					{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: mediaSrv.url("/clip.mp4")},
					{ID: ntvAttachID, Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: mediaSrv.url("/foto1.png")},
					{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: mediaSrv.url("/foto2.png")},
				}},
			},
			MaxTokens:   3,
			Temperature: 0.9,
		}
		resp, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, "ok", resp.Content)

		calls := api.allCalls()
		require.Len(t, calls, 2, "4xx com anexos enviados: exatamente um retry")
		assert.Equal(t, 3, mediaSrv.getsTotal(), "três GETs, um por anexo")
		for path, n := range map[string]int{"/clip.mp4": 1, "/foto1.png": 1, "/foto2.png": 1} {
			assert.Equal(t, n, mediaSrv.getsPath(path), "GET não se repete no retry: %s", path)
		}

		firstParts := ntvChatParts(t, calls[0].body)
		require.Len(t, firstParts, 4, "texto + vídeo + duas imagens")
		assert.Equal(t, "text", firstParts[0].Type)
		assert.Equal(t, "olha", firstParts[0].Text)
		require.NotNil(t, firstParts[1].File)
		assert.Equal(t, "file", firstParts[1].Type)
		assert.Equal(t, "clip.mp4", firstParts[1].File.Filename)
		assert.Equal(t, "image_url", firstParts[2].Type)
		assert.Equal(t, "image_url", firstParts[3].Type)
		for _, url := range []string{mediaSrv.url("/clip.mp4"), mediaSrv.url("/foto1.png"), mediaSrv.url("/foto2.png")} {
			assert.NotContains(t, calls[0].body, url, "URL do anexo nunca vai ao wire")
		}

		second := calls[1].body
		for _, forbidden := range []string{
			"data:", "image_url", "input_audio", "file_data", "file_url",
			mediaSrv.url("/clip.mp4"), mediaSrv.url("/foto1.png"), mediaSrv.url("/foto2.png"),
			ntvAttachID, ntvMessageID, ntvConvID, "127.0.0.1",
		} {
			assert.NotContains(t, second, forbidden, "retry texto-only sem mídia, URL ou IDs")
		}
		retryText := ntvChatText(t, second)
		lines := strings.Split(retryText, "\n")
		require.Len(t, lines, 4, "texto + três notas de retirada")
		assert.Equal(t, "olha", lines[0])
		for i, line := range lines[1:] {
			assert.Contains(t, line, "retirado nesta tentativa somente texto", "nota %d", i)
		}
		assert.NotEqual(t, lines[1], lines[2])
		assert.NotEqual(t, lines[1], lines[3])
		assert.NotEqual(t, lines[2], lines[3])

		firstMsgs := ntvWireMessages(t, calls[0].body)
		secondMsgs := ntvWireMessages(t, second)
		require.Len(t, secondMsgs, 4, "system + histórico + atual")
		for i := 0; i < 3; i++ {
			assert.Equal(t, firstMsgs[i].Role, secondMsgs[i].Role)
			assert.Equal(t, string(firstMsgs[i].Content), string(secondMsgs[i].Content), "histórico idêntico no retry: %d", i)
		}
		assert.Equal(t, "user", secondMsgs[3].Role)

		var firstWire, secondWire map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(calls[0].body), &firstWire))
		require.NoError(t, json.Unmarshal([]byte(second), &secondWire))
		for _, key := range []string{"model", "max_tokens", "temperature"} {
			assert.Equal(t, string(firstWire[key]), string(secondWire[key]), "opção %s idêntica no retry", key)
		}
	})

	t.Run("somente_midia_retry_nao_vazio", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto1.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{{
				Role: "user",
				Attachments: []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: mediaSrv.url("/foto1.png")},
					{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: mediaSrv.url("/foto1.png")},
				},
			}},
			MaxTokens:   3,
			Temperature: 0.9,
		}
		resp, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		calls := api.allCalls()
		require.Len(t, calls, 2, "apenas mídia também gera o retry único")
		firstParts := ntvChatParts(t, calls[0].body)
		require.Len(t, firstParts, 2, "sem texto/notas: só as duas partes de imagem")
		assert.NotEqual(t, "text", firstParts[0].Type)
		retryText := ntvChatText(t, calls[1].body)
		assert.NotEmpty(t, retryText, "apenas mídia gera retry texto-only não vazio")
		assert.Contains(t, retryText, "retirado nesta tentativa somente texto")
		assert.NotContains(t, calls[1].body, "data:")
		assert.Equal(t, 2, mediaSrv.getsTotal())
	})

	t.Run("429_para_401_erro_final_do_segundo_status", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusTooManyRequests, body: ntvFailBody},
			ntvReply{status: http.StatusUnauthorized, body: ntvFailBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (401)")
		assert.Equal(t, 2, api.postsCount())
		assert.Equal(t, 1, mediaSrv.getsTotal())
		for _, forbidden := range []string{ntvSecret, ntvKey, "429", "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden)
		}
	})

	t.Run("4xx_sem_anexos_nao_repete", func(t *testing.T) {
		api := newNtvServer(t, nil, ntvReply{status: http.StatusBadRequest, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		assert.Equal(t, 1, api.postsCount(), "4xx texto-only não refaz")
		assert.Zero(t, api.getsTotal())
		assert.NotContains(t, err.Error(), ntvSecret)
	})

	t.Run("4xx_tudo_degradado_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusBadRequest, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
				{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/foto.png"), SizeBytes: media.MaxMediaBytes + 1},
			}}},
			MaxTokens:   3,
			Temperature: 0.9,
		})
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		calls := api.allCalls()
		require.Len(t, calls, 1, "sem anexo efetivamente enviado não há retry")
		assert.Zero(t, mediaSrv.getsTotal())
		text := ntvChatText(t, calls[0].body)
		assert.Contains(t, text, "URL inválida")
		assert.Contains(t, text, "tamanho acima do limite")
		assert.NotContains(t, calls[0].body, "data:")
	})

	t.Run("5xx_com_anexos_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusInternalServerError, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (500)")
		assert.Equal(t, 1, api.postsCount())
		assert.Equal(t, 1, mediaSrv.getsTotal())
		assert.NotContains(t, err.Error(), ntvSecret)
	})

	t.Run("ctx_cancelado_antes_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
		p := ntvProvider(t, api.srv.URL, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, mediaSrv.getsTotal(), "cancelado antes do primeiro GET não busca mídia")
		assert.Zero(t, api.postsCount())
	})

	t.Run("ctx_cancelado_apos_4xx_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		p := ntvProvider(t, "http://127.0.0.1:1", true)
		ctx, cancel := context.WithCancel(context.Background())
		rt := &ntvCancelAfter400RoundTripper{cancel: cancel}
		p.client.httpClient.Transport = rt
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		assert.Equal(t, 1, rt.count(), "cancelamento após o 4xx não repete")
		assert.Equal(t, 1, mediaSrv.getsTotal())
	})

	t.Run("resposta_hostil_nao_vaza_midia_no_erro_nem_no_retry", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileEcho := "echo data:image/png;base64," + encoded + " " + ntvSecret
		hostileBody := `{"error":{"message":"` + hostileEcho + `"}}`
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: hostileBody},
			ntvReply{status: http.StatusUnauthorized, body: hostileBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (401)")
		for _, forbidden := range []string{ntvSecret, encoded, "data:", "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro não carrega o corpo upstream")
		}
		calls := api.allCalls()
		require.Len(t, calls, 2)
		for _, forbidden := range []string{ntvSecret, encoded, "data:image"} {
			assert.NotContains(t, calls[1].body, forbidden, "retry não carrega eco do corpo upstream")
		}
	})

	t.Run("200_decode_hostil_created_overflow_sanitizado", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileBody := `{"id":"chatcmpl-ntv","object":"chat.completion","created":99999999999999999999999999,"model":"` + ntvSecret + `","choices":[{"index":0,"message":{"role":"assistant","content":"data:image/png;base64,` + encoded + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: hostileBody})
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: invalid response from gateway")
		assert.Equal(t, 1, api.postsCount())
		for _, forbidden := range []string{"99999999999999999999999999", ntvSecret, encoded, "data:", "unmarshal", "ChatCompletionResponse", "created"} {
			assert.NotContains(t, err.Error(), forbidden, "erro de decode não expõe valores do corpo upstream")
		}
	})

	t.Run("retry_200_decode_hostil_created_overflow_sanitizado", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileBody := `{"id":"chatcmpl-ntv","object":"chat.completion","created":99999999999999999999999999,"model":"` + ntvSecret + `","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: hostileBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: invalid response from gateway")
		assert.Equal(t, 2, api.postsCount(), "400 com anexos enviados autoriza o retry único")
		assert.Equal(t, 1, mediaSrv.getsTotal(), "o retry não refaz o GET")
		for _, forbidden := range []string{"99999999999999999999999999", ntvSecret, encoded, "unmarshal", "created", ntvKey, "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro do retry também sanitizado")
		}
	})
}

const ntvRetryLogChild = "NTV_RETRY_LOG_CHILD"

func TestNativeRetryLog(t *testing.T) {
	if os.Getenv(ntvRetryLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeRetryLog$")
		cmd.Env = append(os.Environ(), ntvRetryLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		events := ntvLogEvents(t, text, "ai_multimodal_retry_text_only")
		require.Len(t, events, 2, "controle + message_id não canônico")
		assert.Equal(t, ntvMessageID, events[0]["message_id"])
		assert.EqualValues(t, http.StatusBadRequest, events[0]["status"])
		assert.EqualValues(t, 1, events[0]["attachment_count"])
		for _, event := range events {
			_, hasConv := event["conversation_id"]
			assert.False(t, hasConv, "conversation_id nunca entra no log")
			_, hasAtt := event["attachment_id"]
			assert.False(t, hasAtt, "attachment_id nunca entra no log")
			assert.EqualValues(t, http.StatusBadRequest, event["status"])
			assert.EqualValues(t, 1, event["attachment_count"])
		}
		_, hasID := events[1]["message_id"]
		assert.False(t, hasID, "message_id não canônico é omitido")
		for _, forbidden := range []string{
			ntvKey, ntvSecret, "127.0.0.1", "https://", "cdn.ntv.example", "ntv_msg_sig",
			"foto.png", "image/png", ntvConvID, ntvAttachID,
			base64.StdEncoding.EncodeToString(ntvPNG),
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	run := func(messageID string) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := ntvImageRequest(mediaSrv.url("/foto.png"))
		req.MessageID = messageID
		req.ConversationID = ntvConvID
		req.Messages[0].Attachments[0].ID = ntvAttachID
		_, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		require.Equal(t, 2, api.postsCount())
	}
	run(ntvMessageID)
	run("https://cdn.ntv.example/msg?sig=ntv_msg_sig")
}
