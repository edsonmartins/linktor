//go:build integration

package database

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func newGooseProvider(t *testing.T, db *PostgresDB) *goose.Provider {
	t.Helper()
	sqlDB, err := sql.Open("pgx", db.dsn)
	if err != nil {
		t.Fatalf("open sql.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("migrations fs: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub,
		goose.WithGoMigrations(baselineMigration()))
	if err != nil {
		t.Fatalf("goose provider: %v", err)
	}
	return provider
}

func TestMigration00022_BackfillsPositionDeterministically(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if _, err := db.Pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}

	provider := newGooseProvider(t, db)
	if _, err := provider.UpTo(ctx, 20); err != nil {
		t.Fatalf("up to 20: %v", err)
	}

	convID := seedConversation(t, ctx, db)
	msgID := uuid.New().String()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO messages (id, conversation_id, sender_type, content_type, content, status, created_at)
		 VALUES ($1, $2, 'contact', 'image', '', 'delivered', $3)`,
		msgID, convID, time.Now().UTC()); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	tie := base.Add(time.Minute)
	legacy := []struct {
		id string
		at time.Time
	}{
		{"00000000-0000-0000-0000-000000000002", tie},                 // 0 (tie, menor id)
		{"00000000-0000-0000-0000-000000000003", tie},                 // 1 (tie)
		{"00000000-0000-0000-0000-000000000001", base.Add(time.Hour)}, // 2 (created_at maior)
	}
	for _, row := range legacy {
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO message_attachments (id, message_id, type, url, created_at)
			 VALUES ($1, $2, 'image', 'https://cdn.example/x.png', $3)`,
			row.id, msgID, row.at); err != nil {
			t.Fatalf("seed legacy attachment: %v", err)
		}
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	// Legados são lidos pelo repositório (size_bytes NULL vira 0; ordem por
	// position/created_at/id).
	repo := NewMessageRepository(db)
	got, err := repo.FindAttachmentsByMessage(ctx, msgID)
	if err != nil {
		t.Fatalf("find legacy attachments via repo: %v", err)
	}

	wantIDs := []string{
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000001",
	}
	if len(got) != len(wantIDs) {
		t.Fatalf("got %d rows, want %d", len(got), len(wantIDs))
	}
	for i := range wantIDs {
		a := got[i]
		if a.ID != wantIDs[i] || a.Position != i || a.DeliveryStatus != "pending" {
			t.Fatalf("row %d = (id=%s pos=%d status=%s), want (%s,%d,pending)",
				i, a.ID, a.Position, a.DeliveryStatus, wantIDs[i], i)
		}
		if a.SizeBytes != 0 {
			t.Fatalf("legacy NULL size_bytes must scan as 0, got %d", a.SizeBytes)
		}
	}
}
