package service

import (
	"context"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func newTestAuthService() (*AuthService, *testutil.MockUserRepository) {
	userRepo := testutil.NewMockUserRepository()
	cfg := &config.JWTConfig{
		Secret:          "test-secret-key-for-jwt-signing",
		AccessTokenTTL:  15,  // 15 minutes
		RefreshTokenTTL: 168, // 7 days in hours
		Issuer:          "linktor-test",
	}
	return NewAuthService(userRepo, cfg, activeTenants("tenant-1")), userRepo
}

// activeTenants returns a tenant mock pre-populated with active tenants.
func activeTenants(ids ...string) *testutil.MockTenantRepository {
	r := testutil.NewMockTenantRepository()
	for _, id := range ids {
		r.Tenants[id] = &entity.Tenant{ID: id, Status: entity.TenantStatusActive}
	}
	return r
}

func createTestUser(t *testing.T, tenantID, email, password string) *entity.User {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	now := time.Now()
	return &entity.User{
		ID:           "user-1",
		TenantID:     tenantID,
		Email:        email,
		PasswordHash: string(hash),
		Name:         "Test User",
		Role:         entity.UserRoleAdmin,
		Status:       entity.UserStatusActive,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

func TestTenantAuth(t *testing.T) {
	ctx := t.Context()
	users := testutil.NewMockUserRepository()
	u := createTestUser(t, "tenant-1", "a@test.org", "password123")
	users.Users[u.ID] = u
	tenants := activeTenants(u.TenantID)
	svc := NewAuthService(users, &config.JWTConfig{Secret: "test-secret", Issuer: "track-c", AccessTokenTTL: 15, RefreshTokenTTL: 24}, tenants)
	login := func() (*LoginResult, error) { return svc.Login(ctx, u.Email, "password123") }
	first, err := login()
	require.NoError(t, err)
	before := *u
	for _, status := range []entity.TenantStatus{"suspended", "cancelled"} {
		tenants.Tenants[u.TenantID].Status = status
		got, e := login()
		require.Nil(t, got)
		require.Error(t, e)
		require.Equal(t, errors.ErrCodeForbidden, errors.GetAppError(e).Code)
		require.Equal(t, 403, errors.GetAppError(e).StatusCode)
		require.Equal(t, "Tenant is inactive", errors.GetAppError(e).Message)
		tok, e := svc.RefreshToken(ctx, first.RefreshToken)
		require.Nil(t, tok)
		require.Error(t, e)
		require.Equal(t, 403, errors.GetAppError(e).StatusCode)
		require.Equal(t, errors.ErrCodeForbidden, errors.GetAppError(e).Code)
		require.Equal(t, before, *users.Users[u.ID])
		_, e = svc.ValidateAccessToken(first.AccessToken)
		require.NoError(t, e)
	}
	tenants.ReturnError = errors.Internal("db")
	_, err = svc.Login(ctx, u.Email, "wrong")
	require.Equal(t, errors.ErrCodeInvalidCredentials, errors.GetAppError(err).Code)
	_, err = svc.RefreshToken(ctx, "bad")
	require.Equal(t, errors.ErrCodeTokenInvalid, errors.GetAppError(err).Code)
	_, err = login()
	require.Equal(t, 500, errors.GetAppError(err).StatusCode)
	tenants.ReturnError = errors.New(errors.ErrCodeTenantNotFound, "missing")
	_, err = login()
	require.Equal(t, 403, errors.GetAppError(err).StatusCode)
	_, err = svc.RefreshToken(ctx, first.RefreshToken)
	require.Equal(t, 403, errors.GetAppError(err).StatusCode)
	tenants.ReturnError = nil
	tenants.Tenants[u.TenantID].Status = "active"
	_, err = svc.RefreshToken(ctx, first.RefreshToken)
	require.NoError(t, err)
	_, err = login()
	require.NoError(t, err)
	tenants.ReturnError = errors.Internal("must not consult")
	root := createTestUser(t, "", "root@test.org", "password123")
	root.ID, root.Role = "root", entity.UserRoleSuperAdmin
	users.Users[root.ID] = root
	result, err := svc.Login(ctx, root.Email, "password123")
	require.NoError(t, err)
	_, err = svc.RefreshToken(ctx, result.RefreshToken)
	require.NoError(t, err)
}

func TestAuthService_Login(t *testing.T) {
	t.Run("successful login", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		result, err := svc.Login(context.Background(), "admin@test.com", "password123")

		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, user.ID, result.User.ID)
		assert.NotEmpty(t, result.AccessToken)
		assert.NotEmpty(t, result.RefreshToken)
		assert.Equal(t, int64(15*60), result.ExpiresIn)
		assert.NotNil(t, userRepo.Users[user.ID].LastLoginAt)
	})

	t.Run("wrong email", func(t *testing.T) {
		svc, _ := newTestAuthService()

		result, err := svc.Login(context.Background(), "nonexistent@test.com", "password123")

		assert.Nil(t, result)
		require.Error(t, err)
		appErr := errors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, errors.ErrCodeInvalidCredentials, appErr.Code)
	})

	t.Run("wrong password", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		result, err := svc.Login(context.Background(), "admin@test.com", "wrongpassword")

		assert.Nil(t, result)
		require.Error(t, err)
		appErr := errors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, errors.ErrCodeInvalidCredentials, appErr.Code)
	})

	t.Run("inactive user", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		user.Status = entity.UserStatusInactive
		userRepo.Users[user.ID] = user

		result, err := svc.Login(context.Background(), "admin@test.com", "password123")

		assert.Nil(t, result)
		require.Error(t, err)
		appErr := errors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, errors.ErrCodeInvalidCredentials, appErr.Code)
	})
}

func TestAuthService_RefreshToken(t *testing.T) {
	t.Run("successful refresh", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		// Login to get a valid refresh token
		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		// Refresh
		result, err := svc.RefreshToken(context.Background(), loginResult.RefreshToken)

		require.NoError(t, err)
		require.NotNil(t, result)
		assert.NotEmpty(t, result.AccessToken)
		assert.NotEmpty(t, result.RefreshToken)
		assert.Equal(t, int64(15*60), result.ExpiresIn)
	})

	t.Run("invalid token", func(t *testing.T) {
		svc, _ := newTestAuthService()

		result, err := svc.RefreshToken(context.Background(), "invalid-token")

		assert.Nil(t, result)
		require.Error(t, err)
	})

	t.Run("user not found", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		// Delete user after getting token
		delete(userRepo.Users, user.ID)

		result, err := svc.RefreshToken(context.Background(), loginResult.RefreshToken)

		assert.Nil(t, result)
		require.Error(t, err)
	})

	t.Run("inactive user on refresh", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		// Deactivate user after getting token
		user.Status = entity.UserStatusInactive

		result, err := svc.RefreshToken(context.Background(), loginResult.RefreshToken)

		assert.Nil(t, result)
		require.Error(t, err)
	})
}

func TestAuthService_ValidateAccessToken(t *testing.T) {
	t.Run("valid token", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		claims, err := svc.ValidateAccessToken(loginResult.AccessToken)

		require.NoError(t, err)
		assert.Equal(t, "tenant-1", claims.TenantID)
		assert.Equal(t, "user-1", claims.UserID)
		assert.Equal(t, "admin@test.com", claims.Email)
		assert.Equal(t, "admin", claims.Role)
	})

	t.Run("invalid token", func(t *testing.T) {
		svc, _ := newTestAuthService()

		claims, err := svc.ValidateAccessToken("invalid-token")

		assert.Nil(t, claims)
		require.Error(t, err)
	})

	t.Run("token with wrong secret", func(t *testing.T) {
		svc1, userRepo1 := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo1.Users[user.ID] = user

		loginResult, err := svc1.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		// Create another service with different secret
		svc2 := NewAuthService(testutil.NewMockUserRepository(), &config.JWTConfig{
			Secret:          "different-secret",
			AccessTokenTTL:  15,
			RefreshTokenTTL: 168,
			Issuer:          "linktor-test",
		}, activeTenants("tenant-1"))

		claims, err := svc2.ValidateAccessToken(loginResult.AccessToken)

		assert.Nil(t, claims)
		require.Error(t, err)
	})
}

// TestAuthService_TokenTypeConfusion asserts access and refresh tokens are not
// interchangeable: a refresh token must be rejected as an API credential and an
// access token must be rejected at the refresh endpoint.
func TestAuthService_TokenTypeConfusion(t *testing.T) {
	t.Run("refresh token rejected as access token", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		claims, err := svc.ValidateAccessToken(loginResult.RefreshToken)
		assert.Nil(t, claims)
		require.Error(t, err)
	})

	t.Run("access token rejected at refresh", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		result, err := svc.RefreshToken(context.Background(), loginResult.AccessToken)
		assert.Nil(t, result)
		require.Error(t, err)
	})

	t.Run("access token carries typ=access", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		loginResult, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		claims, err := svc.ValidateAccessToken(loginResult.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, tokenTypeAccess, claims.Type)
	})
}

// TestAuthService_RejectsNonHMACAlg ensures a token forged with the "none"
// algorithm (alg confusion) is rejected on parse.
func TestAuthService_RejectsNonHMACAlg(t *testing.T) {
	svc, _ := newTestAuthService()

	claims := &TokenClaims{
		UserID: "user-1",
		Type:   tokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	tokenStr, err := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)

	got, err := svc.ValidateAccessToken(tokenStr)
	assert.Nil(t, got)
	require.Error(t, err)
}

func TestAuthService_ChangePassword(t *testing.T) {
	t.Run("successful change", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		err := svc.ChangePassword(context.Background(), "user-1", "password123", "newpassword456")

		require.NoError(t, err)
		// Verify new password works
		updatedUser := userRepo.Users["user-1"]
		err = bcrypt.CompareHashAndPassword([]byte(updatedUser.PasswordHash), []byte("newpassword456"))
		assert.NoError(t, err)
	})

	t.Run("wrong current password", func(t *testing.T) {
		svc, userRepo := newTestAuthService()
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		userRepo.Users[user.ID] = user

		err := svc.ChangePassword(context.Background(), "user-1", "wrongpassword", "newpassword456")

		require.Error(t, err)
		appErr := errors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, errors.ErrCodeInvalidCredentials, appErr.Code)
	})

	t.Run("user not found", func(t *testing.T) {
		svc, _ := newTestAuthService()

		err := svc.ChangePassword(context.Background(), "nonexistent", "password123", "newpassword456")

		require.Error(t, err)
	})
}

// writeRecordingUserRepo records which repository write method the service uses.
type writeRecordingUserRepo struct {
	*testutil.MockUserRepository
	updates, profileUpdates, passwordUpdates, statusUpdates, lastLogins int
}

func (r *writeRecordingUserRepo) Update(ctx context.Context, user *entity.User) error {
	r.updates++
	return r.MockUserRepository.Update(ctx, user)
}

func (r *writeRecordingUserRepo) UpdateProfile(ctx context.Context, id, tenantID string, name *string, role *entity.UserRole, avatarURL *string) error {
	r.profileUpdates++
	return r.MockUserRepository.UpdateProfile(ctx, id, tenantID, name, role, avatarURL)
}

func (r *writeRecordingUserRepo) UpdatePassword(ctx context.Context, id, tenantID, passwordHash string) error {
	r.passwordUpdates++
	return r.MockUserRepository.UpdatePassword(ctx, id, tenantID, passwordHash)
}

func (r *writeRecordingUserRepo) UpdateStatus(ctx context.Context, id, tenantID string, status entity.UserStatus) error {
	r.statusUpdates++
	return r.MockUserRepository.UpdateStatus(ctx, id, tenantID, status)
}

func (r *writeRecordingUserRepo) UpdateLastLogin(ctx context.Context, id string, lastLoginAt time.Time) error {
	r.lastLogins++
	return r.MockUserRepository.UpdateLastLogin(ctx, id, lastLoginAt)
}

func TestAuthService_FieldSpecificWrites(t *testing.T) {
	cfg := &config.JWTConfig{
		Secret:          "test-secret-key-for-jwt-signing",
		AccessTokenTTL:  15,
		RefreshTokenTTL: 168,
		Issuer:          "linktor-test",
	}

	t.Run("login updates only last login", func(t *testing.T) {
		base := testutil.NewMockUserRepository()
		repo := &writeRecordingUserRepo{MockUserRepository: base}
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		base.Users[user.ID] = user
		svc := NewAuthService(repo, cfg, activeTenants("tenant-1"))

		_, err := svc.Login(context.Background(), "admin@test.com", "password123")
		require.NoError(t, err)

		assert.Equal(t, 1, repo.lastLogins)
		assert.Zero(t, repo.updates)
		assert.Zero(t, repo.profileUpdates)
		assert.Zero(t, repo.passwordUpdates)
		assert.Zero(t, repo.statusUpdates)
		stored := base.Users[user.ID]
		require.NotNil(t, stored.LastLoginAt)
		assert.Equal(t, user.PasswordHash, stored.PasswordHash)
		assert.Equal(t, entity.UserStatusActive, stored.Status)
		assert.Equal(t, user.Name, stored.Name)
		assert.Equal(t, user.Email, stored.Email)
	})

	t.Run("change password updates only hash", func(t *testing.T) {
		base := testutil.NewMockUserRepository()
		repo := &writeRecordingUserRepo{MockUserRepository: base}
		user := createTestUser(t, "tenant-1", "admin@test.com", "password123")
		base.Users[user.ID] = user
		svc := NewAuthService(repo, cfg, activeTenants("tenant-1"))

		require.NoError(t, svc.ChangePassword(context.Background(), "user-1", "password123", "newpassword456"))

		assert.Equal(t, 1, repo.passwordUpdates)
		assert.Zero(t, repo.updates)
		assert.Zero(t, repo.profileUpdates)
		assert.Zero(t, repo.statusUpdates)
		assert.Zero(t, repo.lastLogins)
		stored := base.Users[user.ID]
		assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("newpassword456")))
		assert.Equal(t, entity.UserStatusActive, stored.Status)
		assert.Equal(t, user.Name, stored.Name)
		assert.Equal(t, user.Email, stored.Email)
		assert.Nil(t, stored.LastLoginAt)
	})
}

func TestHashPassword(t *testing.T) {
	hash, err := HashPassword("testpassword")

	require.NoError(t, err)
	assert.NotEmpty(t, hash)
	assert.NotEqual(t, "testpassword", hash)

	// Verify hash
	err = bcrypt.CompareHashAndPassword([]byte(hash), []byte("testpassword"))
	assert.NoError(t, err)

	// Wrong password doesn't verify
	err = bcrypt.CompareHashAndPassword([]byte(hash), []byte("wrong"))
	assert.Error(t, err)
}
