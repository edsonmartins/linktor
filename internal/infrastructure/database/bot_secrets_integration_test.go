//go:build integration

package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/crypto"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotSecretsIntegrationEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewEncryptor("integration-test-encryption-key-01")
	require.NoError(t, err)
	return enc
}

func newCustomBotForIntegration(tenantID, token string) *entity.Bot {
	bot := entity.NewBot(tenantID, "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = uuid.New().String()
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = token
	return bot
}

func TestBotRepository_CustomAPIKeyEncryptedAtRestAndReadBack(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-plain-secret")
	require.NoError(t, repo.Create(ctx, bot))

	// Raw JSONB column must hold ciphertext, never plaintext.
	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotContains(t, stored, "sk-plain-secret")

	// Read-back decrypts both on FindByID and FindByTenant.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-plain-secret", got.Config.CustomAPIKey)

	listed, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, listed, 1)
	assert.Equal(t, "sk-plain-secret", listed[0].Config.CustomAPIKey)
}

func TestBotRepository_CustomAPIKeyWithEncPrefixPlaintextRoundTrips(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	plaintext := "enc:v1:caller-supplied-plaintext"
	bot := newCustomBotForIntegration(tenantID, plaintext)
	require.NoError(t, repo.Create(ctx, bot))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotEqual(t, plaintext, stored)

	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got.Config.CustomAPIKey)
}

func TestBotRepository_UpdatePreservesRotatedTokenAtomically(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-old")
	require.NoError(t, repo.Create(ctx, bot))

	// Stale editor loads the bot before the rotation commits.
	stale, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-old", stale.Config.CustomAPIKey)

	rotatedCipher, err := enc.EncryptPlaintext("sk-rotated")
	require.NoError(t, err)

	// Rotação segura o lock da linha numa transação não commitada enquanto o
	// update concorrente tenta gravar: a preservação só é atômica se o UPDATE
	// reavaliar a linha após o lock ser liberado.
	conn, err := db.Pool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	// Rollback em contexto de limpeza separado, com prazo próprio: nunca
	// depende do contexto do teste nem segura o db.Close.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanupCtx)
	}()
	var rotationPID int
	require.NoError(t, tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&rotationPID))
	_, err = tx.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb($1::text), true) WHERE id = $2`,
		rotatedCipher, bot.ID)
	require.NoError(t, err)

	// O update concorrente usa um pool dedicado com application_name único:
	// a sessão fica identificável em pg_stat_activity sem casar texto de query
	// (o texto da consulta de observação casaria com ela própria).
	const updateAppName = "task33-atomic-update"
	updateCfg, err := pgxpool.ParseConfig(db.dsn)
	require.NoError(t, err)
	updateCfg.AfterConnect = func(ictx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ictx, `SET application_name = '`+updateAppName+`'`)
		return err
	}
	updatePool, err := pgxpool.NewWithConfig(ctx, updateCfg)
	require.NoError(t, err)
	defer updatePool.Close()
	repoUpdate := NewBotRepository(&PostgresDB{Pool: updatePool}, enc)

	// Blank edit (PUT /config): incoming key empty must preserve the ciphertext
	// present in the row at write time, not the stale value read earlier.
	// O update tem deadline próprio: o cancelamento derruba a query bloqueada
	// no servidor antes do db.Close, sem deadlock na limpeza.
	updateCtx, cancelUpdate := context.WithTimeout(ctx, 30*time.Second)
	defer cancelUpdate()
	updateErr := make(chan error, 1)
	go func() {
		stale.Name = "renamed"
		stale.Config.CustomAPIKey = ""
		updateErr <- repoUpdate.Update(updateCtx, stale)
	}()

	// Exige, em consulta única (EXISTS), que a sessão do update — identificada
	// pelo application_name — esteja bloqueada especificamente pela transação
	// de rotação (pg_blocking_pids) antes de commitar. Cada consulta de
	// observação tem deadline próprio para não ultrapassar o prazo do teste.
	blocked := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		obsCtx, obsCancel := context.WithTimeout(ctx, 2*time.Second)
		var isBlocked bool
		if err := db.Pool.QueryRow(obsCtx,
			`SELECT EXISTS (
				   SELECT 1 FROM pg_stat_activity
				    WHERE application_name = $1
				      AND datname = current_database()
				      AND $2::int = ANY(pg_blocking_pids(pid))
				)`, updateAppName, rotationPID).Scan(&isBlocked); err == nil && isBlocked {
			blocked = true
		}
		obsCancel()
		if blocked {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !blocked {
		// Diagnóstico: capturar estado de locks/atividade antes de cancelar o update.
		var diag strings.Builder
		diagCtx, diagCancel := context.WithTimeout(ctx, 5*time.Second)
		if rows, rerr := db.Pool.Query(diagCtx,
			`SELECT locktype, COALESCE(relation::regclass::text, '-'), mode, granted FROM pg_locks WHERE NOT granted`); rerr == nil {
			for rows.Next() {
				var lt, rel, mode string
				var granted bool
				_ = rows.Scan(&lt, &rel, &mode, &granted)
				fmt.Fprintf(&diag, "lock[%s rel=%s mode=%s granted=%v] ", lt, rel, mode, granted)
			}
			rows.Close()
		}
		if rows, rerr := db.Pool.Query(diagCtx,
			`SELECT state, COALESCE(wait_event_type, '-'), COALESCE(wait_event, '-'), left(query, 70) FROM pg_stat_activity WHERE datname = current_database()`); rerr == nil {
			for rows.Next() {
				var st, wet, we, q string
				_ = rows.Scan(&st, &wet, &we, &q)
				fmt.Fprintf(&diag, "| act[state=%s wait=%s/%s q=%q] ", st, wet, we, q)
			}
			rows.Close()
		}
		diagCancel()
		// Cancela o update e aguarda a limpeza para o db.Close não travar.
		cancelUpdate()
		select {
		case err := <-updateErr:
			t.Fatalf("repo.Update não bloqueou no lock da transação de rotação (update terminou antes do commit: %v); diag: %s", err, diag.String())
		default:
			select {
			case <-updateErr:
			case <-time.After(5 * time.Second):
			}
			t.Fatalf("repo.Update não ficou bloqueado pela transação de rotação; diag: %s", diag.String())
		}
	}

	commitCtx, cancelCommit := context.WithTimeout(ctx, 10*time.Second)
	defer cancelCommit()
	require.NoError(t, tx.Commit(commitCtx))
	select {
	case err := <-updateErr:
		require.NoError(t, err)
	case <-time.After(35 * time.Second):
		t.Fatal("repo.Update não terminou após o commit da rotação")
	}

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.Equal(t, rotatedCipher, stored)
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, "sk-rotated", got.Config.CustomAPIKey)

	// Redacted edit also preserves; a non-secret field change persists with it.
	got.Config.CustomAPIKey = entity.RedactedSecret
	got.Config.SystemPrompt = "prompt apos token redigido"
	require.NoError(t, repo.Update(ctx, got))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "prompt apos token redigido", got2.Config.SystemPrompt)
	assert.Equal(t, "sk-rotated", got2.Config.CustomAPIKey)

	// Explicit tokenless removes the key.
	got2.Config.CustomAPIKey = ""
	got2.Config.ClearCustomAPIKey = true
	require.NoError(t, repo.Update(ctx, got2))
	var hasKey bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&hasKey))
	assert.False(t, hasKey)
	got3, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got3.Config.CustomAPIKey)
}

func TestBotRepository_FindByTenantSurvivesUndecryptableToken(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	valid := newCustomBotForIntegration(tenantID, "sk-ok")
	require.NoError(t, repo.Create(ctx, valid))
	broken := newCustomBotForIntegration(tenantID, "sk-will-break")
	require.NoError(t, repo.Create(ctx, broken))
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb('enc:v1:not-valid'::text), true) WHERE id = $1`,
		broken.ID)
	require.NoError(t, err)

	bots, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	tokens := map[string]string{}
	unavailable := map[string]bool{}
	for _, b := range bots {
		tokens[b.ID] = b.Config.CustomAPIKey
		unavailable[b.ID] = b.Config.CustomAPIKeyUnavailable
	}
	assert.Equal(t, "sk-ok", tokens[valid.ID])
	assert.False(t, unavailable[valid.ID])
	_, okBroken := tokens[broken.ID]
	assert.True(t, okBroken, "bot corrompido deve permanecer na listagem com token vazio")
	assert.Empty(t, tokens[broken.ID])
	assert.True(t, unavailable[broken.ID], "credencial ilegível deve ser marcada como indisponível")
}

func TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-config-stored")
	require.NoError(t, repo.Create(ctx, bot))
	svc := service.NewBotService(repo, nil, nil, nil, nil, nil)

	// Empty token in PUT /config preserves the stored token.
	loaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	cfg := loaded.Config
	cfg.SystemPrompt = "updated prompt"
	cfg.CustomAPIKey = ""
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))

	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "updated prompt", loaded.Config.SystemPrompt)

	// Redacted token also preserves; a non-secret field change persists with it.
	cfg = loaded.Config
	cfg.CustomAPIKey = entity.RedactedSecret
	cfg.SystemPrompt = "prompt apos token redigido"
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "prompt apos token redigido", loaded.Config.SystemPrompt)

	// Tokenless clears the persisted key.
	cfg = loaded.Config
	cfg.CustomAPIKey = ""
	cfg.ClearCustomAPIKey = true
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, loaded.Config.CustomAPIKey)
}

type rotateBeforeBotUpdate struct {
	repository.BotRepository
	rotate func(context.Context) error
}

func (r rotateBeforeBotUpdate) Update(ctx context.Context, bot *entity.Bot) error {
	if err := r.rotate(ctx); err != nil {
		return err
	}
	return r.BotRepository.Update(ctx, bot)
}

func TestBotService_AddEscalationRule_DoesNotWriteStaleCredential(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))
	repo := NewBotRepository(db, newBotSecretsIntegrationEncryptor(t))
	tenantID := seedTenant(t, ctx, db)

	for _, moved := range []bool{false, true} {
		name := "key_rotation"
		if moved {
			name = "url_and_key_rotation"
		}
		t.Run(name, func(t *testing.T) {
			bot := newCustomBotForIntegration(tenantID, "sk-before")
			require.NoError(t, repo.Create(ctx, bot))
			nextURL := bot.Config.CustomBaseURL
			if moved {
				nextURL = "https://replacement.example/v1"
			}
			// Inject the committed rotation after the service reads its snapshot but before it writes.
			wrapped := rotateBeforeBotUpdate{BotRepository: repo, rotate: func(ctx context.Context) error {
				current := *bot
				current.Config.CustomBaseURL = nextURL
				current.Config.CustomAPIKey = "sk-after"
				return repo.Update(ctx, &current)
			}}
			svc := service.NewBotService(wrapped, nil, nil, nil, nil, nil)
			err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{
				Condition: entity.EscalationConditionKeyword, Value: "agent",
			})
			persisted, readErr := repo.FindByID(ctx, bot.ID)
			require.NoError(t, readErr)
			require.Equal(t, nextURL, persisted.Config.CustomBaseURL)
			require.Equal(t, "sk-after", persisted.Config.CustomAPIKey)
			if moved {
				var conflict *apperrors.AppError
				require.ErrorAs(t, err, &conflict)
				require.Equal(t, apperrors.ErrCodeConflict, conflict.Code)
				require.Empty(t, persisted.Config.EscalationRules)
			} else {
				require.NoError(t, err)
				require.Len(t, persisted.Config.EscalationRules, 1)
			}
		})
	}
}

func TestBotRepository_LegacyAliasKeyIgnoredAndDroppedOnRewrite(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-legacy")
	require.NoError(t, repo.Create(ctx, bot))

	// Linha legada: o build anterior à remoção gravou a chave no JSONB.
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_model_alias}', to_jsonb('meu endpoint'::text), true) WHERE id = $1`,
		bot.ID)
	require.NoError(t, err)

	// Confirma que a chave está presente no JSONB antes de testar a remoção.
	var hasSeededAlias bool
	var seededAlias string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_model_alias', COALESCE(config->>'custom_model_alias', '') FROM bots WHERE id = $1`,
		bot.ID).Scan(&hasSeededAlias, &seededAlias))
	require.True(t, hasSeededAlias, "legacy key must exist in JSONB before rewrite")
	require.Equal(t, "meu endpoint", seededAlias)

	// O decoder ignora a chave desconhecida; o bot carrega com o token.
	loaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-legacy", loaded.Config.CustomAPIKey)
	assert.Equal(t, "https://api.exemplo.com/v1", loaded.Config.CustomBaseURL)

	// Update bem-sucedido reserializa o config: a chave deixa de existir.
	loaded.Config.SystemPrompt = "renomeado"
	require.NoError(t, repo.Update(ctx, loaded))
	reloaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renomeado", reloaded.Config.SystemPrompt)
	var hasAlias bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_model_alias' FROM bots WHERE id = $1`, bot.ID).Scan(&hasAlias))
	assert.False(t, hasAlias)
}
