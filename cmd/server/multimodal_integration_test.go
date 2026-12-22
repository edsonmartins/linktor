package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var v7intPNG = []byte("\x89PNG\r\n\x1a\npngdata")

const v7intFallbackMessage = "fallback-v7int"

type v7intMessageRepo struct {
	repository.MessageRepository
	mu          sync.Mutex
	convID      string
	msg         *entity.Message
	created     []*entity.Message
	attachments []*entity.MessageAttachment
}

func (r *v7intMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return r.convID, nil
}

func (r *v7intMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return r.msg, nil
}

func (r *v7intMessageRepo) Create(_ context.Context, m *entity.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, m)
	return nil
}

func (r *v7intMessageRepo) CreateAttachment(_ context.Context, a *entity.MessageAttachment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attachments = append(r.attachments, a)
	return nil
}

func (r *v7intMessageRepo) UpdateStatus(context.Context, string, entity.MessageStatus, string) error {
	return nil
}

type v7intChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7intChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.ch, nil
}

type v7intConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7intConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

func (r v7intConversationRepo) Update(context.Context, *entity.Conversation) error { return nil }

type v7intContactRepo struct {
	repository.ContactRepository
	contact *entity.Contact
}

func (r v7intContactRepo) FindByID(context.Context, string) (*entity.Contact, error) {
	return r.contact, nil
}

func (r v7intContactRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return []*entity.ContactIdentity{{ChannelType: string(entity.ChannelTypeWebChat), Identifier: "visitor-1"}}, nil
}

type v7intBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7intBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7intContextRepo struct {
	repository.ConversationContextRepository
	convID string
}

func (r v7intContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-" + r.convID, ConversationID: r.convID}, nil
}

func (r v7intContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7intResponseRepo struct {
	repository.AIResponseRepository
	mu   sync.Mutex
	last *entity.AIResponse
}

func (r *v7intResponseRepo) Create(_ context.Context, a *entity.AIResponse) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = a
	return nil
}

func (r *v7intResponseRepo) lastResponse() *entity.AIResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type v7intStore struct {
	mu             sync.Mutex
	objects        map[string][]byte
	uploadAttempts int
}

func (s *v7intStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploadAttempts++
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = append([]byte(nil), data...)
	return media.ProxyURL("https://api.test", key), nil
}

func (s *v7intStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func (s *v7intStore) GetURL(_ context.Context, key string) (string, error) {
	return media.ProxyURL("https://api.test", key), nil
}

func (s *v7intStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

func (s *v7intStore) objectCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects)
}

func (s *v7intStore) uploadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uploadAttempts
}

func (s *v7intStore) object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return append([]byte(nil), b...), ok
}

type v7intFixture struct {
	tenant    string
	uc        *usecase.GenerateAIResponseUseCase
	msgRepo   *v7intMessageRepo
	store     *v7intStore
	producer  *testutil.MockProducer
	respRepo  *v7intResponseRepo
	callback  nats.BotResponseHandler
	req       *nats.BotResponseRequest
	body      func() string
	requests  func() int
	mediaURL  string
	mediaGets func() int
}

// newV7intFixture wires a custom bot to a fake inference server; respond4xx
// makes the server reject every request with 400 instead of succeeding.
func newV7intFixture(t *testing.T, style string, threshold float64, withInputAttachment, respond4xx bool) *v7intFixture {
	t.Helper()
	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	contactID := "contact-" + runID
	botID := "bot-" + runID
	msgID := "msg-" + runID

	var bodyMu sync.Mutex
	var captured string
	requestCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodyMu.Lock()
		captured = string(b)
		requestCount++
		bodyMu.Unlock()
		if respond4xx {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		png := base64.StdEncoding.EncodeToString(v7intPNG)
		switch r.URL.Path {
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"id":"chatcmpl-v7","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + png + `"}}]}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		case "/v1/responses":
			_, _ = w.Write([]byte(`{"id":"resp-v7","model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"` + png + `"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	// Local media-proxy stand-in; the signer base is this server's origin, known only after it starts.
	var mediaMu sync.Mutex
	mediaGets := 0
	var mediaSigner *storage.MediaSigner
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		if key != "attachments/"+tenant+"/in.png" {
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

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider { return buildCustomAIProvider(bot, true) })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID, ContactID: contactID}
	contact := &entity.Contact{ID: contactID, TenantID: tenant}
	bot := &entity.Bot{
		ID: botID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{channelID},
		Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1/", CustomAPIKey: "sk-intg", CustomAPIStyle: style, ConfidenceThreshold: threshold, FallbackMessage: v7intFallbackMessage},
	}
	var inputAttachments []*entity.MessageAttachment
	if withInputAttachment {
		inputAttachments = []*entity.MessageAttachment{{
			ID: "att-" + runID, Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: media.ProxyURL(mediaSrv.URL, "attachments/"+tenant+"/in.png"),
		}}
	}
	msgRepo := &v7intMessageRepo{convID: convID, msg: &entity.Message{ID: msgID, ConversationID: convID, Attachments: inputAttachments}}
	store := &v7intStore{}
	producer := testutil.NewMockProducer()
	respRepo := &v7intResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7intBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(v7intContextRepo{convID: convID}, nil), nil, producer,
		v7intChannelRepo{ch: ch}, v7intConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, store, mediaSigner, egress.Policy{AllowLocal: true}, mediaSrv.URL))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7intConversationRepo{conv: conv}, v7intChannelRepo{ch: ch}, v7intContactRepo{contact: contact}, producer)

	return &v7intFixture{
		tenant: tenant, uc: uc, msgRepo: msgRepo, store: store, producer: producer, respRepo: respRepo,
		callback: botResponseCallback(uc, sendUC),
		req:      &nats.BotResponseRequest{MessageID: msgID, ConversationID: convID, TenantID: tenant, ChannelID: channelID, BotID: botID, Content: ""},
		body: func() string {
			bodyMu.Lock()
			defer bodyMu.Unlock()
			return captured
		},
		requests: func() int {
			bodyMu.Lock()
			defer bodyMu.Unlock()
			return requestCount
		},
		mediaURL: mediaSrv.URL,
		mediaGets: func() int {
			mediaMu.Lock()
			defer mediaMu.Unlock()
			return mediaGets
		},
	}
}

func v7intDeliverViaJetStream(t *testing.T, endpoint string, callback nats.BotResponseHandler, req *nats.BotResponseRequest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	ai := nats.NewAIConsumer(client)
	require.NoError(t, ai.EnsureStream(ctx))
	subject := nats.SubjectBotResponse(req.TenantID)
	t.Cleanup(func() {
		ai.Stop()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelCleanup()
		stream, err := client.JetStream().Stream(cleanupCtx, nats.StreamAI)
		if err != nil {
			return
		}
		_ = stream.DeleteConsumer(cleanupCtx, nats.ConsumerAIResponder)
		_ = stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subject))
	})

	done := make(chan error, 1)
	require.NoError(t, ai.SubscribeBotResponse(ctx, func(deliveryCtx context.Context, r *nats.BotResponseRequest) error {
		err := callback(deliveryCtx, r)
		select {
		case done <- err:
		default:
		}
		return err
	}))
	require.NoError(t, nats.NewProducer(client).PublishBotResponse(ctx, req))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	consumer, err := client.JetStream().Consumer(ctx, nats.StreamAI, nats.ConsumerAIResponder)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 0 && info.NumPending == 0 &&
			info.Delivered.Consumer > 0 && info.AckFloor.Consumer == info.Delivered.Consumer
	}, 5*time.Second, 20*time.Millisecond)
}

func TestGenerateAIResponse_Integration(t *testing.T) {
	for _, style := range []string{entity.CustomAPIStyleChatCompletions, entity.CustomAPIStyleResponses} {
		t.Run(style, func(t *testing.T) {
			f := newV7intFixture(t, style, 0, true, false)
			if endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL"); endpoint != "" {
				v7intDeliverViaJetStream(t, endpoint, f.callback, f.req)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				require.NoError(t, f.callback(ctx, f.req))
			}

			body := f.body()
			expectedDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(v7intPNG)
			assert.Contains(t, body, expectedDataURL, "input attachment must be sent inline as the full data URL")
			assert.NotContains(t, body, "sig=", "the inline contract must not leak media signatures")
			assert.NotContains(t, body, "exp=")
			assert.NotContains(t, body, f.mediaURL, "the provider payload must not reference the media server")
			assert.NotContains(t, body, "127.0.0.1")
			assert.Equal(t, 1, f.mediaGets(), "input media must be fetched exactly once")
			assert.NotContains(t, body, `"text":""`, "media parts must omit the empty text key")
			if style == entity.CustomAPIStyleResponses {
				assert.Contains(t, body, `"type":"input_image"`)
			} else {
				assert.Contains(t, body, `"type":"image_url"`)
			}

			require.Len(t, f.producer.OutboundMessages, 1)
			ob := f.producer.OutboundMessages[0]
			assert.Empty(t, ob.Content)
			assert.Equal(t, string(entity.ContentTypeImage), ob.ContentType)
			require.Len(t, ob.Attachments, 1)
			att := ob.Attachments[0]
			assert.Equal(t, "image", att.Type)
			assert.Equal(t, "image/png", att.MimeType)
			assert.Contains(t, att.URL, "/api/v1/media/attachments/"+f.tenant+"/ai/")
			assert.NotContains(t, att.URL, "sig=")
			assert.NotContains(t, att.URL, "exp=")
			key, ok := storage.MediaKeyFromURL(att.URL)
			require.True(t, ok)
			stored, ok := f.store.object(key)
			require.True(t, ok, "stored object must exist for the durable URL")
			assert.Equal(t, v7intPNG, stored)

			f.msgRepo.mu.Lock()
			require.Len(t, f.msgRepo.created, 1)
			created := f.msgRepo.created[0]
			require.Len(t, f.msgRepo.attachments, 1)
			persisted := f.msgRepo.attachments[0]
			f.msgRepo.mu.Unlock()
			assert.Empty(t, created.Content)
			assert.Equal(t, entity.ContentTypeImage, created.ContentType)
			assert.Equal(t, entity.SenderTypeBot, created.SenderType)
			assert.Equal(t, att.URL, persisted.URL)
			assert.Equal(t, "m", ob.Metadata["ai_model"])
			assert.Equal(t, "0.85", ob.Metadata["ai_confidence"])

			audit := f.respRepo.lastResponse()
			require.NotNil(t, audit)
			refs, ok := audit.Prompt["output_attachments"].([]map[string]interface{})
			require.True(t, ok, "audit must reference output attachments")
			require.Len(t, refs, 1)
			assert.Equal(t, att.URL, refs[0]["url"])
			assert.Equal(t, "image/png", refs[0]["mime_type"])
			promptJSON, err := json.Marshal(audit.Prompt)
			require.NoError(t, err)
			assert.Contains(t, string(promptJSON), "attachments/"+f.tenant+"/in.png")
			assert.NotContains(t, string(promptJSON), "sig=")
			assert.NotContains(t, string(promptJSON), "exp=")
		})
	}
}

func TestGenerateAIResponse_IntegrationEscalation(t *testing.T) {
	f := newV7intFixture(t, entity.CustomAPIStyleResponses, 0.99, false, false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, f.callback(ctx, f.req))

	assert.Zero(t, f.store.uploadCount(), "escalated result must not attempt any upload")
	assert.Zero(t, f.store.objectCount())
	assert.Empty(t, f.producer.OutboundMessages)
	f.msgRepo.mu.Lock()
	assert.Empty(t, f.msgRepo.created)
	f.msgRepo.mu.Unlock()
	audit := f.respRepo.lastResponse()
	require.NotNil(t, audit)
	_, hasOutput := audit.Prompt["output_attachments"]
	assert.False(t, hasOutput, "escalated result must not reference output attachments")
}

func TestGenerateAIResponse_IntegrationRetryFailureEscalation(t *testing.T) {
	f := newV7intFixture(t, entity.CustomAPIStyleResponses, 0, true, true)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Production entry point: the escalated result must not send anything.
	require.NoError(t, f.callback(ctx, f.req))
	assert.Equal(t, 2, f.requests(), "the text-only retry must fail too: exactly two POSTs")
	assert.Zero(t, f.store.uploadCount(), "escalated result must not attempt any upload")
	assert.Zero(t, f.store.objectCount())
	assert.Empty(t, f.producer.OutboundMessages)
	f.msgRepo.mu.Lock()
	assert.Empty(t, f.msgRepo.created)
	f.msgRepo.mu.Unlock()

	// The failure path returns before the audit write and the response event,
	// so the escalation contract is observed on a second run of the same
	// failing endpoint.
	out, err := f.uc.Execute(ctx, &usecase.GenerateAIResponseInput{
		MessageID:      f.req.MessageID,
		ConversationID: f.req.ConversationID,
		TenantID:       f.req.TenantID,
		ChannelID:      f.req.ChannelID,
		Content:        f.req.Content,
	})
	require.NoError(t, err)
	assert.True(t, out.ShouldEscalate, "the retry failure must escalate the conversation")
	assert.Equal(t, v7intFallbackMessage, out.Response, "the escalation must carry the fallback message")

	// Neither run writes an audit, so nothing references output attachments.
	assert.Nil(t, f.respRepo.lastResponse(), "the failure path must not persist an audit")
}
