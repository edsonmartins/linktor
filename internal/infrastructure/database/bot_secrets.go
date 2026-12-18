package database

import (
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/msgfy/linktor/pkg/logger"
)

// prepareBotSecretsForCreate returns a copy of cfg with freshly encrypted
// CustomAPIKey and ProviderAPIKey. Caller plaintext is encrypted unconditionally
// (EncryptPlaintext) so a credential starting with "enc:v1:" is not mistaken for
// stored ciphertext. A nil enc returns cfg unchanged (no-encryption deployments).
// The input is never mutated: the caller keeps serving the in-memory bot with the
// real token, and API responses redact it in entity.Bot.MarshalJSON.
func prepareBotSecretsForCreate(enc *crypto.Encryptor, cfg entity.BotConfig) (entity.BotConfig, error) {
	out := cfg
	out.ClearCustomAPIKey = false
	if enc == nil {
		return out, nil
	}
	encryptField := func(value string) (string, error) {
		if value == "" {
			return "", nil
		}
		return enc.EncryptPlaintext(value)
	}
	var err error
	if out.CustomAPIKey, err = encryptField(out.CustomAPIKey); err != nil {
		return cfg, err
	}
	if out.ProviderAPIKey, err = encryptField(out.ProviderAPIKey); err != nil {
		return cfg, err
	}
	return out, nil
}

// prepareBotSecretsForUpdate returns the config to marshal plus the SQL write
// mode for custom_api_key:
//   - clear: remove the stored key (explicit tokenless configuration);
//   - preserve: leave the stored key untouched atomically in SQL (incoming key
//     absent, empty or redacted);
//   - otherwise: encrypt the freshly supplied plaintext and replace it.
//
// The input is not mutated.
func prepareBotSecretsForUpdate(enc *crypto.Encryptor, cfg entity.BotConfig) (out entity.BotConfig, preserve, clear bool, err error) {
	out = cfg
	out.ClearCustomAPIKey = false
	if cfg.ClearCustomAPIKey {
		out.CustomAPIKey = ""
		return out, false, true, nil
	}
	if cfg.CustomAPIKey == "" || cfg.CustomAPIKey == entity.RedactedSecret {
		out.CustomAPIKey = ""
		return out, true, false, nil
	}
	if enc != nil {
		encrypted, encErr := enc.EncryptPlaintext(cfg.CustomAPIKey)
		if encErr != nil {
			return cfg, false, false, encErr
		}
		out.CustomAPIKey = encrypted
	}
	return out, false, false, nil
}

// prepareProviderAPIKeyForUpdate returns the value to persist for
// provider_api_key plus the SQL write mode: clear (explicit removal),
// preserve (leave the stored ciphertext untouched; incoming empty or
// redacted) or replace (freshly encrypted plaintext). Unlike custom_api_key
// there is no destination guard: provider_api_key is not bound to a URL.
func prepareProviderAPIKeyForUpdate(enc *crypto.Encryptor, cfg entity.BotConfig) (saved string, preserve, clear bool, err error) {
	if cfg.ClearProviderAPIKey {
		return "", false, true, nil
	}
	if cfg.ProviderAPIKey == "" || cfg.ProviderAPIKey == entity.RedactedSecret {
		return "", true, false, nil
	}
	if enc == nil {
		return cfg.ProviderAPIKey, false, false, nil
	}
	saved, err = enc.EncryptPlaintext(cfg.ProviderAPIKey)
	if err != nil {
		return cfg.ProviderAPIKey, false, false, err
	}
	return saved, false, false, nil
}

// restoreBotSecrets decrypts persisted CustomAPIKey and ProviderAPIKey
// ciphertext in place after a row scan. Values without the enc prefix are
// legacy plaintext and pass through. A prefixed value that cannot be decrypted
// (wrong key/corrupt) is cleared, flagged as unavailable and logged instead of
// aborting a listing scan; the token must be re-entered by the admin and
// unauthenticated use is blocked until then.
func restoreBotSecrets(enc *crypto.Encryptor, cfg *entity.BotConfig) error {
	cfg.CustomAPIKeyUnavailable = false
	cfg.ProviderAPIKeyUnavailable = false
	if enc == nil {
		return nil
	}
	decryptField := func(field *string, unavailable *bool, name string) {
		if !crypto.IsEncrypted(*field) {
			return
		}
		decrypted, err := enc.Decrypt(*field)
		if err != nil {
			logger.Warn("bot " + name + " could not be decrypted; marking credential unavailable")
			*field = ""
			*unavailable = true
			return
		}
		*field = decrypted
	}
	decryptField(&cfg.CustomAPIKey, &cfg.CustomAPIKeyUnavailable, "custom_api_key")
	decryptField(&cfg.ProviderAPIKey, &cfg.ProviderAPIKeyUnavailable, "provider_api_key")
	return nil
}
