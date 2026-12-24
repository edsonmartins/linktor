package usecase_test

import (
	"context"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

type mmMessageRepo struct {
	lookupErr error
	linkErr   error
	order     []string
	repository.MessageRepository
	msgs map[string]*entity.Message
}

// FindMessageConversationID is the narrow ownership lookup used before
// FindByID (the database FindByID eagerly loads attachments).
func (r *mmMessageRepo) FindMessageConversationID(_ context.Context, id string) (string, error) {
	r.order = append(r.order, "link")
	if r.linkErr != nil {
		return "", r.linkErr
	}
	if m, ok := r.msgs[id]; ok {
		return m.ConversationID, nil
	}
	return "", apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")
}

func (r *mmMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	r.order = append(r.order, "message")
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	if m, ok := r.msgs[id]; ok {
		return m, nil
	}
	return nil, apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")
}

type mmChannelRepo struct {
	repository.ChannelRepository
	channel *entity.Channel
}

func (r mmChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.channel, nil
}

type mmConversationRepo struct {
	repository.ConversationRepository
	conversation *entity.Conversation
}

func (r mmConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conversation, nil
}

type mmResponseRepo struct {
	repository.AIResponseRepository
	failErr error
	last    *entity.AIResponse
	create  func(*entity.AIResponse) error
	find    func(context.Context, string) (*entity.AIResponse, error)
}

func (r *mmResponseRepo) FindByID(ctx context.Context, id string) (*entity.AIResponse, error) {
	if r.find != nil {
		return r.find(ctx, id)
	}
	return nil, apperrors.NotFound("AI response")
}

func (r *mmResponseRepo) Create(ctx context.Context, resp *entity.AIResponse) error {
	if r.create != nil {
		return r.create(resp)
	}
	if r.failErr != nil {
		return r.failErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.last = resp
	return nil
}

type mmContextRepo struct {
	repository.ConversationContextRepository
}

func (r mmContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{
		ID: "ctx-1", ConversationID: "conv-1",
		ContextWindow: []entity.ContextMessage{{Role: "user", Content: "pergunta anterior", MessageID: "msg-0"}},
	}, nil
}

func (r mmContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type mmProvider struct {
	service.AIProvider
	name    entity.AIProviderType
	lastReq *service.CompletionRequest
	out     *service.CompletionResponse
	err     error
	started chan struct{}
	release chan struct{}
}

func (p *mmProvider) Name() entity.AIProviderType {
	if p.name != "" {
		return p.name
	}
	return entity.AIProviderCustom
}

func (p *mmProvider) IsAvailable() bool { return true }

func (p *mmProvider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	p.lastReq = req
	if p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.out, nil
}

func mmBot(provider entity.AIProviderType) *entity.Bot {
	return &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: provider,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
}

func mmInput() *usecase.GenerateAIResponseInput {
	return &usecase.GenerateAIResponseInput{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", Content: "analise",
	}
}

// mmValidMessageID is a canonical UUID: only canonical UUIDs are eligible for
// the message_id log field.
const mmValidMessageID = "3f2b8c1d-4e5a-4b6c-8d7e-9f0a1b2c3d4e"

func mmLinkedRepo() *mmMessageRepo {
	return mmLinkedRepoFor("msg-1")
}

func mmLinkedRepoFor(id string) *mmMessageRepo {
	return &mmMessageRepo{msgs: map[string]*entity.Message{
		id: {ID: id, ConversationID: "conv-1"},
	}}
}
