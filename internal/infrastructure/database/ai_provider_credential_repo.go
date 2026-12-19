package database

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
)

// AIProviderCredentialRepository implements service.GlobalCredentialStore with
// one encrypted credential row per AI provider (global, not tenant-scoped).
type AIProviderCredentialRepository struct {
	db  *PostgresDB
	enc *crypto.Encryptor
}

var _ service.GlobalCredentialStore = (*AIProviderCredentialRepository)(nil)

// NewAIProviderCredentialRepository creates a new global provider credential
// repository. A nil enc means a deployment without encryption: tokens are
// stored and read back as-is (BotRepository pattern).
func NewAIProviderCredentialRepository(db *PostgresDB, enc *crypto.Encryptor) *AIProviderCredentialRepository {
	return &AIProviderCredentialRepository{db: db, enc: enc}
}

// GetGlobalCredential returns the provider's deployment credential. A missing
// row yields the zero value without error. A stored ciphertext that cannot be
// decrypted is flagged Unavailable with an empty token and logged without the
// token; it is never silently treated as "no credential".
func (r *AIProviderCredentialRepository) GetGlobalCredential(ctx context.Context, provider entity.AIProviderType) (service.GlobalCredential, error) {
	var token, updatedBy string
	err := r.db.Pool.QueryRow(ctx,
		`SELECT token, updated_by FROM ai_provider_credentials WHERE provider = $1`,
		string(provider)).Scan(&token, &updatedBy)
	if err != nil {
		if err == pgx.ErrNoRows {
			return service.GlobalCredential{}, nil
		}
		return service.GlobalCredential{}, errors.Wrap(err, errors.ErrCodeInternal, "failed to get provider credential")
	}

	cred := service.GlobalCredential{
		Provider:  provider,
		HasStored: true,
		UpdatedBy: updatedBy,
	}
	if r.enc == nil {
		cred.Token = token
		return cred, nil
	}
	decrypted, err := r.enc.Decrypt(token)
	if err != nil {
		logger.Warn("ai provider credential for " + string(provider) + " could not be decrypted; marking credential unavailable")
		cred.Unavailable = true
		return cred, nil
	}
	cred.Token = decrypted
	return cred, nil
}

// SetGlobalCredential upserts the provider's credential. The token always goes
// through EncryptPlaintext when enc is set, so a caller-supplied value already
// starting with "enc:v1:" is not mistaken for stored ciphertext.
func (r *AIProviderCredentialRepository) SetGlobalCredential(ctx context.Context, provider entity.AIProviderType, token, updatedBy string) error {
	stored := token
	if r.enc != nil {
		encrypted, err := r.enc.EncryptPlaintext(token)
		if err != nil {
			return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt provider credential")
		}
		stored = encrypted
	}
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO ai_provider_credentials (provider, token, updated_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (provider) DO UPDATE SET
			token = EXCLUDED.token,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()`,
		string(provider), stored, updatedBy)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to save provider credential")
	}
	return nil
}

// DeleteGlobalCredential removes the provider's credential. Deleting a
// provider without a row is not an error (idempotent).
func (r *AIProviderCredentialRepository) DeleteGlobalCredential(ctx context.Context, provider entity.AIProviderType) error {
	if _, err := r.db.Pool.Exec(ctx,
		`DELETE FROM ai_provider_credentials WHERE provider = $1`, string(provider)); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete provider credential")
	}
	return nil
}
