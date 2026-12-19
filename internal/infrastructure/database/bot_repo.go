package database

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/lib/pq"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/msgfy/linktor/pkg/errors"
)

// BotRepository implements repository.BotRepository with PostgreSQL
type BotRepository struct {
	db  *PostgresDB
	enc *crypto.Encryptor // optional; encrypts CustomAPIKey at rest
}

// NewBotRepository creates a new PostgreSQL bot repository.
// enc may be nil, in which case secrets are stored as-is (no encryption).
func NewBotRepository(db *PostgresDB, enc *crypto.Encryptor) *BotRepository {
	return &BotRepository{db: db, enc: enc}
}

// Create creates a new bot
func (r *BotRepository) Create(ctx context.Context, bot *entity.Bot) error {
	configToSave, err := prepareBotSecretsForCreate(r.enc, bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt bot secrets")
	}

	config, err := json.Marshal(configToSave)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}

	query := `
		INSERT INTO bots (
			id, tenant_id, name, type, provider, model, config,
			status, channels, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`

	_, err = r.db.Pool.Exec(ctx, query,
		bot.ID,
		bot.TenantID,
		bot.Name,
		string(bot.Type),
		string(bot.Provider),
		bot.Model,
		config,
		string(bot.Status),
		pq.Array(bot.Channels),
		bot.CreatedAt,
		bot.UpdatedAt,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create bot")
	}

	return nil
}

// FindByID finds a bot by ID
func (r *BotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	query := `
		SELECT id, tenant_id, name, type, provider, model, config,
		       status, COALESCE(channels::text[], ARRAY[]::text[]), created_at, updated_at
		FROM bots
		WHERE id = $1
	`

	bot, err := r.scanBot(r.db.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeNotFound, "bot not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find bot")
	}

	return bot, nil
}

// FindByTenant finds bots for a tenant with pagination
func (r *BotRepository) FindByTenant(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.Bot, int64, error) {
	// Count total
	countQuery := `SELECT COUNT(*) FROM bots WHERE tenant_id = $1`
	countArgs := []interface{}{tenantID}
	if params.Status != "" {
		countQuery += " AND status = $2"
		countArgs = append(countArgs, params.Status)
	}
	var total int64
	if err := r.db.Pool.QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count bots")
	}

	// Get bots
	statusClause := ""
	limitArg, offsetArg := 2, 3
	if params.Status != "" {
		statusClause = " AND status = $2"
		limitArg, offsetArg = 3, 4
	}
	query := fmt.Sprintf(`
		SELECT id, tenant_id, name, type, provider, model, config,
		       status, COALESCE(channels::text[], ARRAY[]::text[]), created_at, updated_at
		FROM bots
		WHERE tenant_id = $1%s
		ORDER BY %s %s
		LIMIT $%d OFFSET $%d
	`, statusClause, sanitizeBotColumn(params.SortBy), sanitizeDirection(params.SortDir), limitArg, offsetArg)

	queryArgs := []interface{}{tenantID}
	if params.Status != "" {
		queryArgs = append(queryArgs, params.Status)
	}
	queryArgs = append(queryArgs, params.Limit(), params.Offset())
	rows, err := r.db.Pool.Query(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to query bots")
	}
	defer rows.Close()

	bots := make([]*entity.Bot, 0)
	for rows.Next() {
		bot, err := r.scanBotFromRows(rows)
		if err != nil {
			return nil, 0, err
		}
		bots = append(bots, bot)
	}

	return bots, total, nil
}

// FindByChannel finds the bot assigned to a channel
func (r *BotRepository) FindByChannel(ctx context.Context, channelID string) (*entity.Bot, error) {
	query := `
		SELECT id, tenant_id, name, type, provider, model, config,
		       status, COALESCE(channels::text[], ARRAY[]::text[]), created_at, updated_at
		FROM bots
		WHERE $1 = ANY(channels) AND status = 'active'
		LIMIT 1
	`

	bot, err := r.scanBot(r.db.Pool.QueryRow(ctx, query, channelID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeNotFound, "no bot found for channel")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find bot for channel")
	}

	return bot, nil
}

// FindActiveByTenant finds active bots for a tenant
func (r *BotRepository) FindActiveByTenant(ctx context.Context, tenantID string) ([]*entity.Bot, error) {
	query := `
		SELECT id, tenant_id, name, type, provider, model, config,
		       status, COALESCE(channels::text[], ARRAY[]::text[]), created_at, updated_at
		FROM bots
		WHERE tenant_id = $1 AND status = 'active'
		ORDER BY created_at DESC
	`

	rows, err := r.db.Pool.Query(ctx, query, tenantID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query active bots")
	}
	defer rows.Close()

	var bots []*entity.Bot
	for rows.Next() {
		bot, err := r.scanBotFromRows(rows)
		if err != nil {
			return nil, err
		}
		bots = append(bots, bot)
	}

	return bots, nil
}

// Update updates a bot
func (r *BotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	bot.UpdatedAt = time.Now()

	configToSave, preserveToken, clearToken, err := prepareBotSecretsForUpdate(r.enc, bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt bot secrets")
	}

	savedProviderKey, preserveProviderKey, clearProviderKey, err := prepareProviderAPIKeyForUpdate(r.enc, bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt bot secrets")
	}
	// $5 carries the provider_api_key value to persist: the fresh ciphertext on
	// replace, empty on preserve/clear, where the outer CASE restores or removes
	// the stored value atomically in SQL.
	configToSave.ProviderAPIKey = savedProviderKey

	config, err := json.Marshal(configToSave)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}

	query := `
		UPDATE bots AS b SET
			name = $1,
			type = $2,
			provider = $3,
			model = $4,
			config = (CASE
				WHEN $15::boolean THEN (CASE
					WHEN $6::boolean THEN ($5::jsonb - 'custom_api_key')
					WHEN $7::boolean THEN CASE
						WHEN COALESCE(b.config, '{}'::jsonb) ? 'custom_api_key'
						THEN ($5::jsonb - 'custom_api_key') || jsonb_build_object('custom_api_key', COALESCE(b.config, '{}'::jsonb) -> 'custom_api_key')
						ELSE ($5::jsonb - 'custom_api_key')
					END
					ELSE $5::jsonb
				END) - 'provider_api_key'
				WHEN $14::boolean AND (COALESCE(b.config, '{}'::jsonb) ? 'provider_api_key') THEN (CASE
					WHEN $6::boolean THEN ($5::jsonb - 'custom_api_key')
					WHEN $7::boolean THEN CASE
						WHEN COALESCE(b.config, '{}'::jsonb) ? 'custom_api_key'
						THEN ($5::jsonb - 'custom_api_key') || jsonb_build_object('custom_api_key', COALESCE(b.config, '{}'::jsonb) -> 'custom_api_key')
						ELSE ($5::jsonb - 'custom_api_key')
					END
					ELSE $5::jsonb
				END) || jsonb_build_object('provider_api_key', COALESCE(b.config, '{}'::jsonb) -> 'provider_api_key')
				ELSE (CASE
					WHEN $6::boolean THEN ($5::jsonb - 'custom_api_key')
					WHEN $7::boolean THEN CASE
						WHEN COALESCE(b.config, '{}'::jsonb) ? 'custom_api_key'
						THEN ($5::jsonb - 'custom_api_key') || jsonb_build_object('custom_api_key', COALESCE(b.config, '{}'::jsonb) -> 'custom_api_key')
						ELSE ($5::jsonb - 'custom_api_key')
					END
					ELSE $5::jsonb
				END)
			END - 'custom_api_key_revision') || CASE
				WHEN $7::boolean AND b.config ->> 'custom_api_key_revision' IS NULL
					THEN '{}'::jsonb
				ELSE jsonb_build_object('custom_api_key_revision',
					COALESCE((b.config ->> 'custom_api_key_revision')::int, 0)
					+ CASE WHEN $7::boolean THEN 0 ELSE 1 END)
			END,
			status = $8,
			channels = $9,
			updated_at = $10
		WHERE id = $11 AND tenant_id = $12
			AND (NOT $22::boolean OR
				COALESCE(b.config ->> 'custom_base_url', '') = $13)
			AND (NOT $16::boolean OR COALESCE(b.config ->> 'custom_api_style', '') = $17)
			AND (NOT $18::boolean OR b.provider = $19)
			AND (NOT $20::boolean OR COALESCE(b.config ->> 'custom_api_key_revision', '0')::int = $21)
		RETURNING COALESCE((b.config ->> 'custom_api_key_revision')::int, 0)
	`

	// tenant_id in the WHERE is defense-in-depth (INV-001): the service already
	// validates ownership via GetByTenantAndID, but scoping the mutation in SQL
	// means a future caller that skips that check still cannot write across
	// tenants. bot.TenantID is the loaded (validated) owner.
	//
	// $7 preserves the current ciphertext and $6 clears it: both apply the token
	// only if the destination still matches, and PostgreSQL rechecks the
	// predicate after waiting for a concurrent writer. A freshly supplied token
	// also requires the destination to match whenever the caller carried a URL
	// snapshot ($22): a URL-only write committed after the service read must
	// conflict instead of being silently overwritten by the carried URL.
	//
	// $13 is the custom_base_url the caller expects to find in the row. Loaded
	// bots carry the pre-edit URL snapshot in entity.BotConfig:
	// OriginalCustomBaseURLSet tells "snapshot present, stored URL was empty"
	// apart from "no snapshot", so a present snapshot is authoritative even when
	// empty. Without it, a non-empty OriginalCustomBaseURL still wins and
	// callers that load and write directly fall back to the intended URL in
	// bot.Config.CustomBaseURL. Either way the stored row is compared exactly, so
	// any difference (including a cosmetic one) counts as a destination change
	// and a concurrent rotation matches nothing, surfacing the conflict below.
	// $5 still carries the URL the caller wants to store. $22 activates the
	// guard for preserve/clear and for any write carrying the URL snapshot;
	// callers without a snapshot still skip it on token replacement.
	//
	// $14 preserves and $15 clears the stored provider_api_key, mirroring the
	// custom pair's SQL modes but with no destination guard: provider credentials
	// are not bound to a URL, so these two parameters transform the computed
	// config only and never join the WHERE clause above. On preserve/clear $5
	// carries an empty provider_api_key and SQL restores it (preserve, when a key
	// is stored) or removes it (clear) atomically; on replace $5 carries the fresh
	// ciphertext, so the computed config already holds the new value.
	//
	// $16/$17 guard custom_api_style the same way $13 guards custom_base_url:
	// they apply only when the caller carries a snapshot (Set flag, or a
	// non-empty value for no-snapshot callers). The RETURNING clause hands back
	// the revision actually committed — the first PUT to the admin, including on
	// a partial retry — because the SET recomputes it on the current row after
	// any wait on a concurrent writer.
	urlSnapshot := bot.Config.OriginalCustomBaseURLSet || bot.Config.OriginalCustomBaseURL != ""
	expectedURL := bot.Config.CustomBaseURL
	if urlSnapshot {
		expectedURL = bot.Config.OriginalCustomBaseURL
	}
	urlGuard := preserveToken || clearToken || urlSnapshot

	expectedStyle := bot.Config.CustomAPIStyle
	styleGuard := bot.Config.OriginalCustomAPIStyleSet || bot.Config.OriginalCustomAPIStyle != ""
	if styleGuard {
		expectedStyle = bot.Config.OriginalCustomAPIStyle
	}

	// $18/$19 guard the provider read so a stale write cannot restore the old
	// provider after a concurrent conversion while URL and style stayed dormant.
	expectedProvider := string(bot.Provider)
	providerGuard := bot.Config.OriginalProviderSet || bot.Config.OriginalProvider != ""
	if providerGuard {
		expectedProvider = bot.Config.OriginalProvider
	}

	// $20/$21 guard the stored credential revision, but only while this write
	// preserves the stored credential: a save that keeps the token assumes the
	// probed one is still stored, and a cross-session replacement must 409.
	// A write that replaces or clears the credential needs no revision guard.
	expectedRevision := bot.Config.OriginalCustomAPIKeyRevision
	revisionGuard := bot.Config.OriginalCustomAPIKeyRevisionSet && preserveToken && !clearToken

	err = r.db.Pool.QueryRow(ctx, query,
		bot.Name, string(bot.Type), string(bot.Provider), bot.Model, config,
		clearToken, preserveToken, string(bot.Status), pq.Array(bot.Channels),
		bot.UpdatedAt, bot.ID, bot.TenantID, expectedURL, preserveProviderKey,
		clearProviderKey, styleGuard, expectedStyle, providerGuard, expectedProvider,
		revisionGuard, expectedRevision, urlGuard,
	).Scan(&bot.Config.CustomAPIKeyRevision)
	if err == pgx.ErrNoRows {
		urlGuardByCaller := urlGuard && (urlSnapshot || bot.Config.CustomBaseURL != "")
		if urlGuardByCaller || styleGuard || providerGuard || revisionGuard {
			return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		return errors.New(errors.ErrCodeNotFound, "bot not found")
	}
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update bot")
	}
	return nil
}

// UpdateStatus updates only the bot status, scoped to the tenant (INV-001
// defense-in-depth).
func (r *BotRepository) UpdateStatus(ctx context.Context, id, tenantID string, status entity.BotStatus) error {
	query := `UPDATE bots SET status = $1, updated_at = $2 WHERE id = $3 AND tenant_id = $4`

	result, err := r.db.Pool.Exec(ctx, query, string(status), time.Now(), id, tenantID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update bot status")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "bot not found")
	}

	return nil
}

// Delete deletes a bot, scoped to the tenant (INV-001 defense-in-depth): a
// missing tenant match deletes nothing and reports not-found.
func (r *BotRepository) Delete(ctx context.Context, id, tenantID string) error {
	result, err := r.db.Pool.Exec(ctx, "DELETE FROM bots WHERE id = $1 AND tenant_id = $2", id, tenantID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete bot")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "bot not found")
	}

	return nil
}

// CountByTenant counts bots for a tenant
func (r *BotRepository) CountByTenant(ctx context.Context, tenantID string) (int64, error) {
	var count int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM bots WHERE tenant_id = $1",
		tenantID,
	).Scan(&count)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count bots")
	}

	return count, nil
}

// AssignChannel assigns a channel to a bot, scoped to the tenant (INV-001
// defense-in-depth).
func (r *BotRepository) AssignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	query := `
		UPDATE bots
		SET channels = array_append(channels, $1), updated_at = $2
		WHERE id = $3 AND tenant_id = $4 AND NOT ($1 = ANY(channels))
	`

	_, err := r.db.Pool.Exec(ctx, query, channelID, time.Now(), botID, tenantID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to assign channel to bot")
	}

	return nil
}

// UnassignChannel removes a channel from a bot, scoped to the tenant (INV-001
// defense-in-depth).
func (r *BotRepository) UnassignChannel(ctx context.Context, botID, tenantID, channelID string) error {
	query := `
		UPDATE bots
		SET channels = array_remove(channels, $1), updated_at = $2
		WHERE id = $3 AND tenant_id = $4
	`

	_, err := r.db.Pool.Exec(ctx, query, channelID, time.Now(), botID, tenantID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to unassign channel from bot")
	}

	return nil
}

// Helper methods

func (r *BotRepository) scanBot(row pgx.Row) (*entity.Bot, error) {
	var b entity.Bot
	var botType, provider, status string
	var config []byte
	var channels []string

	err := row.Scan(
		&b.ID, &b.TenantID, &b.Name, &botType, &provider, &b.Model,
		&config, &status, &channels, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	b.Type = entity.BotType(botType)
	b.Provider = entity.AIProviderType(provider)
	b.Status = entity.BotStatus(status)
	b.Channels = channels

	if err := json.Unmarshal(config, &b.Config); err != nil {
		b.Config = entity.BotConfig{}
	}

	if err := restoreBotSecrets(r.enc, &b.Config); err != nil {
		return nil, err
	}

	return &b, nil
}

func (r *BotRepository) scanBotFromRows(rows pgx.Rows) (*entity.Bot, error) {
	var b entity.Bot
	var botType, provider, status string
	var config []byte
	var channels []string

	err := rows.Scan(
		&b.ID, &b.TenantID, &b.Name, &botType, &provider, &b.Model,
		&config, &status, &channels, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan bot")
	}

	b.Type = entity.BotType(botType)
	b.Provider = entity.AIProviderType(provider)
	b.Status = entity.BotStatus(status)
	b.Channels = channels

	if err := json.Unmarshal(config, &b.Config); err != nil {
		b.Config = entity.BotConfig{}
	}

	if err := restoreBotSecrets(r.enc, &b.Config); err != nil {
		return nil, err
	}

	return &b, nil
}

func sanitizeBotColumn(col string) string {
	allowed := map[string]bool{
		"created_at": true,
		"updated_at": true,
		"name":       true,
		"type":       true,
		"status":     true,
		"provider":   true,
	}
	if allowed[col] {
		return col
	}
	return "created_at"
}

// ConversationContextRepository implements repository.ConversationContextRepository
type ConversationContextRepository struct {
	db *PostgresDB
}

// NewConversationContextRepository creates a new PostgreSQL conversation context repository
func NewConversationContextRepository(db *PostgresDB) *ConversationContextRepository {
	return &ConversationContextRepository{db: db}
}

// Create creates a new conversation context
func (r *ConversationContextRepository) Create(ctx context.Context, convContext *entity.ConversationContext) error {
	entities, err := json.Marshal(convContext.Entities)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal entities")
	}

	contextWindow, err := json.Marshal(convContext.ContextWindow)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal context window")
	}

	state, err := json.Marshal(convContext.State)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal state")
	}

	var intentName *string
	var intentConfidence *float64
	if convContext.Intent != nil {
		intentName = &convContext.Intent.Name
		intentConfidence = &convContext.Intent.Confidence
	}

	query := `
		INSERT INTO conversation_contexts (
			id, conversation_id, bot_id, intent_name, intent_confidence,
			entities, sentiment, context_window, state, last_analysis_at,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`

	_, err = r.db.Pool.Exec(ctx, query,
		convContext.ID,
		convContext.ConversationID,
		convContext.BotID,
		intentName,
		intentConfidence,
		entities,
		string(convContext.Sentiment),
		contextWindow,
		state,
		convContext.LastAnalysisAt,
		convContext.CreatedAt,
		convContext.UpdatedAt,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create conversation context")
	}

	return nil
}

// FindByID finds a conversation context by ID
func (r *ConversationContextRepository) FindByID(ctx context.Context, id string) (*entity.ConversationContext, error) {
	query := `
		SELECT id, conversation_id, bot_id, intent_name, intent_confidence,
		       entities, sentiment, context_window, state, last_analysis_at,
		       created_at, updated_at
		FROM conversation_contexts
		WHERE id = $1
	`

	convContext, err := r.scanContext(r.db.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeNotFound, "conversation context not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find conversation context")
	}

	return convContext, nil
}

// FindByConversation finds the context for a conversation
func (r *ConversationContextRepository) FindByConversation(ctx context.Context, conversationID string) (*entity.ConversationContext, error) {
	query := `
		SELECT id, conversation_id, bot_id, intent_name, intent_confidence,
		       entities, sentiment, context_window, state, last_analysis_at,
		       created_at, updated_at
		FROM conversation_contexts
		WHERE conversation_id = $1
	`

	convContext, err := r.scanContext(r.db.Pool.QueryRow(ctx, query, conversationID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeNotFound, "conversation context not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find conversation context")
	}

	return convContext, nil
}

// Update updates a conversation context
func (r *ConversationContextRepository) Update(ctx context.Context, convContext *entity.ConversationContext) error {
	convContext.UpdatedAt = time.Now()

	entities, err := json.Marshal(convContext.Entities)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal entities")
	}

	contextWindow, err := json.Marshal(convContext.ContextWindow)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal context window")
	}

	state, err := json.Marshal(convContext.State)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal state")
	}

	var intentName *string
	var intentConfidence *float64
	if convContext.Intent != nil {
		intentName = &convContext.Intent.Name
		intentConfidence = &convContext.Intent.Confidence
	}

	query := `
		UPDATE conversation_contexts SET
			bot_id = $1,
			intent_name = $2,
			intent_confidence = $3,
			entities = $4,
			sentiment = $5,
			context_window = $6,
			state = $7,
			last_analysis_at = $8,
			updated_at = $9
		WHERE id = $10
	`

	result, err := r.db.Pool.Exec(ctx, query,
		convContext.BotID,
		intentName,
		intentConfidence,
		entities,
		string(convContext.Sentiment),
		contextWindow,
		state,
		convContext.LastAnalysisAt,
		convContext.UpdatedAt,
		convContext.ID,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update conversation context")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "conversation context not found")
	}

	return nil
}

// UpdateIntent updates only the intent
func (r *ConversationContextRepository) UpdateIntent(ctx context.Context, id string, intent *entity.Intent) error {
	var intentName *string
	var intentConfidence *float64
	if intent != nil {
		intentName = &intent.Name
		intentConfidence = &intent.Confidence
	}

	query := `
		UPDATE conversation_contexts
		SET intent_name = $1, intent_confidence = $2, last_analysis_at = $3, updated_at = $4
		WHERE id = $5
	`

	now := time.Now()
	result, err := r.db.Pool.Exec(ctx, query, intentName, intentConfidence, now, now, id)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update intent")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "conversation context not found")
	}

	return nil
}

// UpdateSentiment updates only the sentiment
func (r *ConversationContextRepository) UpdateSentiment(ctx context.Context, id string, sentiment entity.Sentiment) error {
	query := `UPDATE conversation_contexts SET sentiment = $1, updated_at = $2 WHERE id = $3`

	result, err := r.db.Pool.Exec(ctx, query, string(sentiment), time.Now(), id)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update sentiment")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "conversation context not found")
	}

	return nil
}

// UpdateContextWindow updates the context window
func (r *ConversationContextRepository) UpdateContextWindow(ctx context.Context, id string, window []entity.ContextMessage) error {
	contextWindow, err := json.Marshal(window)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal context window")
	}

	query := `UPDATE conversation_contexts SET context_window = $1, updated_at = $2 WHERE id = $3`

	result, err := r.db.Pool.Exec(ctx, query, contextWindow, time.Now(), id)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update context window")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "conversation context not found")
	}

	return nil
}

// Delete deletes a conversation context
func (r *ConversationContextRepository) Delete(ctx context.Context, id string) error {
	result, err := r.db.Pool.Exec(ctx, "DELETE FROM conversation_contexts WHERE id = $1", id)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete conversation context")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeNotFound, "conversation context not found")
	}

	return nil
}

func (r *ConversationContextRepository) scanContext(row pgx.Row) (*entity.ConversationContext, error) {
	var c entity.ConversationContext
	var intentName *string
	var intentConfidence *float64
	var sentiment string
	var entities, contextWindow, state []byte

	err := row.Scan(
		&c.ID, &c.ConversationID, &c.BotID, &intentName, &intentConfidence,
		&entities, &sentiment, &contextWindow, &state, &c.LastAnalysisAt,
		&c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	c.Sentiment = entity.Sentiment(sentiment)

	if intentName != nil && intentConfidence != nil {
		c.Intent = &entity.Intent{
			Name:       *intentName,
			Confidence: *intentConfidence,
		}
	}

	if err := json.Unmarshal(entities, &c.Entities); err != nil {
		c.Entities = make(map[string]interface{})
	}

	if err := json.Unmarshal(contextWindow, &c.ContextWindow); err != nil {
		c.ContextWindow = []entity.ContextMessage{}
	}

	if err := json.Unmarshal(state, &c.State); err != nil {
		c.State = make(map[string]interface{})
	}

	return &c, nil
}

// AIResponseRepository implements repository.AIResponseRepository
type AIResponseRepository struct {
	db *PostgresDB
}

// NewAIResponseRepository creates a new PostgreSQL AI response repository
func NewAIResponseRepository(db *PostgresDB) *AIResponseRepository {
	return &AIResponseRepository{db: db}
}

// Create creates a new AI response record
func (r *AIResponseRepository) Create(ctx context.Context, response *entity.AIResponse) error {
	prompt, err := json.Marshal(response.Prompt)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal prompt")
	}

	query := `
		INSERT INTO ai_responses (
			id, message_id, bot_id, prompt, response, confidence,
			tokens_used, latency_ms, model, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	_, err = r.db.Pool.Exec(ctx, query,
		response.ID,
		response.MessageID,
		response.BotID,
		prompt,
		response.Response,
		response.Confidence,
		response.TokensUsed,
		response.LatencyMs,
		response.Model,
		response.CreatedAt,
	)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create AI response")
	}

	return nil
}

// FindByID finds an AI response by ID
func (r *AIResponseRepository) FindByID(ctx context.Context, id string) (*entity.AIResponse, error) {
	query := `
		SELECT id, message_id, bot_id, prompt, response, confidence,
		       tokens_used, latency_ms, model, created_at
		FROM ai_responses
		WHERE id = $1
	`

	response, err := r.scanAIResponse(r.db.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeNotFound, "AI response not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find AI response")
	}

	return response, nil
}

// FindByMessage finds AI responses for a message
func (r *AIResponseRepository) FindByMessage(ctx context.Context, messageID string) ([]*entity.AIResponse, error) {
	query := `
		SELECT id, message_id, bot_id, prompt, response, confidence,
		       tokens_used, latency_ms, model, created_at
		FROM ai_responses
		WHERE message_id = $1
		ORDER BY created_at DESC
	`

	rows, err := r.db.Pool.Query(ctx, query, messageID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query AI responses")
	}
	defer rows.Close()

	var responses []*entity.AIResponse
	for rows.Next() {
		response, err := r.scanAIResponseFromRows(rows)
		if err != nil {
			return nil, err
		}
		responses = append(responses, response)
	}

	return responses, nil
}

// FindByBot finds AI responses by bot with pagination
func (r *AIResponseRepository) FindByBot(ctx context.Context, botID string, params *repository.ListParams) ([]*entity.AIResponse, int64, error) {
	// Count total
	countQuery := `SELECT COUNT(*) FROM ai_responses WHERE bot_id = $1`
	var total int64
	if err := r.db.Pool.QueryRow(ctx, countQuery, botID).Scan(&total); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count AI responses")
	}

	query := `
		SELECT id, message_id, bot_id, prompt, response, confidence,
		       tokens_used, latency_ms, model, created_at
		FROM ai_responses
		WHERE bot_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.Pool.Query(ctx, query, botID, params.Limit(), params.Offset())
	if err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to query AI responses")
	}
	defer rows.Close()

	var responses []*entity.AIResponse
	for rows.Next() {
		response, err := r.scanAIResponseFromRows(rows)
		if err != nil {
			return nil, 0, err
		}
		responses = append(responses, response)
	}

	return responses, total, nil
}

// CountByBot counts AI responses for a bot
func (r *AIResponseRepository) CountByBot(ctx context.Context, botID string) (int64, error) {
	var count int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM ai_responses WHERE bot_id = $1",
		botID,
	).Scan(&count)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count AI responses")
	}

	return count, nil
}

// GetAverageLatency gets average latency for a bot
func (r *AIResponseRepository) GetAverageLatency(ctx context.Context, botID string) (float64, error) {
	var avgLatency float64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COALESCE(AVG(latency_ms), 0) FROM ai_responses WHERE bot_id = $1",
		botID,
	).Scan(&avgLatency)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to get average latency")
	}

	return avgLatency, nil
}

// GetTotalTokensUsed gets total tokens used by a bot
func (r *AIResponseRepository) GetTotalTokensUsed(ctx context.Context, botID string) (int64, error) {
	var totalTokens int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COALESCE(SUM(tokens_used), 0) FROM ai_responses WHERE bot_id = $1",
		botID,
	).Scan(&totalTokens)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to get total tokens used")
	}

	return totalTokens, nil
}

func (r *AIResponseRepository) scanAIResponse(row pgx.Row) (*entity.AIResponse, error) {
	var ar entity.AIResponse
	var prompt []byte

	err := row.Scan(
		&ar.ID, &ar.MessageID, &ar.BotID, &prompt, &ar.Response, &ar.Confidence,
		&ar.TokensUsed, &ar.LatencyMs, &ar.Model, &ar.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(prompt, &ar.Prompt); err != nil {
		ar.Prompt = make(map[string]interface{})
	}

	return &ar, nil
}

func (r *AIResponseRepository) scanAIResponseFromRows(rows pgx.Rows) (*entity.AIResponse, error) {
	var ar entity.AIResponse
	var prompt []byte

	err := rows.Scan(
		&ar.ID, &ar.MessageID, &ar.BotID, &prompt, &ar.Response, &ar.Confidence,
		&ar.TokensUsed, &ar.LatencyMs, &ar.Model, &ar.CreatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan AI response")
	}

	if err := json.Unmarshal(prompt, &ar.Prompt); err != nil {
		ar.Prompt = make(map[string]interface{})
	}

	return &ar, nil
}
