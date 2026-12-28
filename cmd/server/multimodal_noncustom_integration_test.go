package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/testutil"
)

type v7ncFixture struct {
	legacy    func(context.Context) (*service.BotResponse, error)
	uc        *usecase.GenerateAIResponseUseCase
	callback  nats.BotResponseHandler
	req       *nats.BotResponseRequest
	msgRepo   *v7intMessageRepo
	producer  *testutil.MockProducer
	respRepo  *v7intResponseRepo
	tenant    string
	mediaURL  string
	mediaGets func() int
	posts     func() []string
}

func newV7NonCustomFixture(t *testing.T, serveMedia bool, api func(w http.ResponseWriter, attempt int, body string)) *v7ncFixture {
	t.Helper()
	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	contactID := "contact-" + runID
	botID := "bot-" + runID
	msgID := "msg-" + runID

	var postsMu sync.Mutex
	var posts []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		raw, _ := io.ReadAll(r.Body)
		postsMu.Lock()
		posts = append(posts, string(raw))
		attempt := len(posts)
		postsMu.Unlock()
		api(w, attempt, string(raw))
	}))
	t.Cleanup(apiSrv.Close)

	var mediaMu sync.Mutex
	mediaGets := 0
	var mediaSigner *storage.MediaSigner
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		mediaMu.Lock()
		mediaGets++
		signer := mediaSigner
		mediaMu.Unlock()
		key, ok := storage.MediaKeyFromURL(r.URL.String())
		query := r.URL.Query()
		if !ok || signer.Verify(key, query.Get("exp"), query.Get("sig")) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !serveMedia || key != "attachments/"+tenant+"/in.png" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(v7intPNG)
	}))
	t.Cleanup(mediaSrv.Close)
	mediaMu.Lock()
	mediaSigner = storage.NewMediaSigner("secret", mediaSrv.URL, time.Hour)
	mediaMu.Unlock()

	orig := http.DefaultTransport
	http.DefaultTransport = nativeWiringRewriteTransport{base: orig, host: strings.TrimPrefix(apiSrv.URL, "http://")}
	// OpenAI only: calls finish synchronously before the next fixture.
	t.Cleanup(func() { http.DefaultTransport = orig })

	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID, ContactID: contactID}
	contact := &entity.Contact{ID: contactID, TenantID: tenant}
	bot := &entity.Bot{
		ID: botID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI,
		Model: "gpt-4o-mini", Channels: []string{channelID},
		Config: entity.BotConfig{ConfidenceThreshold: 0.5, FallbackMessage: "fallback"},
	}

	factory := service.NewAIProviderFactory()
	registerAIProviderBuilders(factory)
	factory.SetProviderEnvConfig(service.ProviderEnvConfig{AllowLocalEndpoints: true})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-v7nc-secret"})

	msgRepo := &v7intMessageRepo{convID: convID, msg: &entity.Message{
		ID: msgID, ConversationID: convID,
		Attachments: []*entity.MessageAttachment{{
			ID: "att-" + runID, Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: media.ProxyURL(mediaSrv.URL, "attachments/"+tenant+"/in.png"),
		}},
	}}
	store := &v7intStore{}
	producer := testutil.NewMockProducer()
	respRepo := &v7intResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7intBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(v7intContextRepo{convID: convID}, nil), nil, producer,
		v7intChannelRepo{ch: ch}, v7intConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, store, mediaSigner, egress.Policy{AllowLocal: true}, mediaSrv.URL))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7intConversationRepo{conv: conv}, v7intChannelRepo{ch: ch}, v7intContactRepo{contact: contact}, producer)

	return &v7ncFixture{
		legacy: func(ctx context.Context) (*service.BotResponse, error) {
			repo := v7intContextRepo{convID: convID}
			svc := service.NewBotService(v7intBotRepo{bot: bot}, v7intChannelRepo{ch: ch}, repo,
				service.NewConversationContextService(repo, nil), factory, nil)
			svc.SetMediaSigner(mediaSigner, mediaSrv.URL)
			msg := *msgRepo.msg
			msg.Content = "olha"
			return svc.ProcessMessage(ctx, &msg, conv, bot)
		},
		uc:       uc,
		callback: botResponseCallback(uc, sendUC),
		req:      &nats.BotResponseRequest{MessageID: msgID, ConversationID: convID, TenantID: tenant, ChannelID: channelID, BotID: botID},
		msgRepo:  msgRepo, producer: producer, respRepo: respRepo,
		tenant: tenant, mediaURL: mediaSrv.URL,
		mediaGets: func() int { mediaMu.Lock(); defer mediaMu.Unlock(); return mediaGets },
		posts: func() []string {
			postsMu.Lock()
			defer postsMu.Unlock()
			return append([]string(nil), posts...)
		},
	}
}

func v7ncOpenAIResponse(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"chatcmpl-v7nc","object":"chat.completion","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"` + content + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
}

func TestGenerateAIResponse_NonCustomIntegration(t *testing.T) {
	if os.Getenv("LINKTOR_NONCUSTOM_E2E_CHILD") != "1" {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestGenerateAIResponse_NonCustomIntegration$",
			"-test.timeout=120s")
		cmd.Env = append(os.Environ(), "LINKTOR_NONCUSTOM_E2E_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	t.Run("success_with_media", func(t *testing.T) {
		f := newV7NonCustomFixture(t, true, func(w http.ResponseWriter, _ int, _ string) {
			v7ncOpenAIResponse(w, "ok")
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, f.callback(ctx, f.req))

		assert.Equal(t, 1, f.mediaGets(), "anexo baixado uma vez pelo adapter nativo")
		posts := f.posts()
		require.Len(t, posts, 1, "resposta 200 não repete o POST")
		body := posts[0]
		assert.Contains(t, body, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(v7intPNG))
		assert.Contains(t, body, `"type":"image_url"`)
		assert.NotContains(t, body, "sig=")
		assert.NotContains(t, body, "exp=")
		assert.NotContains(t, body, f.mediaURL)
		assert.NotContains(t, body, "127.0.0.1")

		require.Len(t, f.producer.OutboundMessages, 1)
		assert.Equal(t, "ok", f.producer.OutboundMessages[0].Content)

		f.msgRepo.mu.Lock()
		created := append([]*entity.Message(nil), f.msgRepo.created...)
		f.msgRepo.mu.Unlock()
		require.Len(t, created, 1)
		assert.Equal(t, "ok", created[0].Content)

		audit := f.respRepo.lastResponse()
		require.NotNil(t, audit)
		promptJSON, err := json.Marshal(audit.Prompt)
		require.NoError(t, err)
		assert.Contains(t, string(promptJSON), "attachments/"+f.tenant+"/in.png")
		assert.NotContains(t, string(promptJSON), "sig=")
		assert.NotContains(t, string(promptJSON), "exp=")
	})

	t.Run("fetch_degradation_keeps_text_only_with_note", func(t *testing.T) {
		f := newV7NonCustomFixture(t, false, func(w http.ResponseWriter, _ int, _ string) {
			v7ncOpenAIResponse(w, "ok")
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, f.callback(ctx, f.req))

		assert.Equal(t, 1, f.mediaGets(), "GET único do anexo degradado")
		posts := f.posts()
		require.Len(t, posts, 1)
		var payload struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[0]), &payload))
		require.NotEmpty(t, payload.Messages)
		var content string
		require.NoError(t, json.Unmarshal(payload.Messages[len(payload.Messages)-1].Content, &content),
			"todos os anexos degradados mantêm content string")
		assert.Equal(t, `[Anexo image "a.png" não enviado ao modelo: falha ao obter o arquivo.]`, content)
		assert.NotContains(t, posts[0], "data:")
		assert.NotContains(t, posts[0], base64.StdEncoding.EncodeToString(v7intPNG))
		require.Len(t, f.producer.OutboundMessages, 1)
		assert.Equal(t, "ok", f.producer.OutboundMessages[0].Content)
	})

	checkRetry := func(t *testing.T, legacy bool) {
		t.Helper()
		f := newV7NonCustomFixture(t, true, func(w http.ResponseWriter, attempt int, _ string) {
			if attempt == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"rejected sk-v7nc-secret https://api.openai.com/v1"}}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"boom sk-v7nc-secret https://api.openai.com/v1/chat/completions a.png data:image/png;base64,QUJD"}}`))
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var result any
		if legacy {
			out, err := f.legacy(ctx)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Content)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			result = out
		} else {
			out, err := f.uc.Execute(ctx, &usecase.GenerateAIResponseInput{
				MessageID: f.req.MessageID, ConversationID: f.req.ConversationID,
				TenantID: f.req.TenantID, ChannelID: f.req.ChannelID,
			})
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Response)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			result = out
		}
		raw, err := json.Marshal(result)
		require.NoError(t, err)
		for _, forbidden := range []string{
			"sk-v7nc-secret", "api.openai.com", "a.png", "data:image", "https://", "http://", "sig=", "QUJD", base64.StdEncoding.EncodeToString(v7intPNG),
		} {
			assert.NotContains(t, string(raw), forbidden)
		}
		posts := f.posts()
		require.Len(t, posts, 2, "400 com anexos enviados faz um único retry texto-only")
		assert.Equal(t, 1, f.mediaGets(), "retry não baixa mídia de novo")
		assert.Contains(t, posts[0], "data:image/png;base64,"+base64.StdEncoding.EncodeToString(v7intPNG))
		var retry struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[1]), &retry))
		require.NotEmpty(t, retry.Messages)
		retryContent := retry.Messages[len(retry.Messages)-1].Content
		assert.Contains(t, retryContent, "retirado nesta tentativa somente texto")
		var retryNote string
		for _, line := range strings.Split(retryContent, "\n") {
			if strings.HasPrefix(line, `[Anexo image "a.png" retirado nesta tentativa somente texto.`) {
				retryNote = line
			}
		}
		require.NotEmpty(t, retryNote, "nota de retirada numa única linha")
		assert.Contains(t, retryNote, "Disponível para download em: "+f.mediaURL+"/api/v1/media/attachments/"+f.tenant+"/in.png?exp=")
		assert.Contains(t, retryNote, "&sig=")
		assert.True(t, strings.HasSuffix(retryNote, "]"), "URL assinada fecha a nota: %q", retryNote)
		assert.NotContains(t, posts[1], "data:")
		assert.NotContains(t, posts[1], base64.StdEncoding.EncodeToString(v7intPNG))
		assert.Nil(t, f.respRepo.lastResponse(), "falha do adapter não persiste auditoria")
	}
	t.Run("retry_failed_escalation_does_not_leak", func(t *testing.T) { checkRetry(t, false) })
	t.Run("legacy_retry_failed_escalation_does_not_leak", func(t *testing.T) { checkRetry(t, true) })
}
