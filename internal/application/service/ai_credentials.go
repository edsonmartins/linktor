package service

import (
	"context"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
)

// CredentialSource identifies the origin of the effective AI provider
// credential.
type CredentialSource string

const (
	// CredentialSourceUI means the credential comes from the deployment-level
	// credential stored through the admin UI.
	CredentialSourceUI CredentialSource = "ui"
	// CredentialSourceEnv means the credential comes from the environment
	// variable snapshot read once at boot.
	CredentialSourceEnv CredentialSource = "env"
	// CredentialSourceNone means no credential was resolved.
	CredentialSourceNone CredentialSource = "none"
)

// GlobalCredential is one provider's deployment-level credential row.
type GlobalCredential struct {
	Provider    entity.AIProviderType
	Token       string // decrypted plaintext; "" when absent or undecryptable
	Unavailable bool   // stored ciphertext could not be decrypted
	HasStored   bool   // an encrypted row exists in UI storage
	UpdatedBy   string
}

// GlobalCredentialStore persists deployment-level provider credentials.
type GlobalCredentialStore interface {
	GetGlobalCredential(ctx context.Context, provider entity.AIProviderType) (GlobalCredential, error)
	SetGlobalCredential(ctx context.Context, provider entity.AIProviderType, token, updatedBy string) error
	DeleteGlobalCredential(ctx context.Context, provider entity.AIProviderType) error
}

// ProviderEnvConfig is the non-secret env snapshot read once at boot.
type ProviderEnvConfig struct {
	OpenAIOrgID             string
	OpenAIDefaultModel      string
	AnthropicDefaultModel   string
	OllamaBaseURL           string
	OllamaDefaultModel      string
	OpenRouterDefaultModel  string
	OpenRouterSiteURL       string
	OpenRouterAppTitle      string
	OpenCodeGoDefaultModel  string
	OpenCodeZenDefaultModel string
	AllowLocalEndpoints     bool
}

// resolveEffectiveCredential implements the spec precedence (bot token > UI
// global > env). envKey is normalized with egress.NormalizeAPIKey; blank
// counts as absent. A stored-but-undecryptable credential yields
// unavailable=true and an empty token and is never silently treated as
// "no token" for required policies.
//
// shortcut: the bot-token branch reports CredentialSourceNone because the
// approved enum covers only deployment-level origins and no consumer reads
// source when a bot token wins (callers check token != ""); revisit if a
// consumer needs to distinguish the bot origin.
func resolveEffectiveCredential(meta ProviderMeta, botToken string, stored GlobalCredential, envKey string) (token string, source CredentialSource, unavailable bool) {
	if botToken != "" {
		return botToken, CredentialSourceNone, false
	}
	if stored.Unavailable {
		return "", CredentialSourceUI, true
	}
	if stored.HasStored && stored.Token != "" {
		return stored.Token, CredentialSourceUI, false
	}
	if key := egress.NormalizeAPIKey(envKey); key != "" {
		return key, CredentialSourceEnv, false
	}
	return "", CredentialSourceNone, false
}
