package database

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// emailLockKey is the normalized key used for email comparisons and the
// per-email advisory lock. It is never persisted: stored emails keep the value
// the caller supplied.
func emailLockKey(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// lockEmail takes the transaction-scoped advisory lock for an email and returns
// its normalized key. Every email collision decision must run while holding it,
// so concurrent creates and seeds serialize instead of both observing "no
// match".
func lockEmail(ctx context.Context, tx pgx.Tx, email string) (string, error) {
	key := emailLockKey(email)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		return "", err
	}
	return key, nil
}
