package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
)

// ============================================================================
// MockBotRepository
// ============================================================================

type MockBotRepository struct {
	Bots            map[string]*entity.Bot
	ChannelBotMap   map[string]string // channelID -> botID
	StatusUpdates   map[string]entity.BotStatus
	DeletedIDs      []string
	ReturnError     error
	FindByChannelFn func(ctx context.Context, channelID string) (*entity.Bot, error)
	// LastUpdate records the bot as delivered to Update, before the
	// repository consumes the write-only clear flags.
	LastUpdate *entity.Bot
}

func NewMockBotRepository() *MockBotRepository {
	return &MockBotRepository{
		Bots:          make(map[string]*entity.Bot),
		ChannelBotMap: make(map[string]string),
		StatusUpdates: make(map[string]entity.BotStatus),
	}
}

func (m *MockBotRepository) Create(ctx context.Context, bot *entity.Bot) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Bots[bot.ID] = bot
	return nil
}

func (m *MockBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	bot, ok := m.Bots[id]
	if !ok {
		return nil, fmt.Errorf("bot not found: %s", id)
	}
	return bot, nil
}

func (m *MockBotRepository) FindByTenant(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.Bot, int64, error) {
	if m.ReturnError != nil {
		return nil, 0, m.ReturnError
	}
	var result []*entity.Bot
	for _, b := range m.Bots {
		if b.TenantID == tenantID {
			result = append(result, b)
		}
	}
	return result, int64(len(result)), nil
}

func (m *MockBotRepository) FindByChannel(ctx context.Context, channelID string) (*entity.Bot, error) {
	if m.FindByChannelFn != nil {
		return m.FindByChannelFn(ctx, channelID)
	}
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	botID, ok := m.ChannelBotMap[channelID]
	if !ok {
		return nil, fmt.Errorf("no bot for channel: %s", channelID)
	}
	bot, ok := m.Bots[botID]
	if !ok {
		return nil, fmt.Errorf("bot not found: %s", botID)
	}
	return bot, nil
}

func (m *MockBotRepository) FindActiveByTenant(ctx context.Context, tenantID string) ([]*entity.Bot, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	var result []*entity.Bot
	for _, b := range m.Bots {
		if b.TenantID == tenantID && b.Status == entity.BotStatusActive {
			result = append(result, b)
		}
	}
	return result, nil
}

func (m *MockBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.LastUpdate = bot
	out := *bot
	if existing, ok := m.Bots[bot.ID]; ok && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		if out.Config.CustomBaseURL != existing.Config.CustomBaseURL {
			if out.Config.CustomBaseURL == "" {
				return apperrors.New(apperrors.ErrCodeNotFound, "bot not found")
			}
			return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		out.Config.CustomAPIKey = existing.Config.CustomAPIKey
	}
	out.Config.ClearCustomAPIKey = false
	out.Config.ClearProviderAPIKey = false
	m.Bots[bot.ID] = &out
	return nil
}

func (m *MockBotRepository) UpdateStatus(ctx context.Context, id, tenantID string, status entity.BotStatus) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	bot, ok := m.Bots[id]
	if !ok {
		return fmt.Errorf("bot not found: %s", id)
	}
	bot.Status = status
	m.StatusUpdates[id] = status
	return nil
}

func (m *MockBotRepository) Delete(ctx context.Context, id, tenantID string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	delete(m.Bots, id)
	m.DeletedIDs = append(m.DeletedIDs, id)
	return nil
}

func (m *MockBotRepository) CountByTenant(ctx context.Context, tenantID string) (int64, error) {
	if m.ReturnError != nil {
		return 0, m.ReturnError
	}
	var count int64
	for _, b := range m.Bots {
		if b.TenantID == tenantID {
			count++
		}
	}
	return count, nil
}

func (m *MockBotRepository) AssignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.ChannelBotMap[channelID] = botID
	if bot, ok := m.Bots[botID]; ok {
		bot.AssignChannel(channelID)
	}
	return nil
}

func (m *MockBotRepository) UnassignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	delete(m.ChannelBotMap, channelID)
	if bot, ok := m.Bots[botID]; ok {
		bot.UnassignChannel(channelID)
	}
	return nil
}

// ============================================================================
// MockConversationContextRepository
// ============================================================================

type MockConversationContextRepository struct {
	Contexts    map[string]*entity.ConversationContext
	ReturnError error
}

func NewMockConversationContextRepository() *MockConversationContextRepository {
	return &MockConversationContextRepository{
		Contexts: make(map[string]*entity.ConversationContext),
	}
}

func (m *MockConversationContextRepository) Create(ctx context.Context, convContext *entity.ConversationContext) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Contexts[convContext.ID] = convContext
	return nil
}

func (m *MockConversationContextRepository) FindByID(ctx context.Context, id string) (*entity.ConversationContext, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	c, ok := m.Contexts[id]
	if !ok {
		return nil, fmt.Errorf("context not found: %s", id)
	}
	return c, nil
}

func (m *MockConversationContextRepository) FindByConversation(ctx context.Context, conversationID string) (*entity.ConversationContext, error) {
	if m.ReturnError != nil {
		return nil, m.ReturnError
	}
	for _, c := range m.Contexts {
		if c.ConversationID == conversationID {
			return c, nil
		}
	}
	return nil, fmt.Errorf("context not found for conversation: %s", conversationID)
}

func (m *MockConversationContextRepository) Update(ctx context.Context, convContext *entity.ConversationContext) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Contexts[convContext.ID] = convContext
	return nil
}

func (m *MockConversationContextRepository) UpdateIntent(ctx context.Context, id string, intent *entity.Intent) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	c, ok := m.Contexts[id]
	if !ok {
		return fmt.Errorf("context not found: %s", id)
	}
	c.Intent = intent
	return nil
}

func (m *MockConversationContextRepository) UpdateSentiment(ctx context.Context, id string, sentiment entity.Sentiment) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	c, ok := m.Contexts[id]
	if !ok {
		return fmt.Errorf("context not found: %s", id)
	}
	c.Sentiment = sentiment
	return nil
}

func (m *MockConversationContextRepository) UpdateContextWindow(ctx context.Context, id string, window []entity.ContextMessage) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	c, ok := m.Contexts[id]
	if !ok {
		return fmt.Errorf("context not found: %s", id)
	}
	c.ContextWindow = window
	return nil
}

func (m *MockConversationContextRepository) Delete(ctx context.Context, id string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	delete(m.Contexts, id)
	return nil
}

// ============================================================================
// Mock AIProvider for the factory
// ============================================================================

type mockAIProvider struct {
	name      entity.AIProviderType
	available bool
	err       error
	lastReq   *CompletionRequest
}

func (m *mockAIProvider) Name() entity.AIProviderType { return m.name }
func (m *mockAIProvider) Models() []string            { return []string{"test-model"} }
func (m *mockAIProvider) DefaultModel() string        { return "test-model" }
func (m *mockAIProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	m.lastReq = req
	if m.err != nil {
		return nil, m.err
	}
	return &CompletionResponse{Content: "test response"}, nil
}
func (m *mockAIProvider) Embed(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error) {
	return nil, nil
}
func (m *mockAIProvider) ClassifyIntent(ctx context.Context, req *IntentClassificationRequest) (*entity.IntentResult, error) {
	return nil, nil
}
func (m *mockAIProvider) AnalyzeSentiment(ctx context.Context, req *SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return nil, nil
}
func (m *mockAIProvider) IsAvailable() bool { return m.available }

// ============================================================================
// Helper to build the service under test
// ============================================================================

func newTestBotService(botRepo *MockBotRepository, channelRepo *testutil.MockChannelRepository, aiFactory *AIProviderFactory) *BotServiceImpl {
	if channelRepo == nil {
		channelRepo = testutil.NewMockChannelRepository()
	}
	contextRepo := newMockConversationContextRepository()
	return NewBotService(botRepo, channelRepo, contextRepo, NewConversationContextService(contextRepo, nil), aiFactory, nil)
}

// envCredentialFixture is the env credential given to test factories so tests
// unrelated to the credential policy are not blocked by the required policy.
const envCredentialFixture = "sk-env-fixture"

// withEnvCredential adds a fixture env credential for one provider.
func withEnvCredential(factory *AIProviderFactory, provider entity.AIProviderType) *AIProviderFactory {
	factory.SetEnvCredentials(map[entity.AIProviderType]string{provider: envCredentialFixture})
	return factory
}

// envCredFactory returns a factory with a fixture env credential for every
// provider that requires one.
func envCredFactory() *AIProviderFactory {
	factory := NewAIProviderFactory()
	factory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      envCredentialFixture,
		entity.AIProviderAnthropic:   envCredentialFixture,
		entity.AIProviderOpenRouter:  envCredentialFixture,
		entity.AIProviderOpenCodeGo:  envCredentialFixture,
		entity.AIProviderOpenCodeZen: envCredentialFixture,
	})
	return factory
}

// ============================================================================
// Tests: Create
// ============================================================================

func TestBotCreate_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := envCredFactory()
	factory.Register(&mockAIProvider{name: entity.AIProviderOpenAI, available: true})

	svc := newTestBotService(botRepo, nil, factory)

	input := &CreateBotInput{
		TenantID:     "tenant-1",
		Name:         "My Bot",
		Type:         entity.BotTypeAI,
		Provider:     entity.AIProviderOpenAI,
		Model:        "gpt-4",
		SystemPrompt: "You are helpful.",
		Temperature:  0.5,
		MaxTokens:    512,
	}

	bot, err := svc.Create(context.Background(), input)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if bot == nil {
		t.Fatal("expected bot, got nil")
	}
	if bot.Name != "My Bot" {
		t.Errorf("expected name 'My Bot', got %q", bot.Name)
	}
	if bot.TenantID != "tenant-1" {
		t.Errorf("expected tenant 'tenant-1', got %q", bot.TenantID)
	}
	if bot.Config.SystemPrompt != "You are helpful." {
		t.Errorf("expected system prompt 'You are helpful.', got %q", bot.Config.SystemPrompt)
	}
	if bot.Config.Temperature != 0.5 {
		t.Errorf("expected temperature 0.5, got %f", bot.Config.Temperature)
	}
	if bot.Config.MaxTokens != 512 {
		t.Errorf("expected max tokens 512, got %d", bot.Config.MaxTokens)
	}
	if bot.ID == "" {
		t.Error("expected bot ID to be set")
	}

	// Verify stored in repo
	if _, ok := botRepo.Bots[bot.ID]; !ok {
		t.Error("bot not stored in repository")
	}
}

func TestBotCreate_DefaultMaxTokens(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := envCredFactory()
	factory.Register(&mockAIProvider{name: entity.AIProviderOpenAI, available: true})

	svc := newTestBotService(botRepo, nil, factory)

	bot, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1",
		Name:     "Default Tokens Bot",
		Type:     entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI,
		Model:    "gpt-4",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if bot.Config.MaxTokens != 64000 {
		t.Errorf("expected default max tokens 64000, got %d", bot.Config.MaxTokens)
	}
}

func TestBotCreate_RequiredProviderWithoutCredentialBlocked(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory() // no credential: env, store and override all absent

	svc := newTestBotService(botRepo, nil, factory)

	input := &CreateBotInput{
		TenantID: "tenant-1",
		Name:     "My Bot",
		Type:     entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI,
		Model:    "gpt-4",
	}

	bot, err := svc.Create(context.Background(), input)
	if err == nil {
		t.Fatalf("expected error for required provider without credential, got bot %+v", bot)
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Code != apperrors.ErrCodeBadRequest {
		t.Fatalf("expected BAD_REQUEST, got %s", appErr.Code)
	}
	if appErr.Message != "AI provider openai requires an API token" {
		t.Fatalf("expected policy message, got %q", appErr.Message)
	}
	if len(botRepo.Bots) != 0 {
		t.Fatal("bot must not be persisted")
	}
}

// ============================================================================
// Tests: GetByID
// ============================================================================

func TestBotGetByID_Found(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "Test Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, nil, nil)

	result, err := svc.GetByID(context.Background(), "bot-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if result.ID != "bot-1" {
		t.Errorf("expected ID 'bot-1', got %q", result.ID)
	}
	if result.Name != "Test Bot" {
		t.Errorf("expected name 'Test Bot', got %q", result.Name)
	}
}

func TestBotGetByID_NotFound(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	_, err := svc.GetByID(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for not found, got nil")
	}
}

// ============================================================================
// Tests: List
// ============================================================================

func TestBotList_ReturnsBots(t *testing.T) {
	botRepo := NewMockBotRepository()

	bot1 := entity.NewBot("tenant-1", "Bot A", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot1.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot1

	bot2 := entity.NewBot("tenant-1", "Bot B", entity.BotTypeAI, entity.AIProviderAnthropic, "claude-3")
	bot2.ID = "bot-2"
	botRepo.Bots["bot-2"] = bot2

	bot3 := entity.NewBot("tenant-2", "Bot C", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot3.ID = "bot-3"
	botRepo.Bots["bot-3"] = bot3

	svc := newTestBotService(botRepo, nil, nil)

	bots, total, err := svc.List(context.Background(), "tenant-1", nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if total != 2 {
		t.Errorf("expected total 2, got %d", total)
	}
	if len(bots) != 2 {
		t.Errorf("expected 2 bots, got %d", len(bots))
	}
}

// ============================================================================
// Tests: Update
// ============================================================================

func TestBotUpdate_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "Old Name", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-3.5")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, nil, envCredFactory())

	newName := "New Name"
	newModel := "gpt-4"
	newPrompt := "Be concise."
	newTemp := 0.3
	newMaxTokens := 2048
	welcomeMsg := "Hello!"
	fallbackMsg := "Sorry, try again."

	updated, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{
		Name:            &newName,
		Model:           &newModel,
		SystemPrompt:    &newPrompt,
		Temperature:     &newTemp,
		MaxTokens:       &newMaxTokens,
		WelcomeMessage:  &welcomeMsg,
		FallbackMessage: &fallbackMsg,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Name != "New Name" {
		t.Errorf("expected name 'New Name', got %q", updated.Name)
	}
	if updated.Model != "gpt-4" {
		t.Errorf("expected model 'gpt-4', got %q", updated.Model)
	}
	if updated.Config.SystemPrompt != "Be concise." {
		t.Errorf("expected prompt 'Be concise.', got %q", updated.Config.SystemPrompt)
	}
	if updated.Config.Temperature != 0.3 {
		t.Errorf("expected temperature 0.3, got %f", updated.Config.Temperature)
	}
	if updated.Config.MaxTokens != 2048 {
		t.Errorf("expected max tokens 2048, got %d", updated.Config.MaxTokens)
	}
	if updated.Config.WelcomeMessage == nil || *updated.Config.WelcomeMessage != "Hello!" {
		t.Errorf("expected welcome message 'Hello!', got %v", updated.Config.WelcomeMessage)
	}
	if updated.Config.FallbackMessage != "Sorry, try again." {
		t.Errorf("expected fallback 'Sorry, try again.', got %q", updated.Config.FallbackMessage)
	}
}

func TestBotUpdate_NotFound(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	name := "X"
	_, err := svc.Update(context.Background(), "nonexistent", &UpdateBotInput{Name: &name})
	if err == nil {
		t.Fatal("expected error for not found, got nil")
	}
}

// ============================================================================
// Tests: Delete
// ============================================================================

func TestBotDelete_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, nil, nil)

	err := svc.Delete(context.Background(), "bot-1", "tenant-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if _, ok := botRepo.Bots["bot-1"]; ok {
		t.Error("bot should have been deleted from repository")
	}
}

// ============================================================================
// Tests: Activate / Deactivate
// ============================================================================

func TestBotActivate_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, nil, nil)

	err := svc.Activate(context.Background(), "bot-1", "tenant-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if botRepo.Bots["bot-1"].Status != entity.BotStatusActive {
		t.Errorf("expected status active, got %s", botRepo.Bots["bot-1"].Status)
	}
}

func TestBotDeactivate_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Status = entity.BotStatusActive
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, nil, nil)

	err := svc.Deactivate(context.Background(), "bot-1", "tenant-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if botRepo.Bots["bot-1"].Status != entity.BotStatusInactive {
		t.Errorf("expected status inactive, got %s", botRepo.Bots["bot-1"].Status)
	}
}

// ============================================================================
// Tests: AssignChannel
// ============================================================================

func TestBotAssignChannel_Success(t *testing.T) {
	botRepo := NewMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1"}
	channelRepo.Channels["ch-1"] = channel

	svc := newTestBotService(botRepo, channelRepo, nil)

	err := svc.AssignChannel(context.Background(), "bot-1", "tenant-1", "ch-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if botRepo.ChannelBotMap["ch-1"] != "bot-1" {
		t.Error("channel should be mapped to bot-1")
	}
}

func TestBotAssignChannel_BotNotFound(t *testing.T) {
	botRepo := NewMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()
	svc := newTestBotService(botRepo, channelRepo, nil)

	err := svc.AssignChannel(context.Background(), "nonexistent", "tenant-1", "ch-1")
	if err == nil {
		t.Fatal("expected error for bot not found, got nil")
	}
}

func TestBotAssignChannel_ChannelNotFound(t *testing.T) {
	botRepo := NewMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	svc := newTestBotService(botRepo, channelRepo, nil)

	err := svc.AssignChannel(context.Background(), "bot-1", "tenant-1", "nonexistent")
	if err == nil {
		t.Fatal("expected error for channel not found, got nil")
	}
}

func TestBotAssignChannel_DifferentTenant(t *testing.T) {
	botRepo := NewMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-2"} // different tenant
	channelRepo.Channels["ch-1"] = channel

	svc := newTestBotService(botRepo, channelRepo, nil)

	err := svc.AssignChannel(context.Background(), "bot-1", "tenant-1", "ch-1")
	if err == nil {
		t.Fatal("expected forbidden error for different tenant, got nil")
	}
}

func TestBotAssignChannel_ReassignsFromAnotherBot(t *testing.T) {
	botRepo := NewMockBotRepository()
	channelRepo := testutil.NewMockChannelRepository()

	oldBot := entity.NewBot("tenant-1", "Old Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	oldBot.ID = "bot-old"
	oldBot.Channels = []string{"ch-1"}
	botRepo.Bots["bot-old"] = oldBot
	botRepo.ChannelBotMap["ch-1"] = "bot-old"

	newBot := entity.NewBot("tenant-1", "New Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	newBot.ID = "bot-new"
	botRepo.Bots["bot-new"] = newBot

	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1"}
	channelRepo.Channels["ch-1"] = channel

	svc := newTestBotService(botRepo, channelRepo, nil)

	err := svc.AssignChannel(context.Background(), "bot-new", "tenant-1", "ch-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if botRepo.ChannelBotMap["ch-1"] != "bot-new" {
		t.Errorf("expected channel mapped to bot-new, got %s", botRepo.ChannelBotMap["ch-1"])
	}
	// Old bot should have the channel removed
	if oldBot.HasChannel("ch-1") {
		t.Error("old bot should no longer have channel ch-1")
	}
}

// ============================================================================
// Tests: UnassignChannel
// ============================================================================

func TestBotUnassignChannel_Success(t *testing.T) {
	botRepo := NewMockBotRepository()

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Channels = []string{"ch-1"}
	botRepo.Bots["bot-1"] = bot
	botRepo.ChannelBotMap["ch-1"] = "bot-1"

	svc := newTestBotService(botRepo, nil, nil)

	err := svc.UnassignChannel(context.Background(), "bot-1", "tenant-1", "ch-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if _, ok := botRepo.ChannelBotMap["ch-1"]; ok {
		t.Error("channel should have been removed from map")
	}
	if bot.HasChannel("ch-1") {
		t.Error("bot should no longer have channel ch-1")
	}
}

// ============================================================================
// Tests: ShouldBotHandle
// ============================================================================

func TestBotShouldBotHandle_ActiveBotWithChannel(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Status = entity.BotStatusActive
	bot.Channels = []string{"ch-1"}

	conv := &entity.Conversation{
		ID:        "conv-1",
		ChannelID: "ch-1",
	}

	should, err := svc.ShouldBotHandle(context.Background(), conv, bot)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !should {
		t.Error("expected true, bot is active and assigned to channel")
	}
}

func TestBotShouldBotHandle_InactiveBot(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Status = entity.BotStatusInactive
	bot.Channels = []string{"ch-1"}

	conv := &entity.Conversation{
		ID:        "conv-1",
		ChannelID: "ch-1",
	}

	should, err := svc.ShouldBotHandle(context.Background(), conv, bot)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if should {
		t.Error("expected false, bot is inactive")
	}
}

func TestBotShouldBotHandle_BotWithoutChannel(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Status = entity.BotStatusActive
	bot.Channels = []string{} // no channels

	conv := &entity.Conversation{
		ID:        "conv-1",
		ChannelID: "ch-1",
	}

	should, err := svc.ShouldBotHandle(context.Background(), conv, bot)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if should {
		t.Error("expected false, bot has no channel assigned")
	}
}

func TestBotShouldBotHandle_ConversationAssignedToHuman(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Status = entity.BotStatusActive
	bot.Channels = []string{"ch-1"}

	userID := "user-42"
	conv := &entity.Conversation{
		ID:             "conv-1",
		ChannelID:      "ch-1",
		AssignedUserID: &userID,
	}

	should, err := svc.ShouldBotHandle(context.Background(), conv, bot)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if should {
		t.Error("expected false, conversation is assigned to a human")
	}
}

// ============================================================================
// Tests: Tenant isolation (IDOR)
// ============================================================================

func TestBotGetByTenantAndID_CrossTenantIsNotFound(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-b", "Secret Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-b"
	botRepo.Bots["bot-b"] = bot

	svc := newTestBotService(botRepo, nil, nil)

	// Tenant A must not be able to read tenant B's bot.
	_, err := svc.GetByTenantAndID(context.Background(), "tenant-a", "bot-b")
	if err == nil {
		t.Fatal("expected not-found error for cross-tenant access, got nil")
	}
	if !apperrors.IsNotFound(err) {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestBotForTenantWrappers_DenyCrossTenantAccess(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-b", "Secret Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-b"
	botRepo.Bots["bot-b"] = bot

	svc := newTestBotService(botRepo, nil, envCredFactory())
	ctx := context.Background()

	// Update
	if _, err := svc.UpdateForTenant(ctx, "tenant-a", "bot-b", &UpdateBotInput{}); !apperrors.IsNotFound(err) {
		t.Errorf("UpdateForTenant: expected not-found, got %v", err)
	}
	// Delete
	if err := svc.DeleteForTenant(ctx, "tenant-a", "bot-b"); !apperrors.IsNotFound(err) {
		t.Errorf("DeleteForTenant: expected not-found, got %v", err)
	}
	// Activate
	if err := svc.ActivateForTenant(ctx, "tenant-a", "bot-b"); !apperrors.IsNotFound(err) {
		t.Errorf("ActivateForTenant: expected not-found, got %v", err)
	}
	// Deactivate
	if err := svc.DeactivateForTenant(ctx, "tenant-a", "bot-b"); !apperrors.IsNotFound(err) {
		t.Errorf("DeactivateForTenant: expected not-found, got %v", err)
	}
	// AssignChannel
	if err := svc.AssignChannelForTenant(ctx, "tenant-a", "bot-b", "ch-1"); !apperrors.IsNotFound(err) {
		t.Errorf("AssignChannelForTenant: expected not-found, got %v", err)
	}
	// UnassignChannel
	if err := svc.UnassignChannelForTenant(ctx, "tenant-a", "bot-b", "ch-1"); !apperrors.IsNotFound(err) {
		t.Errorf("UnassignChannelForTenant: expected not-found, got %v", err)
	}
	// UpdateConfig
	if err := svc.UpdateConfigForTenant(ctx, "tenant-a", "bot-b", entity.BotConfig{}, nil); !apperrors.IsNotFound(err) {
		t.Errorf("UpdateConfigForTenant: expected not-found, got %v", err)
	}
	// AddEscalationRule
	if err := svc.AddEscalationRuleForTenant(ctx, "tenant-a", "bot-b", entity.EscalationRule{}); !apperrors.IsNotFound(err) {
		t.Errorf("AddEscalationRuleForTenant: expected not-found, got %v", err)
	}
	// TestBot
	if _, err := svc.TestBotForTenant(ctx, "tenant-a", "bot-b", "hi"); !apperrors.IsNotFound(err) {
		t.Errorf("TestBotForTenant: expected not-found, got %v", err)
	}

	// Sanity: the owning tenant is still allowed (Update succeeds).
	if _, err := svc.UpdateForTenant(ctx, "tenant-b", "bot-b", &UpdateBotInput{}); err != nil {
		t.Errorf("owning tenant should be allowed, got %v", err)
	}
}

// ============================================================================
// Tests: Custom provider (OpenAI-compatible)
// ============================================================================

func TestBotService_Create_CustomValidationAndNormalization(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		input *CreateBotInput
	}{
		{
			name: "missing model",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider:      entity.AIProviderCustom,
				CustomBaseURL: "https://api.exemplo.com/v1",
			},
		},
		{
			name: "invalid base URL",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "ftp://invalid",
			},
		},
		{
			name: "base URL with query",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1?x=1",
			},
		},
		{
			name: "base URL with fragment",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1#frag",
			},
		},
		{
			name: "base URL with embedded credentials",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://user:pass@api.exemplo.com/v1",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			if _, err := svc.Create(ctx, tc.input); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}

	// Complete custom bot: URL normalized (trailing slash stripped) and token stored.
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	bot, err := svc.Create(ctx, &CreateBotInput{
		TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderCustom, Model: "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1/",
		CustomAPIKey:  "sk-created",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if bot.Config.CustomBaseURL != "https://api.exemplo.com/v1" {
		t.Fatalf("base URL not normalized: %q", bot.Config.CustomBaseURL)
	}
	if bot.Config.CustomAPIKey != "sk-created" {
		t.Fatalf("custom config not stored: %+v", bot.Config)
	}
}

func TestBotService_RejectsModelOverColumnLimit(t *testing.T) {
	ctx := context.Background()
	longModel := strings.Repeat("m", entity.MaxBotModelLength+1)

	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	if _, err := svc.Create(ctx, &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI, Model: longModel,
	}); !apperrors.IsValidation(err) {
		t.Fatalf("create: expected validation error, got %v", err)
	}
	if len(botRepo.Bots) != 0 {
		t.Fatal("create: bot must not be persisted")
	}

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Model: &longModel}); !apperrors.IsValidation(err) {
		t.Fatalf("update: expected validation error, got %v", err)
	}
	if botRepo.Bots["bot-1"].Model != "gpt-4" {
		t.Fatalf("update: model must not change, got %q", botRepo.Bots["bot-1"].Model)
	}

	cfg := botRepo.Bots["bot-1"].Config
	if err := svc.UpdateConfig(ctx, "bot-1", cfg, &longModel); !apperrors.IsValidation(err) {
		t.Fatalf("update config: expected validation error, got %v", err)
	}
	if botRepo.Bots["bot-1"].Model != "gpt-4" {
		t.Fatalf("update config: model must not change, got %q", botRepo.Bots["bot-1"].Model)
	}
}

func TestBotService_Update_ReplacingUnavailableCredentialClearsFlag(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKeyUnavailable = true
	botRepo.Bots["bot-1"] = bot

	newKey := "sk-replacement"
	updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &newKey})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Config.CustomAPIKey != newKey || updated.Config.CustomAPIKeyUnavailable {
		t.Fatalf("replacement key should clear unavailable flag: %+v", updated.Config)
	}
	if botRepo.Bots["bot-1"].Config.CustomAPIKey != newKey || botRepo.Bots["bot-1"].Config.CustomAPIKeyUnavailable {
		t.Fatalf("stored replacement key should clear unavailable flag: %+v", botRepo.Bots["bot-1"].Config)
	}
}

func TestBotService_Create_RejectsUnsupportedProvider(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []entity.AIProviderType{"", "garbage"} {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
			Provider: provider, Model: "gpt-4",
		})
		if !apperrors.IsValidation(err) {
			t.Fatalf("provider %q: expected validation error, got %v", provider, err)
		}
		if len(botRepo.Bots) != 0 {
			t.Fatalf("provider %q: bot must not be persisted", provider)
		}
	}
}

func TestBotService_Create_AcceptsDedicatedProviders(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []entity.AIProviderType{
		entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen,
	} {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
			Provider: provider, Model: "modelo-1",
		})
		if err != nil {
			t.Fatalf("provider %q: expected no error, got %v", provider, err)
		}
		if botRepo.Bots[bot.ID].Provider != provider {
			t.Fatalf("provider %q: not persisted with the right provider", provider)
		}
	}
}

func TestBotService_Update_UnsupportedProviderRejected(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	svc := newTestBotService(botRepo, nil, nil)

	for _, provider := range []entity.AIProviderType{"", "unknown"} {
		p := provider
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{Provider: &p}); !apperrors.IsValidation(err) {
			t.Fatalf("provider %q: expected validation error, got %v", provider, err)
		}
		if botRepo.Bots["bot-1"].Provider != entity.AIProviderOpenAI {
			t.Fatalf("provider %q must not persist", provider)
		}
	}
}

func TestBotService_Update_AcceptsDedicatedProviders(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	svc := newTestBotService(botRepo, nil, envCredFactory())

	for _, provider := range []entity.AIProviderType{
		entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen,
	} {
		p := provider
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{Provider: &p}); err != nil {
			t.Fatalf("provider %q: expected no error, got %v", provider, err)
		}
		if botRepo.Bots["bot-1"].Provider != provider {
			t.Fatalf("provider %q: not persisted with the right provider", provider)
		}
	}
}

func TestBotService_Update_CustomTokenBinding(t *testing.T) {
	ctx := context.Background()
	newCustomBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	t.Run("same destination empty token preserves", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		empty := ""
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &empty}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("empty token should preserve stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("same destination redacted preserves", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		redacted := entity.RedactedSecret
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &redacted}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("redacted token should preserve stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("new token replaces", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newKey := "sk-new-key"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &newKey}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-new-key" {
			t.Fatalf("new token should replace stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with blank token rejected", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1"
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL})
		if !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for changed destination without credential, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://api.exemplo.com/v1" {
			t.Fatal("rejected update must not change stored base URL")
		}
	})

	t.Run("destination change with new token succeeds", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1/"
		newKey := "sk-dest-key"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL, CustomAPIKey: &newKey}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://outro.exemplo.com/v1" {
			t.Fatalf("new URL not normalized: %q", botRepo.Bots["bot-1"].Config.CustomBaseURL)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-dest-key" {
			t.Fatalf("new token not stored: %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with tokenless clears token", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL, Tokenless: true}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://outro.exemplo.com/v1" {
			t.Fatalf("destination not updated: %q", botRepo.Bots["bot-1"].Config.CustomBaseURL)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "" {
			t.Fatalf("tokenless should clear stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("tokenless with new key rejected", func(t *testing.T) {
		_, svc := newCustomBot()
		newKey := "sk-both-key"
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &newKey, Tokenless: true})
		if !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for conflicting token/tokenless, got %v", err)
		}
	})
}

func TestBotService_Update_ProviderSwitchToCustomValidated(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	ctx := context.Background()

	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	custom := entity.AIProviderCustom
	if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &custom}); !apperrors.IsValidation(err) {
		t.Fatalf("expected validation error when switching to custom without custom config, got %v", err)
	}

	baseURL := "https://api.exemplo.com/v1/"
	updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{
		Provider:      &custom,
		CustomBaseURL: &baseURL,
		Tokenless:     true,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Provider != entity.AIProviderCustom {
		t.Fatalf("provider not switched: %q", updated.Provider)
	}
	if updated.Config.CustomBaseURL != "https://api.exemplo.com/v1" {
		t.Fatalf("base URL not normalized: %q", updated.Config.CustomBaseURL)
	}
}

func TestBotService_UpdateConfig_CustomValidationAndModel(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	ctx := context.Background()

	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	botRepo.Bots["bot-1"] = bot

	t.Run("model updates and empty token preserves", func(t *testing.T) {
		newModel := "modelo-2"
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, &newModel); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Model != "modelo-2" {
			t.Fatalf("model not updated, got %q", botRepo.Bots["bot-1"].Model)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("empty token should preserve stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("redacted token preserves", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = entity.RedactedSecret
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("redacted token should preserve stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with blank token rejected", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		cfg.CustomBaseURL = "https://outro.exemplo.com/v1"
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for changed destination, got %v", err)
		}
	})

	t.Run("clearing base URL rejected", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomBaseURL = ""
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for empty base URL, got %v", err)
		}
	})

	t.Run("tokenless clears stored token", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		cfg.ClearCustomAPIKey = true
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "" {
			t.Fatalf("tokenless should clear token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})
}

func TestBotService_RejectsBlankCustomAPIKey(t *testing.T) {
	ctx := context.Background()
	blankKeys := []string{" ", "\t", " \t "}

	for _, key := range blankKeys {
		t.Run(fmt.Sprintf("create %q", key), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			_, err := svc.Create(ctx, &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1",
				CustomAPIKey:  key,
			})
			if !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(botRepo.Bots) != 0 {
				t.Fatal("bot must not be persisted")
			}
		})
	}

	t.Run("update whitespace key rejected without replacing stored credential", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		botRepo.Bots["bot-1"] = bot

		for _, key := range blankKeys {
			k := key
			if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &k}); !apperrors.IsValidation(err) {
				t.Fatalf("key %q: expected validation error, got %v", key, err)
			}
			if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
				t.Fatalf("key %q: stored credential must be preserved", key)
			}
		}

		newURL := "https://outro.exemplo.com/v1"
		blank := " \t"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL, CustomAPIKey: &blank}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for destination change with blank key, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://api.exemplo.com/v1" ||
			botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatal("rejected update must not change stored config")
		}
	})

	t.Run("update unavailable credential cannot be cleared with whitespace key", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyUnavailable = true
		botRepo.Bots["bot-1"] = bot

		blank := " \t"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &blank}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if !botRepo.Bots["bot-1"].Config.CustomAPIKeyUnavailable {
			t.Fatal("unavailable credential flag must stay set")
		}
	})

	t.Run("update config whitespace key rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		botRepo.Bots["bot-1"] = bot

		for _, key := range blankKeys {
			cfg := botRepo.Bots["bot-1"].Config
			cfg.CustomAPIKey = key
			if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
				t.Fatalf("key %q: expected validation error, got %v", key, err)
			}
			if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
				t.Fatalf("key %q: stored credential must be preserved", key)
			}
		}

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = " \t"
		cfg.CustomBaseURL = "https://outro.exemplo.com/v1"
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for destination change with blank key, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://api.exemplo.com/v1" ||
			botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatal("rejected update config must not change stored config")
		}
	})
}

func TestBotService_RejectsShortCustomAPIKey(t *testing.T) {
	ctx := context.Background()
	shortKeys := []string{"sk-1", "1234", "abcdefg"} // below minCustomAPIKeyLength

	newCustomBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	for _, key := range shortKeys {
		t.Run(fmt.Sprintf("create %q", key), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			_, err := svc.Create(ctx, &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1",
				CustomAPIKey:  key,
			})
			if !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(botRepo.Bots) != 0 {
				t.Fatal("bot must not be persisted")
			}
		})

		t.Run(fmt.Sprintf("update %q", key), func(t *testing.T) {
			botRepo, svc := newCustomBot()
			k := key
			if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &k}); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
				t.Fatal("stored credential must be preserved")
			}
		})

		t.Run(fmt.Sprintf("update config %q", key), func(t *testing.T) {
			botRepo, svc := newCustomBot()
			cfg := botRepo.Bots["bot-1"].Config
			cfg.CustomAPIKey = key
			if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
				t.Fatal("stored credential must be preserved")
			}
		})
	}

	t.Run("minimum length accepted", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		key := "sk-12345" // exactly minCustomAPIKeyLength characters
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &key}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != key {
			t.Fatalf("token at the minimum length must be stored, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})
}

func TestBotService_RejectsBlankModel(t *testing.T) {
	ctx := context.Background()
	emptyModels := []string{"", "   "}

	for _, model := range emptyModels {
		t.Run(fmt.Sprintf("create %q", model), func(t *testing.T) {
			providers := []entity.AIProviderType{
				entity.AIProviderOpenAI, entity.AIProviderAnthropic,
				entity.AIProviderOllama, entity.AIProviderCustom,
			}
			for _, provider := range providers {
				botRepo := NewMockBotRepository()
				svc := newTestBotService(botRepo, nil, nil)
				input := &CreateBotInput{
					TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
					Provider: provider, Model: model,
				}
				if provider == entity.AIProviderCustom {
					input.CustomBaseURL = "https://api.exemplo.com/v1"
				}
				if _, err := svc.Create(ctx, input); !apperrors.IsValidation(err) {
					t.Fatalf("provider %s: expected validation error, got %v", provider, err)
				}
				if len(botRepo.Bots) != 0 {
					t.Fatalf("provider %s: bot must not be persisted", provider)
				}
			}
		})

		t.Run(fmt.Sprintf("update %q", model), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
			bot.ID = "bot-1"
			botRepo.Bots["bot-1"] = bot
			m := model
			if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Model: &m}); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if botRepo.Bots["bot-1"].Model != "gpt-4" {
				t.Fatalf("model must not change, got %q", botRepo.Bots["bot-1"].Model)
			}
		})

		t.Run(fmt.Sprintf("update config %q", model), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
			bot.ID = "bot-1"
			botRepo.Bots["bot-1"] = bot
			m := model
			if err := svc.UpdateConfig(ctx, "bot-1", bot.Config, &m); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if botRepo.Bots["bot-1"].Model != "gpt-4" {
				t.Fatalf("model must not change, got %q", botRepo.Bots["bot-1"].Model)
			}
		})
	}
}

func TestBotService_UnrelatedEditsAllowedWithLegacyBlankModel(t *testing.T) {
	ctx := context.Background()
	providers := []entity.AIProviderType{entity.AIProviderOpenAI, entity.AIProviderCustom}

	for _, provider := range providers {
		for _, model := range []string{"", "   "} {
			newLegacyBot := func() (*MockBotRepository, *BotServiceImpl) {
				botRepo := NewMockBotRepository()
				svc := newTestBotService(botRepo, nil, envCredFactory())
				bot := entity.NewBot("tenant-1", "Legacy Bot", entity.BotTypeAI, provider, model)
				bot.ID = "bot-1"
				if provider == entity.AIProviderCustom {
					bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
					bot.Config.CustomAPIKey = "sk-stored"
				}
				botRepo.Bots["bot-1"] = bot
				return botRepo, svc
			}

			t.Run(fmt.Sprintf("%s update model %q", provider, model), func(t *testing.T) {
				botRepo, svc := newLegacyBot()
				newName := "Renamed"
				if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Name: &newName}); err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if botRepo.Bots["bot-1"].Name != "Renamed" {
					t.Fatalf("name not updated, got %q", botRepo.Bots["bot-1"].Name)
				}
				if botRepo.Bots["bot-1"].Model != model {
					t.Fatalf("legacy model must be preserved, got %q", botRepo.Bots["bot-1"].Model)
				}
			})

			t.Run(fmt.Sprintf("%s update config model %q", provider, model), func(t *testing.T) {
				botRepo, svc := newLegacyBot()
				cfg := botRepo.Bots["bot-1"].Config
				cfg.CustomAPIKey = ""
				cfg.SystemPrompt = "novo prompt"
				if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if botRepo.Bots["bot-1"].Config.SystemPrompt != "novo prompt" {
					t.Fatalf("prompt not updated, got %q", botRepo.Bots["bot-1"].Config.SystemPrompt)
				}
				if botRepo.Bots["bot-1"].Model != model {
					t.Fatalf("legacy model must be preserved, got %q", botRepo.Bots["bot-1"].Model)
				}
			})
		}
	}
}

func TestBotService_Update_ConversionToCustomRejectsBlankModel(t *testing.T) {
	ctx := context.Background()
	for _, model := range []string{"", "   "} {
		t.Run(fmt.Sprintf("model %q", model), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			bot := entity.NewBot("tenant-1", "Legacy Bot", entity.BotTypeAI, entity.AIProviderOpenAI, model)
			bot.ID = "bot-1"
			botRepo.Bots["bot-1"] = bot

			custom := entity.AIProviderCustom
			baseURL := "https://api.exemplo.com/v1"
			if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{
				Provider:      &custom,
				CustomBaseURL: &baseURL,
				Tokenless:     true,
			}); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if botRepo.Bots["bot-1"].Provider != entity.AIProviderOpenAI {
				t.Fatal("rejected conversion must not change provider")
			}
		})
	}
}

// ============================================================================
// Tests: processAIMessage
// ============================================================================

func TestProcessAIMessage_PopulatesConversationID(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderOpenAI)
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	if err := svc.contextService.AddUserMessage(ctx, "conv-uuid-1", "hi", "msg-1"); err != nil {
		t.Fatalf("seed context: %v", err)
	}
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	_, err := svc.processAIMessage(ctx,
		&entity.Message{Content: "hi"},
		&entity.Conversation{ID: "conv-uuid-1"},
		bot, &entity.ConversationContext{})
	if err != nil {
		t.Fatalf("processAIMessage: %v", err)
	}
	if mock.lastReq == nil || mock.lastReq.ConversationID != "conv-uuid-1" {
		t.Fatalf("expected ConversationID conv-uuid-1, got %+v", mock.lastReq)
	}
}

// ============================================================================
// Tests: TestBot (sanitized diagnostic + dedicated provider cause)
// ============================================================================

// sanitizedDiagnosticError is a stand-in for the upstream errors that expose
// SanitizedUpstreamDiagnostic() string (see *upstreamerr.UpstreamError): TestBot
// duck-types that method to build the public message.
type sanitizedDiagnosticError struct{ diagnostic string }

func (e *sanitizedDiagnosticError) Error() string                       { return e.diagnostic }
func (e *sanitizedDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }

func TestBotService_TestBot_PropagatesSanitizedDiagnostic(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderOpenAI)
	factory.Register(&mockAIProvider{
		name:      entity.AIProviderOpenAI,
		available: true,
		err:       &sanitizedDiagnosticError{diagnostic: "API error (402): credits exhausted"},
	})
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	_, err := svc.TestBot(context.Background(), "bot-1", "hi")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if !strings.Contains(appErr.Message, "AI generation failed: API error (402): credits exhausted") {
		t.Fatalf("expected sanitized diagnostic in message, got %q", appErr.Message)
	}
}

func TestBotService_TestBot_GenericErrorUnchanged(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderOpenAI)
	factory.Register(&mockAIProvider{
		name:      entity.AIProviderOpenAI,
		available: true,
		err:       errors.New("raw internal details"),
	})
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	_, err := svc.TestBot(context.Background(), "bot-1", "hi")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Message != "AI generation failed" {
		t.Fatalf("expected generic message, got %q", appErr.Message)
	}
}

func TestBotService_TestBot_DedicatedProviderUnavailableMessage(t *testing.T) {
	tests := []struct {
		name        string
		registered  bool
		wantMessage string
	}{
		{
			name:        "not registered",
			wantMessage: "failed to get AI provider: AI provider not found: opencode-go",
		},
		{
			name:        "registered but unavailable",
			registered:  true,
			wantMessage: "failed to get AI provider: AI provider not available: opencode-go",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			botRepo := NewMockBotRepository()
			factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderOpenCodeGo)
			if tc.registered {
				factory.Register(&mockAIProvider{name: entity.AIProviderOpenCodeGo, available: false})
			}
			bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenCodeGo, "modelo-1")
			bot.ID = "bot-1"
			botRepo.Bots["bot-1"] = bot
			svc := newTestBotService(botRepo, nil, factory)

			_, err := svc.TestBot(context.Background(), "bot-1", "hi")
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var appErr *apperrors.AppError
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *apperrors.AppError, got %T", err)
			}
			if appErr.Message != tc.wantMessage {
				t.Fatalf("expected %q, got %q", tc.wantMessage, appErr.Message)
			}
		})
	}
}

func TestBotService_TestBot_LegacyProviderUnavailableMessageUnchanged(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderOpenAI) // credential present; no provider registered
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	_, err := svc.TestBot(context.Background(), "bot-1", "hi")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Message != "failed to get AI provider" {
		t.Fatalf("expected unchanged legacy message, got %q", appErr.Message)
	}
}

// ============================================================================
// Tests: credential policy and per-bot provider override
// ============================================================================

func TestBotService_Create_RequiredProviderWithoutCredential(t *testing.T) {
	botRepo := NewMockBotRepository()
	// No env credential, no store: the required policy must block the create.
	svc := newTestBotService(botRepo, nil, NewAIProviderFactory())

	_, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI, Model: "gpt-4",
	})
	if err == nil {
		t.Fatal("expected error for required provider without credential, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Code != apperrors.ErrCodeBadRequest {
		t.Fatalf("expected BAD_REQUEST, got %s", appErr.Code)
	}
	if appErr.Message != "AI provider openai requires an API token" {
		t.Fatalf("expected policy message, got %q", appErr.Message)
	}
	if len(botRepo.Bots) != 0 {
		t.Fatal("bot must not be persisted")
	}
}

func TestBotService_Create_StoreFailurePropagatesInternal(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	store := newFakeCredentialStore()
	store.failWith = errors.New("db down")
	factory.SetCredentialStore(store)
	svc := newTestBotService(botRepo, nil, factory)

	_, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI, Model: "gpt-4",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// A credential-store I/O failure is internal class: it must propagate
	// unwrapped, never surface as a 400 BAD_REQUEST.
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) {
		t.Fatalf("store failure must propagate unwrapped (internal class), got AppError %v", err)
	}
	if !strings.Contains(err.Error(), "failed to load credential for AI provider openai") {
		t.Fatalf("expected store failure cause, got %q", err.Error())
	}
	if len(botRepo.Bots) != 0 {
		t.Fatal("bot must not be persisted")
	}
}

func TestBotService_Create_OllamaWithoutCredentialOK(t *testing.T) {
	botRepo := NewMockBotRepository()
	// Optional policy: ollama is created without any credential.
	svc := newTestBotService(botRepo, nil, NewAIProviderFactory())

	bot, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderOllama, Model: "llama3.1:8b",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if botRepo.Bots[bot.ID] == nil {
		t.Fatal("bot not persisted")
	}
	if bot.Config.ProviderAPIKey != "" {
		t.Fatalf("expected no override, got %q", bot.Config.ProviderAPIKey)
	}
}

func TestBotService_Create_ProviderAPIKeyOnCustomRejected(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, NewAIProviderFactory())

	_, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderCustom, Model: "modelo-1",
		CustomBaseURL:  "https://api.exemplo.com/v1",
		ProviderAPIKey: "sk-provider-override",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Code != apperrors.ErrCodeBadRequest {
		t.Fatalf("expected BAD_REQUEST, got %s", appErr.Code)
	}
	if appErr.Message != "provider_api_key is not accepted for the custom provider; use custom_api_key" {
		t.Fatalf("expected custom rejection message, got %q", appErr.Message)
	}
	if len(botRepo.Bots) != 0 {
		t.Fatal("bot must not be persisted")
	}
}

func TestBotService_Create_WithProviderAPIKey(t *testing.T) {
	botRepo := NewMockBotRepository()
	// The override alone satisfies the required policy: no env, no store.
	svc := newTestBotService(botRepo, nil, NewAIProviderFactory())

	bot, err := svc.Create(context.Background(), &CreateBotInput{
		TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI, Model: "gpt-4",
		ProviderAPIKey: "sk-bot-override",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	// The repository receives the plaintext; encryption is the repo's job.
	stored := botRepo.Bots[bot.ID]
	if stored == nil {
		t.Fatal("bot not persisted")
	}
	if stored.Config.ProviderAPIKey != "sk-bot-override" {
		t.Fatalf("override not persisted in plaintext, got %q", stored.Config.ProviderAPIKey)
	}
}

func TestBotService_Create_ProviderAPIKeyTooShort(t *testing.T) {
	cases := []struct{ key, wantMessage string }{
		{"sk-1", "provider_api_key must be at least 8 characters"},
		{" \t", "provider_api_key must not be blank"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("key %q", tc.key), func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, NewAIProviderFactory())
			_, err := svc.Create(context.Background(), &CreateBotInput{
				TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderOpenAI, Model: "gpt-4",
				ProviderAPIKey: tc.key,
			})
			if !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			var appErr *apperrors.AppError
			errors.As(err, &appErr)
			if appErr.Message != tc.wantMessage {
				t.Fatalf("expected %q, got %q", tc.wantMessage, appErr.Message)
			}
			if len(botRepo.Bots) != 0 {
				t.Fatal("bot must not be persisted")
			}
		})
	}
}

func TestBotService_Update_ProviderSwitchClearsOverride(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, envCredFactory())
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKey = "sk-old-override"
	botRepo.Bots["bot-1"] = bot

	anthropic := entity.AIProviderAnthropic
	updated, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{Provider: &anthropic})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Provider != entity.AIProviderAnthropic {
		t.Fatalf("provider not switched: %q", updated.Provider)
	}
	// The old override is not inherited: the repo receives the clear flag.
	if botRepo.LastUpdate == nil || !botRepo.LastUpdate.Config.ClearProviderAPIKey {
		t.Fatalf("expected ClearProviderAPIKey delivered to the repo: %+v", botRepo.LastUpdate)
	}
	if botRepo.LastUpdate.Config.ProviderAPIKey != "" {
		t.Fatalf("override must be cleared in the delivered bot, got %q", botRepo.LastUpdate.Config.ProviderAPIKey)
	}
	if botRepo.Bots["bot-1"].Config.ProviderAPIKey != "" {
		t.Fatalf("stored override must be cleared, got %q", botRepo.Bots["bot-1"].Config.ProviderAPIKey)
	}
}

func TestBotService_Update_ProviderSwitchToRequiredBlockedWithoutFallback(t *testing.T) {
	botRepo := NewMockBotRepository()
	// Only anthropic has an env credential; the switch target does not.
	factory := withEnvCredential(NewAIProviderFactory(), entity.AIProviderAnthropic)
	svc := newTestBotService(botRepo, nil, factory)
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderAnthropic, "claude-3")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	openrouter := entity.AIProviderOpenRouter
	_, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{Provider: &openrouter})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Code != apperrors.ErrCodeBadRequest {
		t.Fatalf("expected BAD_REQUEST, got %s", appErr.Code)
	}
	if appErr.Message != "AI provider openrouter requires an API token" {
		t.Fatalf("expected policy message, got %q", appErr.Message)
	}
	if botRepo.Bots["bot-1"].Provider != entity.AIProviderAnthropic {
		t.Fatal("rejected switch must not change the provider")
	}
}

func TestBotService_Update_ProviderSwitchWithNewTokenOK(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, envCredFactory())
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKey = "sk-old-override"
	botRepo.Bots["bot-1"] = bot

	anthropic := entity.AIProviderAnthropic
	newToken := "sk-new-token"
	updated, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{
		Provider:       &anthropic,
		ProviderAPIKey: &newToken,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Config.ProviderAPIKey != newToken {
		t.Fatalf("new override not applied: %q", updated.Config.ProviderAPIKey)
	}
	if botRepo.LastUpdate == nil || botRepo.LastUpdate.Config.ClearProviderAPIKey {
		t.Fatalf("switch with a new token must not clear the override: %+v", botRepo.LastUpdate)
	}
	if botRepo.Bots["bot-1"].Config.ProviderAPIKey != newToken {
		t.Fatalf("new override not stored: %q", botRepo.Bots["bot-1"].Config.ProviderAPIKey)
	}
}

func TestBotService_Update_RedactedProviderAPIKeyPreserves(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, envCredFactory())
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKey = "sk-stored-override"
	botRepo.Bots["bot-1"] = bot

	redacted := entity.RedactedSecret
	name := "Renamed"
	if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{
		Name:           &name,
		ProviderAPIKey: &redacted,
	}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	// The repo receives the redacted marker, never the plaintext.
	if botRepo.LastUpdate == nil || botRepo.LastUpdate.Config.ProviderAPIKey != entity.RedactedSecret {
		t.Fatalf("expected redacted value delivered to the repo, got %+v", botRepo.LastUpdate)
	}
}

func TestBotService_Update_ClearProviderAPIKey(t *testing.T) {
	newBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.ProviderAPIKey = "sk-stored-override"
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	t.Run("flag clears the override", func(t *testing.T) {
		botRepo, svc := newBot()
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{ClearProviderAPIKey: true}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.LastUpdate == nil || !botRepo.LastUpdate.Config.ClearProviderAPIKey {
			t.Fatalf("expected clear flag delivered to the repo: %+v", botRepo.LastUpdate)
		}
		if botRepo.Bots["bot-1"].Config.ProviderAPIKey != "" {
			t.Fatalf("stored override must be cleared, got %q", botRepo.Bots["bot-1"].Config.ProviderAPIKey)
		}
	})

	t.Run("clear with new token rejected", func(t *testing.T) {
		botRepo, svc := newBot()
		newToken := "sk-new-token"
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{
			ProviderAPIKey:      &newToken,
			ClearProviderAPIKey: true,
		}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.ProviderAPIKey != "sk-stored-override" {
			t.Fatal("rejected update must not change the stored override")
		}
	})
}

func TestBotService_Update_ProviderAPIKeyOnCustomRejected(t *testing.T) {
	t.Run("update on custom rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, NewAIProviderFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		newKey := "sk-provider-key"
		_, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{ProviderAPIKey: &newKey})
		if !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		var appErr *apperrors.AppError
		errors.As(err, &appErr)
		if appErr == nil || !strings.Contains(appErr.Message, "provider_api_key is not accepted for the custom provider") {
			t.Fatalf("expected custom rejection message, got %v", err)
		}
	})

	t.Run("switch to custom with override rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot

		custom := entity.AIProviderCustom
		newKey := "sk-provider-key"
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{
			Provider:       &custom,
			ProviderAPIKey: &newKey,
		}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Provider != entity.AIProviderOpenAI {
			t.Fatal("rejected switch must not change the provider")
		}
	})
}

func TestBotService_Test_RequiredWithoutCredential400BeforeProvider(t *testing.T) {
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory() // no credential anywhere
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	_, err := svc.TestBot(context.Background(), "bot-1", "hi")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperrors.AppError, got %T", err)
	}
	if appErr.Code != apperrors.ErrCodeBadRequest {
		t.Fatalf("expected BAD_REQUEST, got %s", appErr.Code)
	}
	if appErr.Message != "AI provider openai requires an API token" {
		t.Fatalf("expected policy message, got %q", appErr.Message)
	}
	if mock.lastReq != nil {
		t.Fatal("provider must not be called without a credential")
	}
}

func TestBotService_Test_RequiredUnavailableOverrideBlocks(t *testing.T) {
	botRepo := NewMockBotRepository()
	// Env credential present: the policy pre-check passes and the blocking
	// comes from the unavailable override marker.
	factory := envCredFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenCodeGo, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenCodeGo, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.ProviderAPIKeyUnavailable = true
	botRepo.Bots["bot-1"] = bot

	_, err := svc.TestBot(context.Background(), "bot-1", "hi")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "credential is unavailable") {
		t.Fatalf("expected clear unavailable cause, got %q", err.Error())
	}
	if mock.lastReq != nil {
		t.Fatal("provider must not be called with an unavailable override")
	}
}

func TestBotService_UpdateConfig_ProviderAPIKey(t *testing.T) {
	newBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.ProviderAPIKey = "sk-stored-override"
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	t.Run("new token replaces", func(t *testing.T) {
		botRepo, svc := newBot()
		cfg := botRepo.Bots["bot-1"].Config
		cfg.ProviderAPIKey = "sk-new-override"
		if err := svc.UpdateConfig(context.Background(), "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.ProviderAPIKey != "sk-new-override" {
			t.Fatalf("new override not stored: %q", botRepo.Bots["bot-1"].Config.ProviderAPIKey)
		}
	})

	t.Run("redacted preserves", func(t *testing.T) {
		botRepo, svc := newBot()
		cfg := botRepo.Bots["bot-1"].Config
		cfg.ProviderAPIKey = entity.RedactedSecret
		if err := svc.UpdateConfig(context.Background(), "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.LastUpdate == nil || botRepo.LastUpdate.Config.ProviderAPIKey != entity.RedactedSecret {
			t.Fatalf("expected redacted value delivered to the repo: %+v", botRepo.LastUpdate)
		}
	})

	t.Run("clear removes the override", func(t *testing.T) {
		botRepo, svc := newBot()
		cfg := botRepo.Bots["bot-1"].Config
		cfg.ProviderAPIKey = "" // a clear request carries no new token
		cfg.ClearProviderAPIKey = true
		if err := svc.UpdateConfig(context.Background(), "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.LastUpdate == nil || !botRepo.LastUpdate.Config.ClearProviderAPIKey {
			t.Fatalf("expected clear flag delivered to the repo: %+v", botRepo.LastUpdate)
		}
		if botRepo.Bots["bot-1"].Config.ProviderAPIKey != "" {
			t.Fatalf("stored override must be cleared, got %q", botRepo.Bots["bot-1"].Config.ProviderAPIKey)
		}
	})

	t.Run("clear with new token rejected", func(t *testing.T) {
		_, svc := newBot()
		cfg := entity.BotConfig{ProviderAPIKey: "sk-new-override", ClearProviderAPIKey: true}
		if err := svc.UpdateConfig(context.Background(), "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
	})

	t.Run("required without credential blocked", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, NewAIProviderFactory()) // no env credential
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot

		cfg := bot.Config
		cfg.SystemPrompt = "novo prompt"
		if err := svc.UpdateConfig(context.Background(), "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.SystemPrompt == "novo prompt" {
			t.Fatal("rejected update must not change the stored config")
		}
	})
}
