package database

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/errors"
)

// UserRepository implements repository.UserRepository with PostgreSQL
type UserRepository struct {
	db *PostgresDB
}

// NewUserRepository creates a new PostgreSQL user repository
func NewUserRepository(db *PostgresDB) *UserRepository {
	return &UserRepository{db: db}
}

// Create serializes global email collisions with bootstrap and other creates.
func (r *UserRepository) Create(ctx context.Context, user *entity.User) error {
	query := `
		INSERT INTO users (
			id, tenant_id, email, password_hash, name, role, avatar_url,
			status, last_login_at, created_at, updated_at
		) VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`

	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
	}
	defer tx.Rollback(ctx)

	key, err := lockEmail(ctx, tx, user.Email)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
	}

	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM users WHERE LOWER(email) = $1
	)`, key).Scan(&taken); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
	}
	if taken {
		return errors.New(errors.ErrCodeConflict, "Email already in use")
	}

	if _, err := tx.Exec(ctx, query,
		user.ID,
		user.TenantID,
		user.Email,
		user.PasswordHash,
		user.Name,
		string(user.Role),
		user.AvatarURL,
		string(user.Status),
		user.LastLoginAt,
		user.CreatedAt,
		user.UpdatedAt,
	); err != nil {
		var pe *pgconn.PgError
		if stderrors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "users_one_owner_per_tenant" {
			return errors.New(errors.ErrCodeConflict, "Tenant already has an owner")
		}
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to create user")
	}

	return tx.Commit(ctx)
}

// FindByID finds a user by ID. The NULL platform tenant comes back as "".
func (r *UserRepository) FindByID(ctx context.Context, id string) (*entity.User, error) {
	query := `
		SELECT id, COALESCE(tenant_id::text, ''), email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE id = $1
	`

	user, err := r.scanUser(r.db.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeUserNotFound, "user not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find user")
	}

	return user, nil
}

// FindOwnerByTenant finds the tenant's owner, inactive included: an inactive
// owner still occupies the seat. No owner → typed not-found.
func (r *UserRepository) FindOwnerByTenant(ctx context.Context, tenantID string) (*entity.User, error) {
	query := `
		SELECT id, tenant_id, email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE tenant_id = $1 AND role = 'owner'
		LIMIT 1
	`

	u, err := r.scanUser(r.db.Pool.QueryRow(ctx, query, tenantID))
	if err == pgx.ErrNoRows {
		return nil, errors.New(errors.ErrCodeUserNotFound, "Owner not found")
	}
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find owner")
	}

	return u, nil
}

// FindByEmail finds a user by email (across all tenants). Legacy duplicates
// resolve deterministically to the platform identity (NULL tenant first).
func (r *UserRepository) FindByEmail(ctx context.Context, email string) (*entity.User, error) {
	query := `
		SELECT id, COALESCE(tenant_id::text, ''), email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER($1)
		ORDER BY users.tenant_id NULLS FIRST, users.created_at ASC
		LIMIT 1
	`

	user, err := r.scanUser(r.db.Pool.QueryRow(ctx, query, strings.TrimSpace(email)))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeUserNotFound, "user not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find user")
	}

	return user, nil
}

// FindByTenantAndEmail finds a user by tenant ID and email
func (r *UserRepository) FindByTenantAndEmail(ctx context.Context, tenantID, email string) (*entity.User, error) {
	query := `
		SELECT id, tenant_id, email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE tenant_id = $1 AND email = $2
	`

	user, err := r.scanUser(r.db.Pool.QueryRow(ctx, query, tenantID, email))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, errors.New(errors.ErrCodeUserNotFound, "user not found")
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to find user")
	}

	return user, nil
}

// FindByTenant finds users for a tenant with pagination
func (r *UserRepository) FindByTenant(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.User, int64, error) {
	// Count total
	var total int64
	if err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM users WHERE tenant_id = $1",
		tenantID,
	).Scan(&total); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count users")
	}

	// Get users
	query := fmt.Sprintf(`
		SELECT id, tenant_id, email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE tenant_id = $1
		ORDER BY %s %s
		LIMIT $2 OFFSET $3
	`, sanitizeUserColumn(params.SortBy), sanitizeDirection(params.SortDir))

	rows, err := r.db.Pool.Query(ctx, query, tenantID, params.Limit(), params.Offset())
	if err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to query users")
	}
	defer rows.Close()

	var users []*entity.User
	for rows.Next() {
		user, err := r.scanUserFromRows(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}

	return users, total, nil
}

// Update updates the profile fields of a user. Compatibility wrapper over
// UpdateProfile: it never writes credentials, email, status or last login.
func (r *UserRepository) Update(ctx context.Context, user *entity.User) error {
	return r.UpdateProfile(ctx, user.ID, user.TenantID, &user.Name, &user.Role, user.AvatarURL)
}

// UpdateProfile updates only the supplied profile fields (nil leaves a field
// unchanged). tenant_id in the WHERE is defense-in-depth (INV-001): even if a
// caller skips the service ownership check, an admin of tenant A cannot mutate
// a user of tenant B.
func (r *UserRepository) UpdateProfile(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string) error {
	return r.UpdateProfileWithStatus(ctx, id, tenantID, name, role, avatarURL, nil)
}

// UpdateProfileWithStatus writes only supplied columns in one tenant-scoped statement.
func (r *UserRepository) UpdateProfileWithStatus(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string, status *entity.UserStatus) error {
	args := []any{id, tenantID}
	fields := []string{"updated_at = now()"}
	set := func(column string, value string) {
		args = append(args, value)
		fields = append(fields, fmt.Sprintf("%s = $%d", column, len(args)))
	}
	if name != nil {
		set("name", *name)
	}
	if role != nil {
		set("role", string(*role))
	}
	if avatarURL != nil {
		set("avatar_url", *avatarURL)
	}
	if status != nil {
		set("status", string(*status))
	}

	result, err := r.db.Pool.Exec(ctx, `UPDATE users SET `+strings.Join(fields, ", ")+`
		WHERE id = $1 AND tenant_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid`, args...)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update user")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	return nil
}

// UpdatePassword updates only the password hash, scoped to the tenant
// (INV-001 defense-in-depth).
func (r *UserRepository) UpdatePassword(ctx context.Context, id, tenantID, passwordHash string) error {
	result, err := r.db.Pool.Exec(ctx, `
		UPDATE users SET password_hash = $3, updated_at = now()
		WHERE id = $1 AND tenant_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
	`, id, tenantID, passwordHash)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update password")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	return nil
}

// UpdateProfileNameEmail serializes email changes with creates and other updates.
func (r *UserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error {
	if tenantID == "" {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update profile")
	}
	defer tx.Rollback(ctx)

	key, err := lockEmail(ctx, tx, email)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to lock email")
	}
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM users WHERE LOWER(email) = $1 AND id <> $2
	)`, key, id).Scan(&taken); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to check email")
	}
	if taken {
		return errors.New(errors.ErrCodeConflict, "Email already in use")
	}

	result, err := tx.Exec(ctx, `
		UPDATE users SET name = $3, email = $4, updated_at = now()
		WHERE id = $1 AND tenant_id = $2
	`, id, tenantID, name, key)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update profile")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	if err := tx.Commit(ctx); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to commit profile update")
	}
	return nil
}

// UpdateStatus updates only the status, scoped to the tenant (INV-001
// defense-in-depth).
func (r *UserRepository) UpdateStatus(ctx context.Context, id, tenantID string, status entity.UserStatus) error {
	return r.UpdateProfileWithStatus(ctx, id, tenantID, nil, nil, nil, &status)
}

// UpdateLastLogin updates only the last login timestamp of a user by ID.
func (r *UserRepository) UpdateLastLogin(ctx context.Context, id string, lastLoginAt time.Time) error {
	result, err := r.db.Pool.Exec(ctx, `
		UPDATE users SET last_login_at = $2, updated_at = now()
		WHERE id = $1
	`, id, lastLoginAt)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update last login")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	return nil
}

// Delete deletes a user, scoped to the tenant (INV-001 defense-in-depth): a
// missing tenant match deletes nothing and reports not-found.
func (r *UserRepository) Delete(ctx context.Context, id, tenantID string) error {
	result, err := r.db.Pool.Exec(ctx, "DELETE FROM users WHERE id = $1 AND tenant_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid", id, tenantID)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to delete user")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	return nil
}

// CountByTenant counts users for a tenant
func (r *UserRepository) CountByTenant(ctx context.Context, tenantID string) (int64, error) {
	var count int64
	err := r.db.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM users WHERE tenant_id = $1",
		tenantID,
	).Scan(&count)

	if err != nil {
		return 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count users")
	}

	return count, nil
}

// Helper methods

func (r *UserRepository) scanUser(row pgx.Row) (*entity.User, error) {
	var u entity.User
	var role, status string
	var avatarURL *string

	err := row.Scan(
		&u.ID, &u.TenantID, &u.Email, &u.PasswordHash, &u.Name, &role, &avatarURL,
		&status, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	u.Role = entity.UserRole(role)
	u.Status = entity.UserStatus(status)
	u.AvatarURL = avatarURL

	return &u, nil
}

func (r *UserRepository) scanUserFromRows(rows pgx.Rows) (*entity.User, error) {
	var u entity.User
	var role, status string
	var avatarURL *string

	err := rows.Scan(
		&u.ID, &u.TenantID, &u.Email, &u.PasswordHash, &u.Name, &role, &avatarURL,
		&status, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to scan user")
	}

	u.Role = entity.UserRole(role)
	u.Status = entity.UserStatus(status)
	u.AvatarURL = avatarURL

	return &u, nil
}

func sanitizeUserColumn(col string) string {
	allowed := map[string]bool{
		"created_at": true,
		"updated_at": true,
		"email":      true,
		"name":       true,
		"role":       true,
		"status":     true,
	}
	if allowed[col] {
		return col
	}
	return "created_at"
}

// FindAvailableAgents finds available agents for a channel
func (r *UserRepository) FindAvailableAgents(ctx context.Context, tenantID, channelID string) ([]*entity.User, error) {
	// Find agents that are active and part of this tenant
	// In a full implementation, this would also check:
	// - Agent's assigned channels
	// - Agent's working hours
	// - Agent's current workload
	// - Agent's online status
	query := `
		SELECT id, tenant_id, email, password_hash, name, role, avatar_url,
		       status, last_login_at, created_at, updated_at
		FROM users
		WHERE tenant_id = $1
		  AND status = 'active'
		  AND role IN ('agent', 'admin')
		ORDER BY created_at ASC
	`

	rows, err := r.db.Pool.Query(ctx, query, tenantID)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to query available agents")
	}
	defer rows.Close()

	var users []*entity.User
	for rows.Next() {
		user, err := r.scanUserFromRows(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}

	return users, nil
}
