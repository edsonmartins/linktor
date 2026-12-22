package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/infrastructure/nats"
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
