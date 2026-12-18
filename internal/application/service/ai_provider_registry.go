package service

import (
	"github.com/msgfy/linktor/internal/domain/entity"
)

// CredentialPolicy describes how a provider requires credentials.
type CredentialPolicy string

const (
	// CredentialPolicyRequired means a credential must exist before use
	// (global env key or stored token; missing credential blocks the bot).
	CredentialPolicyRequired CredentialPolicy = "required"
	// CredentialPolicyOptional means a credential improves the provider but
	// is not mandatory (e.g. a local server or an endpoint with its own auth).
	CredentialPolicyOptional CredentialPolicy = "optional"
	// CredentialPolicyNone means the provider never needs a credential.
	// Unused today; reserved for future credential-free providers.
	CredentialPolicyNone CredentialPolicy = "none"
)

// ProviderMeta describes one AI provider in the static registry.
type ProviderMeta struct {
	Name             entity.AIProviderType
	Label            string // human-readable name for the UI
	CredentialPolicy CredentialPolicy
	GlobalCredential bool   // true when a global (env/deployment) credential applies
	EnvKey           string // environment variable holding the global credential; "" when none
	DefaultModel     string // built-in default of the adapter; env overrides are applied by the builders
}

// aiProviderRegistry is the fixed source of truth for AI providers: UI
// rendering, credential validation and blocking all derive from it, so a
// future provider enters here and inherits UI, validation and blocking
// without new UI code (spec decision 1). DefaultModel values mirror the
// built-in defaults of the adapters in internal/adapters/ai/*/provider.go;
// environment overrides are applied by the provider builders.
var aiProviderRegistry = []ProviderMeta{
	{Name: entity.AIProviderOpenAI, Label: "OpenAI", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENAI_API_KEY", DefaultModel: "gpt-4-turbo-preview"},
	{Name: entity.AIProviderAnthropic, Label: "Anthropic", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "ANTHROPIC_API_KEY", DefaultModel: "claude-3-5-sonnet-20241022"},
	{Name: entity.AIProviderOpenRouter, Label: "OpenRouter", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENROUTER_API_KEY", DefaultModel: "openai/gpt-4o-mini"},
	{Name: entity.AIProviderOpenCodeGo, Label: "Opencode Go", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENCODE_API_KEY", DefaultModel: "deepseek-v4.1-flash"},
	{Name: entity.AIProviderOpenCodeZen, Label: "Opencode Zen", CredentialPolicy: CredentialPolicyRequired, GlobalCredential: true, EnvKey: "OPENCODE_API_KEY", DefaultModel: "deepseek-v4.1-flash-free"},
	{Name: entity.AIProviderOllama, Label: "Ollama", CredentialPolicy: CredentialPolicyOptional, GlobalCredential: true, EnvKey: "", DefaultModel: "llama3.1:8b"},
	{Name: entity.AIProviderCustom, Label: "Custom", CredentialPolicy: CredentialPolicyOptional, GlobalCredential: false, EnvKey: "", DefaultModel: ""},
}

// AIProviderRegistry returns the static provider registry in a fixed order:
// openai, anthropic, openrouter, opencode-go, opencode-zen, ollama, custom.
func AIProviderRegistry() []ProviderMeta {
	out := make([]ProviderMeta, len(aiProviderRegistry))
	copy(out, aiProviderRegistry)
	return out
}

// LookupProviderMeta returns the metadata for the given provider, and false
// when the provider is not registered.
func LookupProviderMeta(name entity.AIProviderType) (ProviderMeta, bool) {
	for _, meta := range aiProviderRegistry {
		if meta.Name == name {
			return meta, true
		}
	}
	return ProviderMeta{}, false
}
