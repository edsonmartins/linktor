-- +goose Up
-- Global deployment credentials for AI providers (one row per provider).
-- token is always stored encrypted with pkg/crypto.Encryptor (enc:v1:...).
CREATE TABLE IF NOT EXISTS ai_provider_credentials (
    provider    VARCHAR(50) PRIMARY KEY,
    token       TEXT NOT NULL,
    updated_by  VARCHAR(255) NOT NULL DEFAULT '',
    created_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS ai_provider_credentials;
