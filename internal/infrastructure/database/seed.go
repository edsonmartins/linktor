package database

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"golang.org/x/crypto/bcrypt"
)

// seedResetDestructiveEnabled reports whether the operator has explicitly opted
// into wiping existing data before seeding. It defaults to false so an empty
// `users` table never triggers a destructive DELETE of a populated database.
func seedResetDestructiveEnabled() bool {
	return os.Getenv("SEED_RESET_DESTRUCTIVE") == "true"
}

// generateSeedPassword returns the admin/agent seed password. It prefers the
// SEED_ADMIN_PASSWORD env var; otherwise it generates a random one. The password
// is never a fixed compiled-in constant.
func generateSeedPassword() (string, error) {
	if envPass := os.Getenv("SEED_ADMIN_PASSWORD"); envPass != "" {
		return envPass, nil
	}
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// validSuperAdminCredentials reports whether the configured platform credentials
// satisfy the same rules as the login request (handlers.LoginRequest tags).
func validSuperAdminCredentials(email, password string) bool {
	return binding.Validator.ValidateStruct(&struct {
		Email    string `binding:"required,email"`
		Password string `binding:"required,min=6"`
	}{Email: email, Password: password}) == nil
}

// resetDemoData wipes demo data but never the platform account: only users with
// a tenant are removed, so a seeded super_admin survives the reset.
func resetDemoData(ctx context.Context, tx pgx.Tx) error {
	for _, query := range []string{
		"DELETE FROM messages",
		"DELETE FROM conversations",
		"DELETE FROM contact_identities",
		"DELETE FROM contacts",
		"DELETE FROM channels",
		"DELETE FROM users WHERE tenant_id IS NOT NULL",
		"DELETE FROM tenants",
	} {
		if _, err := tx.Exec(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

// applyPlatformBootstrap ensures the configured platform identity exists, using
// the shared A/D email contract: normalize the email, take the per-email
// advisory lock as the first step, then insert or reconcile the single
// eligible account. It never touches another account and never logs secrets.
func applyPlatformBootstrap(ctx context.Context, tx pgx.Tx, email, password string) error {
	key, err := lockEmail(ctx, tx, email)
	if err != nil {
		return err
	}
	var count int
	var eligible bool
	var id, hash, status string
	err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(bool_and(tenant_id IS NULL AND role=$2),false),
		COALESCE(min(id::text),''),COALESCE(min(password_hash),''),COALESCE(min(status),'')
		FROM users WHERE LOWER(email)=$1`,
		key, string(entity.UserRoleSuperAdmin)).Scan(&count, &eligible, &id, &hash, &status)
	if err != nil {
		return err
	}
	if count > 1 || (count == 1 && !eligible) {
		logger.Error("Super admin bootstrap skipped: email already in use")
		return nil
	}
	if count == 0 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		hash = string(b)
	} else if status == string(entity.UserStatusActive) {
		return nil
	}
	if count == 0 {
		_, err = tx.Exec(ctx, `INSERT INTO users(tenant_id,email,password_hash,name,role,status)
			VALUES(NULL,$1,$2,'Super Admin',$3,'active')`, key, hash, string(entity.UserRoleSuperAdmin))
	} else {
		_, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2,status='active',updated_at=now()
			WHERE id=$1`, id, hash)
	}
	return err
}

// seedPlatform serializes the reset decision, the pre-bootstrap count and the
// platform bootstrap with one two-key advisory lock and then takes the shared
// per-email lock in applyPlatformBootstrap (fixed order, no table lock). It
// returns the user count observed before the platform insert.
func (db *PostgresDB) seedPlatform(ctx context.Context, allowReset bool) (int64, error) {
	email := strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL"))
	password := os.Getenv("SEED_SUPER_ADMIN_PASSWORD")
	bootstrap := email != "" && password != ""
	if !bootstrap {
		logger.Warn("Super admin bootstrap skipped: missing credentials")
	} else if !validSuperAdminCredentials(email, password) {
		logger.Error("Super admin bootstrap skipped: invalid credentials")
		bootstrap = false
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// Two-key advisory lock: disjoint from the 64-bit email-key lock taken
	// next in applyPlatformBootstrap, always acquired before it.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('linktor:seed_platform'), 0)`); err != nil {
		return 0, err
	}
	var userCount int64
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return 0, err
	}
	if allowReset && userCount == 0 && seedResetDestructiveEnabled() {
		logger.Warn("SEED_RESET_DESTRUCTIVE=true: wiping demo data before seeding")
		if err = resetDemoData(ctx, tx); err != nil {
			return 0, err
		}
	}
	if bootstrap {
		if err = applyPlatformBootstrap(ctx, tx, email, password); err != nil {
			return 0, err
		}
	}
	return userCount, tx.Commit(ctx)
}

// SeedSuperAdmin runs only the platform bootstrap: no demo seed and no reset.
func (db *PostgresDB) SeedSuperAdmin(ctx context.Context) error {
	_, err := db.seedPlatform(ctx, false)
	return err
}

// Seed populates the database with initial data if empty
func (db *PostgresDB) Seed(ctx context.Context) error {
	userCount, err := db.seedPlatform(ctx, true)
	if err != nil {
		return err
	}
	if userCount > 0 {
		logger.Info("Database already seeded, skipping...")
		return nil
	}
	email := strings.ToLower(strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL")))
	if os.Getenv("SEED_SUPER_ADMIN_PASSWORD") != "" && (email == "admin@demo.com" || email == "agent@demo.com") {
		logger.Warn("Demo seed skipped: reserved platform email")
		return nil
	}
	logger.Info("Seeding database with initial data...")

	// Create default tenant
	tenantID := uuid.New().String()
	tenant := entity.NewTenant("Demo Company", "demo", entity.PlanFree)
	tenant.ID = tenantID

	tenantRepo := NewTenantRepository(db)
	if err := tenantRepo.Create(ctx, tenant); err != nil {
		return err
	}
	logger.Info("Created tenant: Demo Company")

	// Create admin user. The password is read from SEED_ADMIN_PASSWORD or randomly
	// generated (never a hardcoded constant) and printed once below.
	password, err := generateSeedPassword()
	if err != nil {
		return err
	}
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	adminUser := entity.NewUser(tenantID, "admin@demo.com", string(hashedPassword), "Admin User", entity.UserRoleAdmin)
	adminUser.ID = uuid.New().String()

	userRepo := NewUserRepository(db)
	if err := userRepo.Create(ctx, adminUser); err != nil {
		return err
	}
	logger.Info("Created admin user: admin@demo.com")

	// Create agent user
	agentUser := entity.NewUser(tenantID, "agent@demo.com", string(hashedPassword), "Agent User", entity.UserRoleAgent)
	agentUser.ID = uuid.New().String()

	if err := userRepo.Create(ctx, agentUser); err != nil {
		return err
	}
	logger.Info("Created agent user: agent@demo.com")

	// Create WebChat channel
	channelID := uuid.New().String()
	now := time.Now()
	channel := &entity.Channel{
		ID:               channelID,
		TenantID:         tenantID,
		Name:             "Website Chat",
		Type:             entity.ChannelTypeWebChat,
		Enabled:          true,
		ConnectionStatus: entity.ConnectionStatusConnected,
		Config: map[string]string{
			"welcome_message": "Olá! Como posso ajudar?",
			"primary_color":   "#007bff",
			"position":        "bottom-right",
		},
		Credentials: map[string]string{},
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	channelRepo := NewChannelRepository(db, nil)
	if err := channelRepo.Create(ctx, channel); err != nil {
		return err
	}
	logger.Info("Created WebChat channel: Website Chat")

	// Create sample contact
	contactID := uuid.New().String()
	contact := &entity.Contact{
		ID:           contactID,
		TenantID:     tenantID,
		Name:         "João Silva",
		Email:        "joao@example.com",
		Phone:        "+5511999999999",
		CustomFields: map[string]string{"company": "Acme Corp"},
		Tags:         []string{"vip", "enterprise"},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	contactRepo := NewContactRepository(db)
	if err := contactRepo.Create(ctx, contact); err != nil {
		return err
	}
	logger.Info("Created sample contact: João Silva")

	// Create sample conversation
	conversationID := uuid.New().String()
	conversation := &entity.Conversation{
		ID:             conversationID,
		TenantID:       tenantID,
		ChannelID:      channelID,
		ContactID:      contactID,
		AssignedUserID: &agentUser.ID,
		Status:         entity.ConversationStatusOpen,
		Priority:       entity.ConversationPriorityNormal,
		Subject:        "Dúvida sobre produto",
		UnreadCount:    1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	conversationRepo := NewConversationRepository(db)
	if err := conversationRepo.Create(ctx, conversation); err != nil {
		return err
	}
	logger.Info("Created sample conversation")

	// Create sample messages
	messageRepo := NewMessageRepository(db)

	msg1 := &entity.Message{
		ID:             uuid.New().String(),
		ConversationID: conversationID,
		SenderType:     entity.SenderTypeContact,
		SenderID:       contactID,
		ContentType:    entity.ContentTypeText,
		Content:        "Olá, gostaria de saber mais sobre o produto X",
		Status:         entity.MessageStatusDelivered,
		Metadata:       map[string]string{},
		CreatedAt:      now.Add(-5 * time.Minute),
	}
	if err := messageRepo.Create(ctx, msg1); err != nil {
		return err
	}

	msg2 := &entity.Message{
		ID:             uuid.New().String(),
		ConversationID: conversationID,
		SenderType:     entity.SenderTypeUser,
		SenderID:       agentUser.ID,
		ContentType:    entity.ContentTypeText,
		Content:        "Olá João! Claro, posso ajudar. O produto X é nossa solução mais completa.",
		Status:         entity.MessageStatusDelivered,
		Metadata:       map[string]string{},
		CreatedAt:      now.Add(-4 * time.Minute),
	}
	if err := messageRepo.Create(ctx, msg2); err != nil {
		return err
	}

	msg3 := &entity.Message{
		ID:             uuid.New().String(),
		ConversationID: conversationID,
		SenderType:     entity.SenderTypeContact,
		SenderID:       contactID,
		ContentType:    entity.ContentTypeText,
		Content:        "Qual o preço?",
		Status:         entity.MessageStatusDelivered,
		Metadata:       map[string]string{},
		CreatedAt:      now.Add(-1 * time.Minute),
	}
	if err := messageRepo.Create(ctx, msg3); err != nil {
		return err
	}

	logger.Info("Created 3 sample messages")

	logger.Info("Database seeding completed!")
	logger.Info("=========================================")
	logger.Info("Demo login users created")
	logger.Info("  Admin: admin@demo.com")
	logger.Info("  Agent: agent@demo.com")
	logger.Info("  Password (shown once): " + password)
	logger.Info("  (set SEED_ADMIN_PASSWORD to control this value)")
	logger.Info("=========================================")

	return nil
}
