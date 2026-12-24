package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
)

type deadLetterPublisher struct {
	updates []*nats.StatusUpdate
	err     error
}

func (p *deadLetterPublisher) PublishStatusUpdate(_ context.Context, s *nats.StatusUpdate) error {
	p.updates = append(p.updates, s)
	return p.err
}

func deadLetterOf(t *testing.T, consumer string) *nats.DLQMessage {
	t.Helper()
	data, err := json.Marshal(&nats.OutboundMessage{ID: "msg-1", ChannelType: "whatsapp", ContentType: "text"})
	if err != nil {
		t.Fatal(err)
	}
	return &nats.DLQMessage{Consumer: consumer, Data: data}
}

func TestHandleDeadLetter_MarksMessageFailed(t *testing.T) {
	pub := &deadLetterPublisher{}
	w := &Worker{publisher: pub}

	if err := w.HandleDeadLetter(context.Background(), deadLetterOf(t, "outbound-whatsapp")); err != nil {
		t.Fatal(err)
	}
	if len(pub.updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(pub.updates))
	}
	got := pub.updates[0]
	if got.MessageID != "msg-1" || got.Status != "failed" || got.ErrorMessage == "" {
		t.Fatalf("unexpected update: %+v", got)
	}
}

func TestHandleDeadLetter_IgnoresOtherConsumersAndGarbage(t *testing.T) {
	pub := &deadLetterPublisher{}
	w := &Worker{publisher: pub}

	for _, dead := range []*nats.DLQMessage{
		deadLetterOf(t, "inbound-processor"),
		{Consumer: "outbound-whatsapp", Data: []byte("not json")},
	} {
		if err := w.HandleDeadLetter(context.Background(), dead); err != nil {
			t.Fatal(err)
		}
	}
	if len(pub.updates) != 0 {
		t.Fatalf("expected no updates, got %d", len(pub.updates))
	}
}

func TestHandleDeadLetter_PublishErrorIsRetried(t *testing.T) {
	w := &Worker{publisher: &deadLetterPublisher{err: errors.New("nats down")}}

	if err := w.HandleDeadLetter(context.Background(), deadLetterOf(t, "outbound-whatsapp")); err == nil {
		t.Fatal("expected the publish error so the observer retries")
	}
}

func deadLetterOfCampaignRecipient(t *testing.T, recipientID string) *nats.DLQMessage {
	t.Helper()
	data, err := json.Marshal(&nats.OutboundMessage{
		ID:          "msg-1",
		ChannelType: "whatsapp",
		ContentType: "text",
		Metadata:    map[string]string{"campaign_recipient_id": recipientID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &nats.DLQMessage{Consumer: "outbound-whatsapp", Data: data}
}

type deadLetterCampaignRepo struct {
	repository.CampaignRepository
	err error
}

func (r *deadLetterCampaignRepo) UpdateRecipientStatus(_ context.Context, _ string, _ entity.RecipientStatus, _, _ string) error {
	return r.err
}

func TestHandleDeadLetter_CampaignRecipientUpdateErrorIsRetried(t *testing.T) {
	boom := errors.New("db down")
	w := &Worker{campaignRepo: &deadLetterCampaignRepo{err: boom}}

	err := w.HandleDeadLetter(context.Background(), deadLetterOfCampaignRecipient(t, "rcpt-1"))
	if !errors.Is(err, boom) {
		t.Fatalf("expected the recipient update error so the observer retries, got %v", err)
	}
}

func TestHandleDeadLetter_CampaignRecipientMarkedFailed(t *testing.T) {
	repo := testutil.NewMockCampaignRepository()
	repo.Recipients["rcpt-1"] = &entity.CampaignRecipient{ID: "rcpt-1", CampaignID: "camp-1"}
	w := &Worker{campaignRepo: repo}

	if err := w.HandleDeadLetter(context.Background(), deadLetterOfCampaignRecipient(t, "rcpt-1")); err != nil {
		t.Fatal(err)
	}
	rcpt := repo.Recipients["rcpt-1"]
	if rcpt.Status != entity.RecipientFailed || rcpt.ErrorReason == "" {
		t.Fatalf("expected recipient marked failed with reason, got %+v", rcpt)
	}
}

func deadLetterOfAttachments(t *testing.T, ids ...string) *nats.DLQMessage {
	t.Helper()
	raw := &nats.OutboundMessage{
		ID: "msg-1", ChannelType: "whatsapp", ContentType: "text", Metadata: map[string]string{},
	}
	for _, id := range ids {
		raw.Attachments = append(raw.Attachments, nats.AttachmentData{
			ID: id, Type: "image", URL: "https://cdn/" + id + ".png",
			Filename: "f" + id + ".png", MimeType: "image/png", SizeBytes: 10,
		})
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &nats.DLQMessage{Consumer: "outbound-whatsapp", Data: data}
}

func TestHandleDeadLetter_MarksPendingAttachmentsFailed(t *testing.T) {
	pub := &deadLetterPublisher{}
	tracker := newFakeAttachmentTracker("a", "b")
	tracker.records["a"].Status = "sent"
	tracker.records["a"].ExternalID = "ext-a"
	w := &Worker{publisher: pub, tracker: tracker}

	if err := w.HandleDeadLetter(context.Background(), deadLetterOfAttachments(t, "a", "b")); err != nil {
		t.Fatal(err)
	}
	if tracker.records["a"].Status != "sent" || tracker.records["a"].ExternalID != "ext-a" {
		t.Fatalf("sent attachment must be preserved: %+v", tracker.records["a"])
	}
	if tracker.records["b"].Status != "failed" || tracker.records["b"].Error == "" {
		t.Fatalf("pending attachment must be failed with reason: %+v", tracker.records["b"])
	}
	if len(tracker.failed) != 1 || len(tracker.failed[0].ids) != 1 || tracker.failed[0].ids[0] != "b" {
		t.Fatalf("expected only pending attachment marked failed, got %+v", tracker.failed)
	}
	if len(pub.updates) != 1 || pub.updates[0].Status != "failed" {
		t.Fatalf("unexpected publisher updates: %+v", pub.updates)
	}
}

func TestHandleDeadLetter_TrackerErrorIsRetried(t *testing.T) {
	pub := &deadLetterPublisher{}
	tracker := newFakeAttachmentTracker("a")
	tracker.failFailedErr = errors.New("db down")
	w := &Worker{publisher: pub, tracker: tracker}

	if err := w.HandleDeadLetter(context.Background(), deadLetterOfAttachments(t, "a")); err == nil {
		t.Fatal("expected tracker error so the DLQ observer retries")
	}
	if len(pub.updates) != 0 {
		t.Fatalf("status must not be published before attachments are marked failed: %+v", pub.updates)
	}
}
