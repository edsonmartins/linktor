package service

import (
	"context"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAIProvider implements AIProvider for testing
type testAIProvider struct {
	name      entity.AIProviderType
	available bool
	models    []string
}

func (m *testAIProvider) Name() entity.AIProviderType { return m.name }
func (m *testAIProvider) Models() []string            { return m.models }
func (m *testAIProvider) DefaultModel() string {
	if len(m.models) > 0 {
		return m.models[0]
	}
	return "default"
}
func (m *testAIProvider) IsAvailable() bool { return m.available }
func (m *testAIProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	return &CompletionResponse{Content: "test response", Model: m.models[0]}, nil
}
func (m *testAIProvider) Embed(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error) {
	return &EmbeddingResponse{Embedding: []float64{0.1, 0.2}}, nil
}
func (m *testAIProvider) ClassifyIntent(ctx context.Context, req *IntentClassificationRequest) (*entity.IntentResult, error) {
	return &entity.IntentResult{}, nil
}
func (m *testAIProvider) AnalyzeSentiment(ctx context.Context, req *SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return &entity.SentimentResult{}, nil
}

// plainFakeProvider is the AIProvider returned by fake builders: always
// available, with controllable models, and WITHOUT ModelLister.
type plainFakeProvider struct {
	name         entity.AIProviderType
	models       []string
	defaultModel string
}

func (m *plainFakeProvider) Name() entity.AIProviderType { return m.name }
func (m *plainFakeProvider) Models() []string            { return m.models }
func (m *plainFakeProvider) DefaultModel() string        { return m.defaultModel }
func (m *plainFakeProvider) IsAvailable() bool           { return true }
func (m *plainFakeProvider) Complete(ctx context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	return &CompletionResponse{Content: "fake"}, nil
}
func (m *plainFakeProvider) Embed(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error) {
	return &EmbeddingResponse{}, nil
}
func (m *plainFakeProvider) ClassifyIntent(ctx context.Context, req *IntentClassificationRequest) (*entity.IntentResult, error) {
	return &entity.IntentResult{}, nil
}
func (m *plainFakeProvider) AnalyzeSentiment(ctx context.Context, req *SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return &entity.SentimentResult{}, nil
}

// listableFakeProvider adds ModelLister on top of plainFakeProvider.
type listableFakeProvider struct {
	plainFakeProvider
	listFn func(ctx context.Context) ([]string, error)
}

func (m *listableFakeProvider) ListModels(ctx context.Context) ([]string, error) {
	return m.listFn(ctx)
}

// fakeCredentialStore is an in-memory GlobalCredentialStore for factory tests.
type fakeCredentialStore struct {
	mu    sync.Mutex
	creds map[entity.AIProviderType]GlobalCredential
	// failWith, when set, makes GetGlobalCredential fail (store I/O fault).
	failWith error
}

func newFakeCredentialStore() *fakeCredentialStore {
	return &fakeCredentialStore{creds: make(map[entity.AIProviderType]GlobalCredential)}
}

func (s *fakeCredentialStore) GetGlobalCredential(_ context.Context, provider entity.AIProviderType) (GlobalCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failWith != nil {
		return GlobalCredential{}, s.failWith
	}
	return s.creds[provider], nil
}

func (s *fakeCredentialStore) SetGlobalCredential(_ context.Context, provider entity.AIProviderType, token, updatedBy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creds[provider] = GlobalCredential{Provider: provider, Token: token, HasStored: true, UpdatedBy: updatedBy}
	return nil
}

func (s *fakeCredentialStore) DeleteGlobalCredential(_ context.Context, provider entity.AIProviderType) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.creds, provider)
	return nil
}

// put injects a credential row directly (e.g. undecryptable stored rows).
func (s *fakeCredentialStore) put(cred GlobalCredential) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creds[cred.Provider] = cred
}

// fakeBuilderSpy counts builder invocations and records each build input.
type fakeBuilderSpy struct {
	mu     sync.Mutex
	calls  int
	inputs []ProviderBuildInput
	name   entity.AIProviderType
	build  func(in ProviderBuildInput) AIProvider
}

func newFakeBuilderSpy(name entity.AIProviderType) *fakeBuilderSpy {
	return &fakeBuilderSpy{name: name}
}

func (s *fakeBuilderSpy) Builder() ProviderBuilder {
	return func(in ProviderBuildInput) AIProvider {
		s.mu.Lock()
		s.calls++
		s.inputs = append(s.inputs, in)
		s.mu.Unlock()
		if s.build != nil {
			return s.build(in)
		}
		return &plainFakeProvider{name: s.name, models: []string{"spy-model"}, defaultModel: "spy-model"}
	}
}

func (s *fakeBuilderSpy) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *fakeBuilderSpy) lastInput() ProviderBuildInput {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inputs[len(s.inputs)-1]
}

func TestNewAIProviderFactory(t *testing.T) {
	factory := NewAIProviderFactory()
	assert.NotNil(t, factory)
	assert.Empty(t, factory.List())
}

func TestAIProviderFactory_Register(t *testing.T) {
	factory := NewAIProviderFactory()

	factory.Register(&testAIProvider{
		name:      entity.AIProviderOpenAI,
		available: true,
		models:    []string{"gpt-4"},
	})

	assert.Len(t, factory.List(), 1)
	assert.Contains(t, factory.List(), entity.AIProviderOpenAI)
}

func TestAIProviderFactory_Get(t *testing.T) {
	factory := NewAIProviderFactory()

	factory.Register(&testAIProvider{
		name:      entity.AIProviderOpenAI,
		available: true,
		models:    []string{"gpt-4"},
	})

	t.Run("existing provider", func(t *testing.T) {
		provider, err := factory.Get(entity.AIProviderOpenAI)
		require.NoError(t, err)
		assert.Equal(t, entity.AIProviderOpenAI, provider.Name())
	})

	t.Run("not found", func(t *testing.T) {
		_, err := factory.Get(entity.AIProviderAnthropic)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("not available", func(t *testing.T) {
		factory.Register(&testAIProvider{
			name:      entity.AIProviderOllama,
			available: false,
			models:    []string{"llama3"},
		})
		_, err := factory.Get(entity.AIProviderOllama)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not available")
	})
}

func TestAIProviderFactory_GetForBot(t *testing.T) {
	factory := NewAIProviderFactory()
	factory.Register(&testAIProvider{
		name:      entity.AIProviderOpenAI,
		available: true,
		models:    []string{"gpt-4"},
	})

	bot := &entity.Bot{Provider: entity.AIProviderOpenAI}
	provider, err := factory.GetForBot(context.Background(), bot)
	require.NoError(t, err)
	assert.Equal(t, entity.AIProviderOpenAI, provider.Name())
}

func TestAIProviderFactory_GetForBot_BlocksUnavailableCustomCredential(t *testing.T) {
	factory := NewAIProviderFactory()
	builderCalled := false
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider {
		builderCalled = true
		return &testAIProvider{name: entity.AIProviderCustom, available: true, models: []string{"modelo-1"}}
	})
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })

	bot := &entity.Bot{
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL:           "https://api.exemplo.com/v1",
			CustomAPIKeyUnavailable: true,
		},
	}
	provider, err := factory.GetForBot(context.Background(), bot)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unavailable")
	assert.Nil(t, provider)
	assert.False(t, builderCalled, "unavailable credential must block building the custom provider")
}

func TestAIProviderFactory_ListAvailable(t *testing.T) {
	factory := NewAIProviderFactory()

	factory.Register(&testAIProvider{name: entity.AIProviderOpenAI, available: true, models: []string{"gpt-4"}})
	factory.Register(&testAIProvider{name: entity.AIProviderAnthropic, available: true, models: []string{"claude-3"}})
	factory.Register(&testAIProvider{name: entity.AIProviderOllama, available: false, models: []string{"llama3"}})

	available := factory.ListAvailable()
	assert.Len(t, available, 2)
	assert.NotContains(t, available, entity.AIProviderOllama)
}

func TestAIProviderFactory_ResolveCredential_Precedence(t *testing.T) {
	newFactory := func() (*AIProviderFactory, *fakeCredentialStore) {
		store := newFakeCredentialStore()
		factory := NewAIProviderFactory()
		factory.SetCredentialStore(store)
		factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-env\t "})
		return factory, store
	}

	t.Run("bot token wins", func(t *testing.T) {
		factory, store := newFactory()
		store.put(GlobalCredential{Provider: entity.AIProviderOpenAI, Token: "sk-stored", HasStored: true})

		token, source, err := factory.ResolveCredential(context.Background(), entity.AIProviderOpenAI, "sk-bot")

		require.NoError(t, err)
		assert.Equal(t, "sk-bot", token)
		assert.Equal(t, CredentialSourceNone, source)
	})

	t.Run("stored UI credential beats env", func(t *testing.T) {
		factory, store := newFactory()
		store.put(GlobalCredential{Provider: entity.AIProviderOpenAI, Token: "sk-stored", HasStored: true})

		token, source, err := factory.ResolveCredential(context.Background(), entity.AIProviderOpenAI, "")

		require.NoError(t, err)
		assert.Equal(t, "sk-stored", token)
		assert.Equal(t, CredentialSourceUI, source)
	})

	t.Run("env fallback normalized on read", func(t *testing.T) {
		factory, _ := newFactory()

		token, source, err := factory.ResolveCredential(context.Background(), entity.AIProviderOpenAI, "")

		require.NoError(t, err)
		assert.Equal(t, "sk-env", token, "env value must be normalized (trailing whitespace trimmed)")
		assert.Equal(t, CredentialSourceEnv, source)
	})
}

func TestAIProviderFactory_ResolveCredential_RequiredWithoutCredential(t *testing.T) {
	factory := NewAIProviderFactory()

	_, _, err := factory.ResolveCredential(context.Background(), entity.AIProviderOpenAI, "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "AI provider openai requires an API token")
}

func TestAIProviderFactory_ResolveCredential_RequiredUnavailableGlobalBlocks(t *testing.T) {
	store := newFakeCredentialStore()
	store.put(GlobalCredential{Provider: entity.AIProviderOpenAI, Unavailable: true, HasStored: true})
	factory := NewAIProviderFactory()
	factory.SetCredentialStore(store)
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-env"})

	_, _, err := factory.ResolveCredential(context.Background(), entity.AIProviderOpenAI, "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unavailable")
	assert.Contains(t, err.Error(), "replace or remove")
}

func TestAIProviderFactory_ResolveCredential_OptionalWithoutCredentialOK(t *testing.T) {
	factory := NewAIProviderFactory()

	token, source, err := factory.ResolveCredential(context.Background(), entity.AIProviderOllama, "")

	require.NoError(t, err)
	assert.Equal(t, "", token)
	assert.Equal(t, CredentialSourceNone, source)
}

func TestAIProviderFactory_ResolveCredential_OptionalUnavailableNoError(t *testing.T) {
	store := newFakeCredentialStore()
	store.put(GlobalCredential{Provider: entity.AIProviderOllama, Unavailable: true, HasStored: true})
	factory := NewAIProviderFactory()
	factory.SetCredentialStore(store)

	token, source, err := factory.ResolveCredential(context.Background(), entity.AIProviderOllama, "")

	require.NoError(t, err, "optional providers must never block")
	assert.Equal(t, "", token)
	assert.Equal(t, CredentialSourceUI, source)
}

func TestAIProviderFactory_ResolveCredential_UnknownProvider(t *testing.T) {
	factory := NewAIProviderFactory()

	_, _, err := factory.ResolveCredential(context.Background(), entity.AIProviderType("mystery"), "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown AI provider: mystery")
}

func TestAIProviderFactory_Get_UsesBuilderAndCaches(t *testing.T) {
	ctx := context.Background()
	store := newFakeCredentialStore()
	factory := NewAIProviderFactory()
	factory.SetCredentialStore(store)
	factory.SetProviderEnvConfig(ProviderEnvConfig{OpenAIOrgID: "org-1"})
	spy := newFakeBuilderSpy(entity.AIProviderOpenAI)
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.Builder())
	require.NoError(t, store.SetGlobalCredential(ctx, entity.AIProviderOpenAI, "sk-first", "admin@test"))

	first, err := factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	second, err := factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	assert.Same(t, first, second, "same credential must reuse the cached instance")
	assert.Equal(t, 1, spy.callCount())
	assert.Equal(t, "sk-first", spy.lastInput().Credential)
	assert.Equal(t, "org-1", spy.lastInput().Env.OpenAIOrgID)

	require.NoError(t, store.SetGlobalCredential(ctx, entity.AIProviderOpenAI, "sk-second", "admin@test"))
	third, err := factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	assert.Equal(t, 2, spy.callCount(), "changed credential must rebuild")
	assert.NotSame(t, first, third)
	assert.Equal(t, "sk-second", spy.lastInput().Credential)

	factory.InvalidateProvider(entity.AIProviderOpenAI)
	_, err = factory.Get(entity.AIProviderOpenAI)
	require.NoError(t, err)
	assert.Equal(t, 3, spy.callCount(), "InvalidateProvider must force a rebuild")
}

func TestAIProviderFactory_Get_RequiredWithoutCredential(t *testing.T) {
	factory := NewAIProviderFactory()
	spy := newFakeBuilderSpy(entity.AIProviderOpenAI)
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.Builder())

	_, err := factory.Get(entity.AIProviderOpenAI)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires an API token")
	assert.Equal(t, 0, spy.callCount(), "policy must block before the builder runs")
}

func TestAIProviderFactory_GetForBot_UsesBotOverride(t *testing.T) {
	factory := NewAIProviderFactory()
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-env"})
	spy := newFakeBuilderSpy(entity.AIProviderOpenAI)
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.Builder())

	bot := &entity.Bot{
		Provider: entity.AIProviderOpenAI,
		Config:   entity.BotConfig{ProviderAPIKey: "sk-bot-override"},
	}
	provider, err := factory.GetForBot(context.Background(), bot)

	require.NoError(t, err)
	assert.NotNil(t, provider)
	require.Equal(t, 1, spy.callCount())
	assert.Equal(t, "sk-bot-override", spy.lastInput().Credential, "bot override must beat the env credential")
}

func TestAIProviderFactory_GetForBot_OverrideUnavailable(t *testing.T) {
	factory := NewAIProviderFactory()
	spy := newFakeBuilderSpy(entity.AIProviderOpenAI)
	factory.RegisterBuilder(entity.AIProviderOpenAI, spy.Builder())

	bot := &entity.Bot{
		Provider: entity.AIProviderOpenAI,
		Config:   entity.BotConfig{ProviderAPIKeyUnavailable: true},
	}
	provider, err := factory.GetForBot(context.Background(), bot)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unavailable")
	assert.Contains(t, err.Error(), "re-enter")
	assert.Nil(t, provider)
	assert.Equal(t, 0, spy.callCount(), "unavailable override must block before any lookup")
}

func TestAIProviderFactory_GetForBot_CustomUnchanged(t *testing.T) {
	factory := NewAIProviderFactory()

	t.Run("builder not configured", func(t *testing.T) {
		SetCustomProviderBuilder(nil)
		bot := &entity.Bot{Provider: entity.AIProviderCustom, Config: entity.BotConfig{CustomBaseURL: "https://api.example.com/v1"}}
		provider, err := factory.GetForBot(context.Background(), bot)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "builder not configured")
		assert.Nil(t, provider)
	})

	t.Run("missing base URL", func(t *testing.T) {
		SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return &testAIProvider{name: entity.AIProviderCustom, available: true} })
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
		bot := &entity.Bot{Provider: entity.AIProviderCustom}
		provider, err := factory.GetForBot(context.Background(), bot)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires a base URL")
		assert.Nil(t, provider)
	})

	t.Run("custom bot reaches its builder", func(t *testing.T) {
		built := &testAIProvider{name: entity.AIProviderCustom, available: true, models: []string{"custom-model"}}
		var received *entity.Bot
		SetCustomProviderBuilder(func(bot *entity.Bot) AIProvider {
			received = bot
			return built
		})
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
		bot := &entity.Bot{Provider: entity.AIProviderCustom, Config: entity.BotConfig{CustomBaseURL: "https://api.example.com/v1"}}
		provider, err := factory.GetForBot(context.Background(), bot)
		require.NoError(t, err)
		assert.Same(t, built, provider)
		assert.Same(t, bot, received)
	})
}

func TestAIProviderFactory_ListProviders_AllSeven(t *testing.T) {
	factory := NewAIProviderFactory()
	factory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:     "sk-env-openai",
		entity.AIProviderOpenRouter: "sk-env-openrouter",
	})
	factory.Register(&testAIProvider{name: entity.AIProviderOpenAI, available: true, models: []string{"gpt-4", "gpt-3.5"}})
	factory.Register(&testAIProvider{name: entity.AIProviderOllama, available: false, models: []string{"llama3"}})
	openRouterSpy := newFakeBuilderSpy(entity.AIProviderOpenRouter)
	factory.RegisterBuilder(entity.AIProviderOpenRouter, openRouterSpy.Builder())

	infos := factory.ListProviders()
	require.Len(t, infos, 7)

	registry := AIProviderRegistry()
	byName := make(map[entity.AIProviderType]ProviderInfo, len(infos))
	for i, info := range infos {
		assert.Equal(t, registry[i].Name, info.Name, "registry order")
		assert.Equal(t, registry[i].Label, info.Label)
		assert.Equal(t, registry[i].CredentialPolicy, info.CredentialPolicy)
		assert.Equal(t, registry[i].GlobalCredential, info.GlobalCredential)
		byName[info.Name] = info
	}

	t.Run("registered instances carry availability data", func(t *testing.T) {
		openai := byName[entity.AIProviderOpenAI]
		assert.True(t, openai.Available)
		assert.Equal(t, []string{"gpt-4", "gpt-3.5"}, openai.Models)
		assert.Equal(t, "gpt-4", openai.DefaultModel)
		assert.True(t, openai.Configured)
		assert.Equal(t, CredentialSourceEnv, openai.Source)
		assert.False(t, openai.HasStoredToken)

		ollama := byName[entity.AIProviderOllama]
		assert.False(t, ollama.Available)
		assert.Equal(t, []string{"llama3"}, ollama.Models)
	})

	t.Run("builder path builds on demand", func(t *testing.T) {
		openrouter := byName[entity.AIProviderOpenRouter]
		assert.True(t, openrouter.Available)
		assert.Equal(t, []string{"spy-model"}, openrouter.Models)
		assert.Equal(t, "spy-model", openrouter.DefaultModel)
		assert.True(t, openrouter.Configured)
		assert.Equal(t, 1, openRouterSpy.callCount())
	})

	t.Run("required without credential is unavailable", func(t *testing.T) {
		anthropic := byName[entity.AIProviderAnthropic]
		assert.False(t, anthropic.Available)
		assert.Nil(t, anthropic.Models)
		assert.False(t, anthropic.Configured)
		assert.Equal(t, CredentialSourceNone, anthropic.Source)
		assert.Equal(t, "claude-3-5-sonnet-20241022", anthropic.DefaultModel, "registry default when no instance exists")
	})

	t.Run("custom is zeroed", func(t *testing.T) {
		custom := byName[entity.AIProviderCustom]
		assert.False(t, custom.Available)
		assert.False(t, custom.Configured)
		assert.Equal(t, CredentialSourceNone, custom.Source)
		assert.Nil(t, custom.Models)
		assert.Empty(t, custom.DefaultModel)
	})
}

func TestAIProviderFactory_ListModelsForValidation(t *testing.T) {
	t.Run("builder receives the given credential", func(t *testing.T) {
		factory := NewAIProviderFactory()
		spy := newFakeBuilderSpy(entity.AIProviderOpenAI)
		spy.build = func(in ProviderBuildInput) AIProvider {
			return &listableFakeProvider{
				plainFakeProvider: plainFakeProvider{name: entity.AIProviderOpenAI, models: []string{"gpt-4o"}},
				listFn:            func(context.Context) ([]string, error) { return []string{"gpt-4o"}, nil },
			}
		}
		factory.RegisterBuilder(entity.AIProviderOpenAI, spy.Builder())

		models, err := factory.ListModelsForValidation(context.Background(), entity.AIProviderOpenAI, "sk-typed")
		require.NoError(t, err)
		assert.Equal(t, []string{"gpt-4o"}, models)
		require.Equal(t, 1, spy.callCount())
		assert.Equal(t, "sk-typed", spy.lastInput().Credential)

		_, err = factory.ListModelsForValidation(context.Background(), entity.AIProviderOpenAI, "sk-typed")
		require.NoError(t, err)
		assert.Equal(t, 2, spy.callCount(), "validation must never reuse a cached instance")
	})

	t.Run("provider without builder", func(t *testing.T) {
		factory := NewAIProviderFactory()
		_, err := factory.ListModelsForValidation(context.Background(), entity.AIProviderAnthropic, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("provider without ModelLister", func(t *testing.T) {
		factory := NewAIProviderFactory()
		factory.RegisterBuilder(entity.AIProviderOpenAI, newFakeBuilderSpy(entity.AIProviderOpenAI).Builder())
		_, err := factory.ListModelsForValidation(context.Background(), entity.AIProviderOpenAI, "sk-x")
		require.Error(t, err)
	})

	t.Run("custom uses its own discovery endpoint", func(t *testing.T) {
		factory := NewAIProviderFactory()
		_, err := factory.ListModelsForValidation(context.Background(), entity.AIProviderCustom, "sk-x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "custom provider uses its own discovery endpoint")
	})
}

func TestBuildPromptFromContext(t *testing.T) {
	t.Run("with system prompt and context", func(t *testing.T) {
		convCtx := &entity.ConversationContext{
			ContextWindow: []entity.ContextMessage{
				{Role: "user", Content: "Hello"},
				{Role: "assistant", Content: "Hi there!"},
			},
		}

		messages := BuildPromptFromContext("You are helpful.", convCtx, "How are you?")
		require.Len(t, messages, 4)
		assert.Equal(t, "system", messages[0].Role)
		assert.Equal(t, "You are helpful.", messages[0].Content)
		assert.Equal(t, "user", messages[1].Role)
		assert.Equal(t, "Hello", messages[1].Content)
		assert.Equal(t, "assistant", messages[2].Role)
		assert.Equal(t, "user", messages[3].Role)
		assert.Equal(t, "How are you?", messages[3].Content)
	})

	t.Run("without system prompt", func(t *testing.T) {
		convCtx := &entity.ConversationContext{
			ContextWindow: []entity.ContextMessage{},
		}

		messages := BuildPromptFromContext("", convCtx, "Hi")
		require.Len(t, messages, 1)
		assert.Equal(t, "user", messages[0].Role)
		assert.Equal(t, "Hi", messages[0].Content)
	})
}

func TestCalculateConfidence(t *testing.T) {
	t.Run("stop finish reason with intent", func(t *testing.T) {
		resp := &CompletionResponse{FinishReason: "stop"}
		intent := &entity.Intent{Confidence: 0.9}
		conf := CalculateConfidence(resp, intent)
		assert.InDelta(t, 0.9, conf, 0.01)
	})

	t.Run("length finish reason", func(t *testing.T) {
		resp := &CompletionResponse{FinishReason: "length"}
		intent := &entity.Intent{Confidence: 0.9}
		conf := CalculateConfidence(resp, intent)
		assert.InDelta(t, 0.72, conf, 0.01) // 0.9 * 0.8
	})

	t.Run("content_filter finish reason", func(t *testing.T) {
		resp := &CompletionResponse{FinishReason: "content_filter"}
		intent := &entity.Intent{Confidence: 0.9}
		conf := CalculateConfidence(resp, intent)
		assert.InDelta(t, 0.45, conf, 0.01) // 0.9 * 0.5
	})

	t.Run("no intent uses default", func(t *testing.T) {
		resp := &CompletionResponse{FinishReason: "stop"}
		conf := CalculateConfidence(resp, nil)
		assert.InDelta(t, 0.7, conf, 0.01)
	})
}
