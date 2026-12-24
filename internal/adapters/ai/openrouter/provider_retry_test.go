package openrouter

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

const orRetryCanonicalMessageID = "3f2504e0-4f89-11d3-9a0c-0305e82c3828"

func TestOpenRouterMultimodalRetryReal4xxTextOnlyOnce(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"model does not accept image sk-or-test"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "um retry texto-only")
	assert.Equal(t, 1, f.getCount(), "GET não se repete no retry")

	bodies := f.postBodies()
	require.Len(t, bodies, 2)
	first := orDecodeMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := orContentParts(t, first[0].Content)
	require.Len(t, firstParts, 2)
	assert.Equal(t, "text", firstParts[0]["type"])
	assert.Equal(t, "olha", firstParts[0]["text"])
	assert.Equal(t, "image_url", firstParts[1]["type"])

	second := orDecodeMessages(t, bodies[1])
	require.Len(t, second, 1)
	assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]",
		orContentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(orTestPNG))

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`)
	assert.Contains(t, logged, `"attachment_count":1`)
	assert.Contains(t, logged, `"message_id":"`+orRetryCanonicalMessageID+`"`)
	for _, forbidden := range []string{
		"sk-or-test", "data:", base64.StdEncoding.EncodeToString(orTestPNG),
		"foto.png", f.mediaSrv.URL, "model does not accept image",
	} {
		assert.NotContains(t, logged, forbidden)
	}
}

func TestOpenRouterMultimodalRetrySecondFailurePropagates(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(orTestPNG)
	hostile := `{"error":{"code":400,"message":"still rejected ` + mediaB64 + ` sk-or-test https://cdn.example/foto.png?sig=SIG"}}`
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(hostile))
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
	require.Error(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount(), "exatamente um retry; a segunda falha propaga")
	assert.Equal(t, 1, f.getCount())
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus(), "status final continua tipado")
	var ue *upstreamerr.UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, float64(400), ue.Code, "código original preservado")
	assert.Contains(t, err.Error(), "API error (400)")
	for _, forbidden := range []string{mediaB64, "still rejected", "sk-or-test", "cdn.example", "SIG", "foto.png"} {
		assert.NotContains(t, err.Error(), forbidden)
		assert.NotContains(t, ue.SanitizedUpstreamDiagnostic(), forbidden)
	}
	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
}

func TestOpenRouterMultimodalRetryMatrixWithoutRetry(t *testing.T) {
	t.Run("4xx_sem_anexos", func(t *testing.T) {
		f := newORMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"bad request sk-or-test"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("oi"))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Zero(t, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(400), ue.Code)
		assert.Equal(t, http.StatusBadRequest, ue.HTTPStatus())
		assert.NotContains(t, err.Error(), "bad request")
	})

	t.Run("5xx_com_anexos", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"upstream exploded"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount())
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(503), ue.Code)
		assert.Equal(t, http.StatusServiceUnavailable, ue.HTTPStatus())
		assert.NotContains(t, err.Error(), "upstream exploded")
	})

	t.Run("4xx_com_anexos_todos_degradados", func(t *testing.T) {
		f := newORMultimodalFixture(t, nil, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"bad request"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "invalido.png", URL: "ftp://example.invalid/invalido.png"}
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", invalid))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "sem anexo efetivamente enviado não há retry")
		assert.Zero(t, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		messages := orDecodeMessages(t, f.postBodies()[0])
		require.Len(t, messages, 1)
		assert.Equal(t, "olha\n[Anexo image \"invalido.png\" não enviado ao modelo: URL inválida.]",
			orContentString(t, messages[0].Content))
	})

	t.Run("status_201_com_codigo_embutido_nao_faz_retry", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"embedded code in 201"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "status real 201 não classifica o código embutido")
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(402), ue.Code, "código original preservado estruturado")
		assert.Equal(t, http.StatusCreated, ue.HTTPStatus(), "status real governa")
		assert.NotContains(t, err.Error(), "embedded code in 201")
	})

	t.Run("status_302_com_codigo_embutido_nao_faz_retry", func(t *testing.T) {
		f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"embedded code in 302"}}`))
		})
		logs := orCaptureWarnLogs(t)
		p := f.provider(true)
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		require.Error(t, err)
		assert.Equal(t, 1, f.postCount(), "302 sem Location com código embutido não faz retry")
		assert.Equal(t, 1, f.getCount())
		assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, err, &ue)
		assert.Equal(t, float64(402), ue.Code)
		assert.Equal(t, http.StatusFound, ue.HTTPStatus(), "status real governa")
		assert.NotContains(t, err.Error(), "embedded code in 302")
	})

	t.Run("status_inferido_de_texto_pelo_wrap_nao_habilita_retry", func(t *testing.T) {
		wrapped := fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(errors.New("API error (401): HOSTILE_FREE_TEXT")))
		var statusErr mediamap.StatusError
		require.ErrorAs(t, wrapped, &statusErr)
		assert.Zero(t, statusErr.HTTPStatus(), "status de texto legado não classifica retry")
		assert.False(t, mediamap.RetryEligible(wrapped, 1), "status inferido de texto livre não habilita retry")
		var ue *upstreamerr.UpstreamError
		require.ErrorAs(t, wrapped, &ue)
		assert.Equal(t, http.StatusUnauthorized, ue.StatusCode, "diagnóstico legado preservado")
		assert.Contains(t, wrapped.Error(), "API error (401)")
		assert.NotContains(t, wrapped.Error(), "HOSTILE_FREE_TEXT")
	})
}

func TestOpenRouterMultimodalRetryCanceledContextPropagates(t *testing.T) {
	received := make(chan struct{}, 1)
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(_ http.ResponseWriter, r *http.Request, _ int, _ string) {
		select {
		case received <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		done <- err
	}()
	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("POST multimodal não chegou ao servidor")
	}
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("Complete não retornou após cancelamento")
	}
	assert.Equal(t, 1, f.postCount())
	assert.Equal(t, 1, f.getCount())
	assert.NotContains(t, logs(), "ai_multimodal_retry_text_only")
}

func TestOpenRouterMultimodalRetryPreservesNotesAndNoRedownload(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"model rejected media"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "quebrado.png", URL: "ftp://example.invalid/quebrado.png"}
	tooLarge := orImageAttachment(f.mediaURL("/foto.png"), "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	_, err := p.Complete(context.Background(), orRequestWithAttachments("olha",
		orImageAttachment(f.mediaURL("/foto.png"), "foto.png"), invalid, tooLarge))
	require.NoError(t, err)
	logged := logs()

	assert.Equal(t, 2, f.postCount())
	assert.Equal(t, 1, f.getCount(), "somente a imagem enviada foi baixada, uma vez")
	assert.Equal(t, 1, f.getCountFor("/foto.png"))

	bodies := f.postBodies()
	first := orDecodeMessages(t, bodies[0])
	require.Len(t, first, 1)
	firstParts := orContentParts(t, first[0].Content)
	require.Len(t, firstParts, 2, "texto com as duas notas + imagem")
	wantFirstText := "olha\n" +
		`[Anexo image "quebrado.png" não enviado ao modelo: URL inválida.]` + "\n" +
		`[Anexo image "grande.png" não enviado ao modelo: tamanho acima do limite.]`
	assert.Equal(t, wantFirstText, firstParts[0]["text"])
	assert.Equal(t, "image_url", firstParts[1]["type"])

	second := orDecodeMessages(t, bodies[1])
	require.Len(t, second, 1)
	wantRetry := wantFirstText + "\n" +
		`[Anexo image "foto.png" retirado nesta tentativa somente texto.]`
	assert.Equal(t, wantRetry, orContentString(t, second[0].Content))
	assert.NotContains(t, bodies[1], "data:")
	assert.NotContains(t, bodies[1], base64.StdEncoding.EncodeToString(orTestPNG))

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	assert.Contains(t, logged, `"status":400`, "o status real da resposta vence o código embutido")
	assert.Contains(t, logged, `"attachment_count":1`)
}

func TestOpenRouterMultimodalRetryLogOnlyCanonicalMessageID(t *testing.T) {
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"rejected"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	logs := orCaptureWarnLogs(t)
	p := f.provider(true)
	req := orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png"))
	req.MessageID = "https://cdn.example/a.png?sig=HOSTILE_MSG_ID"
	req.ConversationID = "Bearer HOSTILE_CONV_TOKEN"
	_, err := p.Complete(context.Background(), req)
	require.NoError(t, err)
	logged := logs()

	assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
	for _, forbidden := range []string{"message_id", "HOSTILE_MSG_ID", "HOSTILE_CONV_TOKEN", "conversation_id", "cdn.example"} {
		assert.NotContains(t, logged, forbidden)
	}
}

type orInBandCase struct {
	name          string
	body          string
	withMedia     bool
	wantPosts     int
	wantErr       bool
	wantCode      any
	wantHTTP      int
	wantLog       bool
	wantLogStatus int
}

func TestOpenRouterMultimodalRetryInBandTopLevel(t *testing.T) {
	cases := []orInBandCase{
		{name: "4xx_reconhecido_com_anexos", body: `{"error":{"code":402,"message":"credits exhausted sk-or-test"}}`, withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "4xx_reconhecido_sem_anexos", body: `{"error":{"code":402,"message":"credits exhausted sk-or-test"}}`, wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "4xx_429_com_anexos", body: `{"error":{"code":429,"message":"rate limited"}}`, withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 429},
		{name: "5xx_com_anexos", body: `{"error":{"code":502,"message":"upstream failed"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "5xx_sem_anexos", body: `{"error":{"code":502,"message":"upstream failed"}}`, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "codigo_ausente_com_anexos", body: `{"error":{"message":"no code"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 200},
		{name: "codigo_ausente_sem_anexos", body: `{"error":{"message":"no code"}}`, wantPosts: 1, wantErr: true, wantHTTP: 200},
		{name: "codigo_desconhecido_com_anexos", body: `{"error":{"code":999,"message":"unknown"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 200},
		{name: "codigo_desconhecido_sem_anexos", body: `{"error":{"code":999,"message":"unknown"}}`, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 200},
		{name: "codigo_string_desconhecido_com_anexos", body: `{"error":{"code":"weird_code","message":"unknown"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: "weird_code", wantHTTP: 200},
		{name: "codigo_string_conhecido_sem_classe", body: `{"error":{"code":"invalid_key","message":"bad key sk-or-test"}}`, withMedia: true, wantPosts: 1, wantErr: true, wantCode: "invalid_key", wantHTTP: 200},
		{name: "erro_string_sem_codigo", body: `{"error":"plain free text sk-or-test"}`, withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := tc.body
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if attempt == 1 {
					_, _ = w.Write([]byte(reply))
					return
				}
				_, _ = w.Write(orChatOK)
			})
			logs := orCaptureWarnLogs(t)
			p := f.provider(true)
			var atts []service.MediaAttachment
			if tc.withMedia {
				atts = []service.MediaAttachment{orImageAttachment(f.mediaURL("/foto.png"), "foto.png")}
			}
			resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", atts...))
			logged := logs()

			assert.Equal(t, tc.wantPosts, f.postCount())
			if tc.withMedia {
				assert.Equal(t, 1, f.getCount(), "um único GET, sem re-download no retry")
			} else {
				assert.Zero(t, f.getCount())
			}
			if tc.wantLog {
				assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
				assert.Contains(t, logged, fmt.Sprintf(`"status":%d`, tc.wantLogStatus))
				assert.Contains(t, logged, `"attachment_count":1`)
				for _, forbidden := range []string{"sk-or-test", "credits exhausted", "rate limited"} {
					assert.NotContains(t, logged, forbidden)
				}
				bodies := f.postBodies()
				require.Len(t, bodies, 2)
				assert.NotContains(t, bodies[1], "data:")
				second := orDecodeMessages(t, bodies[1])
				require.Len(t, second, 1)
				assert.Equal(t, "olha\n[Anexo image \"foto.png\" retirado nesta tentativa somente texto.]",
					orContentString(t, second[0].Content))
			} else {
				assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
			}
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, resp)
				var ue *upstreamerr.UpstreamError
				require.ErrorAs(t, err, &ue)
				if tc.wantCode == nil {
					assert.Nil(t, ue.Code, "código ausente não ganha código inventado")
				} else {
					assert.Equal(t, tc.wantCode, ue.Code, "código original preservado estruturado")
				}
				assert.Equal(t, tc.wantHTTP, ue.HTTPStatus(), "classe 4xx/5xx só do código estruturado")
				for _, forbidden := range []string{
					"credits exhausted", "upstream failed", "plain free text", "no code",
					"unknown", "bad key", "sk-or-test", "weird_code",
				} {
					assert.NotContains(t, err.Error(), forbidden)
				}
			} else {
				require.NoError(t, err)
				require.NotNil(t, resp)
				assert.Equal(t, "ok", resp.Content)
			}
		})
	}
}

func orChoiceErrorBody(finishReason, errJSON string) string {
	errField := ""
	if errJSON != "" {
		errField = `,"error":` + errJSON
	}
	return `{"id":"gen-test","object":"chat.completion","model":"openai/gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"partial"},"finish_reason":"` + finishReason + `"` + errField + `}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
}

func TestOpenRouterMultimodalRetryInBandChoice(t *testing.T) {
	cases := []orInBandCase{
		{name: "choice_4xx_com_anexos", body: orChoiceErrorBody("stop", `{"code":402,"message":"credits sk-or-test"}`), withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "choice_4xx_sem_anexos", body: orChoiceErrorBody("stop", `{"code":402,"message":"credits sk-or-test"}`), wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "choice_5xx_com_anexos", body: orChoiceErrorBody("stop", `{"code":502,"message":"upstream failed"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "choice_5xx_sem_anexos", body: orChoiceErrorBody("stop", `{"code":502,"message":"upstream failed"}`), wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
		{name: "choice_codigo_ausente_com_anexos", body: orChoiceErrorBody("stop", `{"message":"no code"}`), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "choice_codigo_ausente_sem_anexos", body: orChoiceErrorBody("stop", `{"message":"no code"}`), wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "choice_codigo_desconhecido", body: orChoiceErrorBody("stop", `{"code":999,"message":"unknown"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 0},
		{name: "choice_codigo_desconhecido_sem_anexos", body: orChoiceErrorBody("stop", `{"code":999,"message":"unknown"}`), wantPosts: 1, wantErr: true, wantCode: float64(999), wantHTTP: 0},
		{name: "choice_erro_string_sem_codigo", body: orChoiceErrorBody("stop", `"plain free text sk-or-test"`), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_sem_codigo_com_anexos", body: orChoiceErrorBody("error", ""), withMedia: true, wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_sem_codigo_sem_anexos", body: orChoiceErrorBody("error", ""), wantPosts: 1, wantErr: true, wantHTTP: 0},
		{name: "finish_reason_error_4xx_com_anexos", body: orChoiceErrorBody("error", `{"code":402,"message":"credits"}`), withMedia: true, wantPosts: 2, wantLog: true, wantLogStatus: 402},
		{name: "finish_reason_error_4xx_sem_anexos", body: orChoiceErrorBody("error", `{"code":402,"message":"credits"}`), wantPosts: 1, wantErr: true, wantCode: float64(402), wantHTTP: 402},
		{name: "finish_reason_error_5xx_com_anexos", body: orChoiceErrorBody("error", `{"code":502,"message":"upstream failed"}`), withMedia: true, wantPosts: 1, wantErr: true, wantCode: float64(502), wantHTTP: 502},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := tc.body
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if attempt == 1 {
					_, _ = w.Write([]byte(reply))
					return
				}
				_, _ = w.Write(orChatOK)
			})
			logs := orCaptureWarnLogs(t)
			p := f.provider(true)
			var atts []service.MediaAttachment
			if tc.withMedia {
				atts = []service.MediaAttachment{orImageAttachment(f.mediaURL("/foto.png"), "foto.png")}
			}
			resp, err := p.Complete(context.Background(), orRequestWithAttachments("olha", atts...))
			logged := logs()

			assert.Equal(t, tc.wantPosts, f.postCount())
			if tc.withMedia {
				assert.Equal(t, 1, f.getCount(), "um único GET, sem re-download no retry")
			} else {
				assert.Zero(t, f.getCount())
			}
			if tc.wantLog {
				assert.Contains(t, logged, `"msg":"ai_multimodal_retry_text_only"`)
				assert.Contains(t, logged, fmt.Sprintf(`"status":%d`, tc.wantLogStatus))
				assert.Contains(t, logged, `"attachment_count":1`)
				for _, forbidden := range []string{"sk-or-test", "credits"} {
					assert.NotContains(t, logged, forbidden)
				}
			} else {
				assert.NotContains(t, logged, "ai_multimodal_retry_text_only")
			}
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, resp)
				var ue *upstreamerr.UpstreamError
				require.ErrorAs(t, err, &ue)
				if tc.wantCode == nil {
					assert.Nil(t, ue.Code, "código ausente não ganha código inventado")
				} else {
					assert.Equal(t, tc.wantCode, ue.Code)
				}
				assert.Equal(t, tc.wantHTTP, ue.HTTPStatus())
				for _, forbidden := range []string{
					"credits sk-or-test", "upstream failed", "plain free text", "no code",
					"unknown", "sk-or-test",
				} {
					assert.NotContains(t, err.Error(), forbidden)
				}
			} else {
				require.NoError(t, err)
				require.NotNil(t, resp)
				assert.Equal(t, "ok", resp.Content)
			}
		})
	}
}

func TestOpenRouterMultimodalAdmissionHeldThroughRetry(t *testing.T) {
	withAdmission(t, mediamap.NewAdmission(1))
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblockRetry := func() { releaseOnce.Do(func() { close(releaseRetry) }) }
	t.Cleanup(unblockRetry)
	f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, attempt int, _ string) {
		if attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":400,"message":"retry please"}}`))
			return
		}
		startOnce.Do(func() { close(retryStarted) })
		<-releaseRetry
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(orChatOK)
	})
	p := f.provider(true)
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(f.mediaURL("/foto.png"), "foto.png")))
		done <- err
	}()
	select {
	case <-retryStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("retry texto-only não iniciou")
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	extraRelease, err := mediamap.DefaultAdmission.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "permissão permanece retida durante o retry")
	assert.Nil(t, extraRelease)
	unblockRetry()
	require.NoError(t, <-done)
	afterRelease, err := mediamap.DefaultAdmission.Acquire(context.Background())
	require.NoError(t, err, "permissão liberada ao fim do retry")
	afterRelease()
}

func TestOpenRouterMultimodalHostileResponsesOmitUpstreamBody(t *testing.T) {
	mediaB64 := base64.StdEncoding.EncodeToString(orTestPNG)
	cases := []struct {
		name     string
		status   int
		retries  bool
		wantCode any
		body     func(mediaURL string) string
	}{
		{
			name:    "http_4xx_corpo_nao_envelope",
			status:  http.StatusBadRequest,
			retries: true,
			body: func(mediaURL string) string {
				return `{"detail":"media echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}`
			},
		},
		{
			name:     "http_4xx_envelope",
			status:   http.StatusBadRequest,
			retries:  true,
			wantCode: float64(400),
			body: func(mediaURL string) string {
				return `{"error":{"code":400,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
		{
			name:     "http_200_inline_5xx_sem_retry",
			status:   http.StatusOK,
			wantCode: float64(502),
			body: func(mediaURL string) string {
				return `{"error":{"code":502,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
		{
			name:     "http_200_inline_4xx_retry_falho",
			status:   http.StatusOK,
			retries:  true,
			wantCode: float64(402),
			body: func(mediaURL string) string {
				return `{"error":{"code":402,"message":"echo ` + mediaB64 + ` ` + mediaURL + ` sk-or-test HOSTILE_FREE_TEXT"}}`
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hostile string
			f := newORMultimodalFixture(t, map[string][]byte{"/foto.png": orTestPNG}, func(w http.ResponseWriter, _ *http.Request, _ int, _ string) {
				w.Header().Set("Content-Type", "application/json")
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
				}
				_, _ = w.Write([]byte(hostile))
			})
			mediaURL := f.mediaURL("/foto.png")
			hostile = tc.body(mediaURL)
			p := f.provider(true)
			_, err := p.Complete(context.Background(), orRequestWithAttachments("olha", orImageAttachment(mediaURL, "foto.png")))
			require.Error(t, err)

			wantPosts := 1
			if tc.retries {
				wantPosts = 2
			}
			assert.Equal(t, wantPosts, f.postCount())
			assert.Equal(t, 1, f.getCount())
			var ue *upstreamerr.UpstreamError
			require.ErrorAs(t, err, &ue)
			if tc.wantCode == nil {
				assert.Nil(t, ue.Code)
			} else {
				assert.Equal(t, tc.wantCode, ue.Code)
			}
			diag := ue.SanitizedUpstreamDiagnostic()
			require.NotEmpty(t, diag)
			for _, forbidden := range []string{
				mediaB64, mediaURL, "sk-or-test", "HOSTILE_FREE_TEXT", "127.0.0.1", "data:",
			} {
				assert.NotContains(t, err.Error(), forbidden)
				assert.NotContains(t, diag, forbidden)
				assert.NotContains(t, ue.Body, forbidden)
			}
		})
	}
}
