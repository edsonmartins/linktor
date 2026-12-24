package database

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestFindMessageConversationID(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE messages (id text PRIMARY KEY, conversation_id text NOT NULL)`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO pg_temp.messages VALUES ('m','c')`)
	require.NoError(t, err)
	repo := NewMessageRepository(&PostgresDB{Pool: pool})
	id, err := repo.FindMessageConversationID(ctx, "m")
	require.NoError(t, err)
	require.Equal(t, "c", id)
	_, err = repo.FindMessageConversationID(ctx, "missing")
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrCodeMessageNotFound, appErr.Code)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repo.FindMessageConversationID(canceled, "m")
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrCodeInternal, appErr.Code)
}
