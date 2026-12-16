package database

import (
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/msgfy/linktor/pkg/logger"
)

// prepareBotSecretsForCreate returns a copy of cfg with a freshly encrypted
// CustomAPIKey. Caller plaintext is encrypted unconditionally (EncryptPlaintext)
// so a credential starting with "enc:v1:" is not mistaken for stored
// ciphertext. A nil enc returns cfg unchanged (no-encryption deployments). The
// input is never mutated: the caller keeps serving the in-memory bot with the
// real token, and API responses redact it in entity.Bot.MarshalJSON.
func prepareBotSecretsForCreate(enc *crypto.Encryptor, cfg entity.BotConfig) (entity.BotConfig, error) {
	out := cfg
	out.ClearCustomAPIKey = false
	if enc == nil || out.CustomAPIKey == "" {
		return out, nil
	}
	encrypted, err := enc.EncryptPlaintext(out.CustomAPIKey)
	if err != nil {
		return cfg, err
	}
	out.CustomAPIKey = encrypted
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

// restoreBotSecrets decrypts persisted CustomAPIKey ciphertext in place after a
// row scan. Values without the enc prefix are legacy plaintext and pass
// through. A prefixed value that cannot be decrypted (wrong key/corrupt) is
// cleared, flagged as unavailable and logged instead of aborting a listing
// scan; the token must be re-entered by the admin and unauthenticated use is
// blocked until then.
func restoreBotSecrets(enc *crypto.Encryptor, cfg *entity.BotConfig) error {
	cfg.CustomAPIKeyUnavailable = false
	if enc == nil || cfg.CustomAPIKey == "" {
		return nil
	}
	if !crypto.IsEncrypted(cfg.CustomAPIKey) {
		return nil
	}
	decrypted, err := enc.Decrypt(cfg.CustomAPIKey)
	if err != nil {
		logger.Warn("bot custom_api_key could not be decrypted; marking credential unavailable")
		cfg.CustomAPIKey = ""
		cfg.CustomAPIKeyUnavailable = true
		return nil
	}
	cfg.CustomAPIKey = decrypted
	return nil
}
