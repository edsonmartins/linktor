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
