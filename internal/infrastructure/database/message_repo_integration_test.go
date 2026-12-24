//go:build integration

package database

import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

// seedConversation creates the minimal tenant/channel/contact/conversation graph
// required to insert messages, returning the conversation ID.
func seedConversation(t *testing.T, ctx context.Context, db *PostgresDB) string {
	t.Helper()

	tenantID := uuid.New().String()
	channelID := uuid.New().String()
	contactID := uuid.New().String()
	convID := uuid.New().String()
	slug := "t-" + uuid.New().String()[:8]

	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO tenants (id, name, slug) VALUES ($1, $2, $3)`,
		tenantID, "test", slug); err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO channels (id, tenant_id, name, type) VALUES ($1, $2, $3, $4)`,
		channelID, tenantID, "ch", "whatsapp"); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO contacts (id, tenant_id, name) VALUES ($1, $2, $3)`,
		contactID, tenantID, "contact"); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO conversations (id, tenant_id, channel_id, contact_id) VALUES ($1, $2, $3, $4)`,
		convID, tenantID, channelID, contactID); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	return convID
}

func insertMessage(t *testing.T, ctx context.Context, repo *MessageRepository, convID string, sender entity.SenderType, status entity.MessageStatus, createdAt time.Time) *entity.Message {
	t.Helper()
	m := &entity.Message{
		ID:             uuid.New().String(),
		ConversationID: convID,
		SenderType:     sender,
		ContentType:    entity.ContentTypeText,
		Content:        "hi",
		Metadata:       map[string]string{},
		Status:         status,
		CreatedAt:      createdAt,
	}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("create message: %v", err)
	}
	return m
}

// TestUpdateStatus_DoesNotRegress verifies a stale "sent" event cannot overwrite
// a message already marked "delivered" / "read".
func TestUpdateStatus_DoesNotRegress(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)
	m := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusSent, time.Now())

	// Advance forward: sent -> delivered -> read.
	if err := repo.UpdateStatus(ctx, m.ID, entity.MessageStatusDelivered, ""); err != nil {
		t.Fatalf("to delivered: %v", err)
	}
	if err := repo.UpdateStatus(ctx, m.ID, entity.MessageStatusRead, ""); err != nil {
		t.Fatalf("to read: %v", err)
	}

	// A redelivered "sent" must be a no-op (no error, no regression).
	if err := repo.UpdateStatus(ctx, m.ID, entity.MessageStatusSent, ""); err != nil {
		t.Fatalf("stale sent should be a benign no-op, got: %v", err)
	}

	got, err := repo.FindByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.Status != entity.MessageStatusRead {
		t.Fatalf("status regressed: want read, got %s", got.Status)
	}
}

// TestMarkAsRead_IgnoresOutbound verifies only inbound (contact) messages get
// read receipts; the agent's own outbound messages are left untouched.
func TestMarkAsRead_IgnoresOutbound(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)

	base := time.Now().Add(-time.Hour)
	inbound := insertMessage(t, ctx, repo, convID, entity.SenderTypeContact, entity.MessageStatusDelivered, base)
	outbound := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusDelivered, base.Add(time.Minute))

	if err := repo.MarkAsRead(ctx, convID, outbound.ID); err != nil {
		t.Fatalf("mark as read: %v", err)
	}

	gotIn, _ := repo.FindByID(ctx, inbound.ID)
	if gotIn.Status != entity.MessageStatusRead {
		t.Fatalf("inbound message should be read, got %s", gotIn.Status)
	}
	gotOut, _ := repo.FindByID(ctx, outbound.ID)
	if gotOut.Status == entity.MessageStatusRead {
		t.Fatalf("outbound message must NOT be marked read (corrupts delivery metrics)")
	}
}

// TestFindByTenant_FilteredTotalMatchesFilter verifies the paginated total honors
// the status filter (COUNT applies the same predicate as the page query).
func TestFindByTenant_FilteredTotalMatchesFilter(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Seed one tenant with 3 conversations: 2 open, 1 resolved.
	tenantID := uuid.New().String()
	channelID := uuid.New().String()
	contactID := uuid.New().String()
	slug := "t-" + uuid.New().String()[:8]
	if _, err := db.Pool.Exec(ctx, `INSERT INTO tenants (id, name, slug) VALUES ($1,$2,$3)`, tenantID, "t", slug); err != nil {
		t.Fatalf("tenant: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO channels (id, tenant_id, name, type) VALUES ($1,$2,$3,$4)`, channelID, tenantID, "c", "whatsapp"); err != nil {
		t.Fatalf("channel: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO contacts (id, tenant_id, name) VALUES ($1,$2,$3)`, contactID, tenantID, "x"); err != nil {
		t.Fatalf("contact: %v", err)
	}
	for _, st := range []string{"open", "open", "resolved"} {
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO conversations (id, tenant_id, channel_id, contact_id, status) VALUES ($1,$2,$3,$4,$5)`,
			uuid.New().String(), tenantID, channelID, contactID, st); err != nil {
			t.Fatalf("conversation: %v", err)
		}
	}

	repo := NewConversationRepository(db)
	params := NewListParams()
	params.Filters["status"] = "open"

	convs, total, err := repo.FindByTenant(ctx, tenantID, params)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if total != 2 {
		t.Fatalf("filtered total should be 2 (open only), got %d", total)
	}
	if len(convs) != 2 {
		t.Fatalf("page should hold 2 open conversations, got %d", len(convs))
	}
}

// TestCreate_DedupsByExternalID verifies a redelivered inbound message (same
// external_id on the same conversation) is dropped atomically with a conflict,
// while outbound messages (NULL external_id) are never blocked.
func TestCreate_DedupsByExternalID(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)

	mk := func(ext string) *entity.Message {
		return &entity.Message{
			ID:             uuid.New().String(),
			ConversationID: convID,
			SenderType:     entity.SenderTypeContact,
			ContentType:    entity.ContentTypeText,
			Content:        "hi",
			Metadata:       map[string]string{},
			Status:         entity.MessageStatusDelivered,
			ExternalID:     ext,
			CreatedAt:      time.Now(),
		}
	}

	// First delivery persists.
	if err := repo.Create(ctx, mk("wamid.ABC")); err != nil {
		t.Fatalf("first create: %v", err)
	}
	// Redelivery with the same external_id conflicts (different row id).
	err = repo.Create(ctx, mk("wamid.ABC"))
	if err == nil {
		t.Fatalf("duplicate external_id should conflict")
	}
	var appErr *apperrors.AppError
	if !stderrors.As(err, &appErr) || appErr.Code != apperrors.ErrCodeConflict {
		t.Fatalf("want conflict, got %v", err)
	}

	// Outbound messages (empty external_id -> NULL) never conflict.
	for i := 0; i < 3; i++ {
		out := mk("")
		out.SenderType = entity.SenderTypeUser
		if err := repo.Create(ctx, out); err != nil {
			t.Fatalf("outbound create %d: %v", i, err)
		}
	}
}

func TestAttachments_PreludeProgressRoundTrip(t *testing.T) {
	ctx := t.Context()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)
	for _, want := range []entity.AttachmentDeliveryProgress{
		{ID: entity.OutboundPreludeID, Status: "sent", ExternalID: "corpo-1"},
		{ID: entity.OutboundPreludeID, Status: "failed", Error: "corpo rejeitado", BlockedReason: "allowlist"},
	} {
		t.Run(want.Status, func(t *testing.T) {
			msg := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())
			att := &entity.MessageAttachment{
				ID: uuid.New().String(), MessageID: msg.ID, Type: "image",
				URL: "https://cdn.example/a.png", CreatedAt: time.Now(),
			}
			if err := repo.CreateAttachment(ctx, att); err != nil {
				t.Fatal(err)
			}
			ids := []string{entity.OutboundPreludeID}
			if want.Status == "sent" {
				err = repo.MarkAttachmentsDelivered(ctx, msg.ID, ids, want.ExternalID)
			} else {
				err = repo.MarkAttachmentsFailed(ctx, msg.ID, ids, want.Error, want.BlockedReason)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Uma gravação posterior não substitui o resultado terminal.
			if err := repo.MarkAttachmentsDelivered(ctx, msg.ID, ids, "duplicado"); err != nil {
				t.Fatal(err)
			}
			reader := NewMessageRepository(db)
			progress, err := reader.AttachmentDeliveryProgress(ctx, msg.ID)
			if err != nil || len(progress) != 2 || progress[0] != want || progress[1].ID != att.ID {
				t.Fatalf("progress = %+v, err = %v, want %+v antes do anexo %s", progress, err, want, att.ID)
			}
			attachments, err := reader.FindAttachmentsByMessage(ctx, msg.ID)
			if err != nil || len(attachments) != 1 || attachments[0].ID != att.ID {
				t.Fatalf("attachments = %+v, err = %v: não deve expor prelude", attachments, err)
			}
		})
	}
}

func TestAttachments_PositionAndDeliveryRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewMessageRepository(db)
	convID := seedConversation(t, ctx, db)
	m := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())

	now := time.Now()
	ids := make([]string, 3)
	for _, pos := range []int{2, 0, 1} {
		id := uuid.New().String()
		ids[pos] = id
		att := &entity.MessageAttachment{
			ID: id, MessageID: m.ID, Type: "image",
			Filename: fmt.Sprintf("f%d.png", pos), MimeType: "image/png",
			SizeBytes: int64(pos+1) * 100,
			URL:       fmt.Sprintf("https://cdn.example/f%d.png", pos),
			Position:  pos, CreatedAt: now,
		}
		if err := repo.CreateAttachment(ctx, att); err != nil {
			t.Fatalf("create attachment %d: %v", pos, err)
		}
	}

	got, err := repo.FindAttachmentsByMessage(ctx, m.ID)
	if err != nil {
		t.Fatalf("find attachments: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d attachments, want 3", len(got))
	}
	for i, a := range got {
		if a.Position != i || a.ID != ids[i] {
			t.Fatalf("attachment %d = (pos=%d id=%s), want (pos=%d id=%s)", i, a.Position, a.ID, i, ids[i])
		}
		if a.DeliveryStatus != "pending" {
			t.Fatalf("attachment %d delivery_status = %q, want pending", i, a.DeliveryStatus)
		}
	}

	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[0]}, "ext-0"); err != nil {
		t.Fatalf("mark delivered: %v", err)
	}
	if err := repo.MarkAttachmentsFailed(ctx, m.ID, []string{ids[1]}, "falha 1", "allowlist"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	progress, err := repo.AttachmentDeliveryProgress(ctx, m.ID)
	if err != nil {
		t.Fatalf("attachment progress: %v", err)
	}
	if len(progress) != 3 {
		t.Fatalf("progress len = %d, want 3", len(progress))
	}
	if progress[0].ID != ids[0] || progress[0].Status != "sent" || progress[0].ExternalID != "ext-0" {
		t.Fatalf("progress[0] = %+v", progress[0])
	}
	if progress[1].ID != ids[1] || progress[1].Status != "failed" || progress[1].Error != "falha 1" || progress[1].BlockedReason != "allowlist" {
		t.Fatalf("progress[1] = %+v", progress[1])
	}
	if progress[2].ID != ids[2] || progress[2].Status != "pending" {
		t.Fatalf("progress[2] = %+v", progress[2])
	}

	// Idempotência: delivered não sobrescreve linha failed; delivered muda pending -> sent.
	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[1]}, "ext-x"); err != nil {
		t.Fatalf("idempotent delivered: %v", err)
	}
	if err := repo.MarkAttachmentsDelivered(ctx, m.ID, []string{ids[2]}, "ext-2"); err != nil {
		t.Fatalf("mark delivered 2: %v", err)
	}

	got, err = repo.FindAttachmentsByMessage(ctx, m.ID)
	if err != nil {
		t.Fatalf("reload attachments: %v", err)
	}
	if got[0].DeliveryStatus != "sent" || got[0].DeliveryExternalID != "ext-0" {
		t.Fatalf("att0 = %+v", got[0])
	}
	if got[1].DeliveryStatus != "failed" || got[1].DeliveryError != "falha 1" || got[1].DeliveryExternalID != "" {
		t.Fatalf("att1 must stay failed with original error: %+v", got[1])
	}
	if got[2].DeliveryStatus != "sent" || got[2].DeliveryExternalID != "ext-2" {
		t.Fatalf("att2 = %+v", got[2])
	}

	reloaded, err := repo.FindByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("find message: %v", err)
	}
	if len(reloaded.Attachments) != 3 || reloaded.Attachments[0].Position != 0 || reloaded.Attachments[1].Position != 1 {
		t.Fatalf("FindByID attachments out of order: %+v", reloaded.Attachments)
	}

	// attachAttachments (listagem) também precisa ler size_bytes NULL como 0.
	legacyMsg := insertMessage(t, ctx, repo, convID, entity.SenderTypeUser, entity.MessageStatusPending, time.Now())
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO message_attachments (id, message_id, type, url, created_at)
		VALUES ($1, $2, 'document', 'https://cdn.example/legacy.pdf', NOW())`,
		uuid.New().String(), legacyMsg.ID); err != nil {
		t.Fatalf("seed legacy null-size attachment: %v", err)
	}
	params := NewListParams()
	page, _, err := repo.FindByConversation(ctx, convID, params)
	if err != nil {
		t.Fatalf("find by conversation: %v", err)
	}
	foundLegacy := false
	for _, msg := range page {
		if msg.ID != legacyMsg.ID {
			continue
		}
		if len(msg.Attachments) != 1 || msg.Attachments[0].SizeBytes != 0 || msg.Attachments[0].DeliveryStatus != "pending" {
			t.Fatalf("attachAttachments legacy read = %+v", msg.Attachments)
		}
		foundLegacy = true
	}
	if !foundLegacy {
		t.Fatalf("legacy message not found in FindByConversation")
	}
}
