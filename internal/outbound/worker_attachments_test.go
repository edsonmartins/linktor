package outbound

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/metrics"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	promtestutil "github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAttachmentMark struct {
	ids   []string
	value string
}

type fakeAttachmentTracker struct {
	order            []string
	records          map[string]*entity.AttachmentDeliveryProgress
	delivered        []fakeAttachmentMark
	failed           []fakeAttachmentMark
	failDeliveredErr error
	failFailedErr    error
	progressErr      error
}

func newFakeAttachmentTracker(ids ...string) *fakeAttachmentTracker {
	f := &fakeAttachmentTracker{
		order:   ids,
		records: make(map[string]*entity.AttachmentDeliveryProgress, len(ids)),
	}
	for _, id := range ids {
		f.records[id] = &entity.AttachmentDeliveryProgress{ID: id, Status: "pending"}
	}
	return f
}

func (f *fakeAttachmentTracker) MarkAttachmentsDelivered(_ context.Context, _ string, ids []string, externalID string) error {
	if f.failDeliveredErr != nil {
		return f.failDeliveredErr
	}
	f.delivered = append(f.delivered, fakeAttachmentMark{ids: ids, value: externalID})
	for _, id := range ids {
		if r, ok := f.records[id]; ok && r.Status == "pending" {
			r.Status = "sent"
			r.ExternalID = externalID
			r.Error = ""
			r.BlockedReason = ""
		}
	}
	return nil
}

func (f *fakeAttachmentTracker) MarkAttachmentsFailed(_ context.Context, _ string, ids []string, errMsg, blockedReason string) error {
	if f.failFailedErr != nil {
		return f.failFailedErr
	}
	f.failed = append(f.failed, fakeAttachmentMark{ids: ids, value: errMsg})
	for _, id := range ids {
		if r, ok := f.records[id]; ok && r.Status == "pending" {
			r.Status = "failed"
			r.Error = errMsg
			r.BlockedReason = blockedReason
		}
	}
	return nil
}

func (f *fakeAttachmentTracker) AttachmentDeliveryProgress(_ context.Context, _ string) ([]entity.AttachmentDeliveryProgress, error) {
	if f.progressErr != nil {
		return nil, f.progressErr
	}
	out := make([]entity.AttachmentDeliveryProgress, 0, len(f.order))
	for _, id := range f.order {
		out = append(out, *f.records[id])
	}
	return out, nil
}

type flakyStatusPublisher struct {
	updates  []*nats.StatusUpdate
	failNext bool
}

func (p *flakyStatusPublisher) PublishStatusUpdate(_ context.Context, s *nats.StatusUpdate) error {
	if p.failNext {
		p.failNext = false
		return errors.New("nats unavailable")
	}
	p.updates = append(p.updates, s)
	return nil
}

func workerForTest(t *testing.T, channelType string, sender Sender, pub StatusPublisher, campaignRepo repository.CampaignRepository) *Worker {
	t.Helper()
	repo := testutil.NewMockChannelRepository()
	ch := entity.NewChannel("tenant-1", entity.ChannelType(channelType), "ch", "")
	ch.ID = "chan-1"
	repo.Channels[ch.ID] = ch
	r := NewResolver(repo)
	r.Register(factoryFunc{t: channelType, s: sender})
	return NewWorker(nil, pub, r, campaignRepo, 0)
}

func attachmentRaw(channelType string, ids ...string) *nats.OutboundMessage {
	raw := &nats.OutboundMessage{
		ID: "msg-1", TenantID: "tenant-1", ChannelID: "chan-1", ChannelType: channelType,
		ConversationID: "conv-1", RecipientID: "5511999999999", ContentType: "text",
		Content: "caption", Metadata: map[string]string{},
	}
	for _, id := range ids {
		raw.Attachments = append(raw.Attachments, nats.AttachmentData{
			ID: id, Type: "image", URL: "https://cdn/" + id + ".png",
			Filename: "f" + id + ".png", MimeType: "image/png", SizeBytes: 10,
		})
	}
	return raw
}

func attachmentIDs(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return ids
}

func adaptiveDelta(channelType, mode string) float64 {
	return promtestutil.ToFloat64(metrics.AdaptiveDelivery.WithLabelValues(channelType, mode))
}

func TestWorker_WhatsAppMultiAttachmentSplitsAndTracksEach(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)
	before := adaptiveDelta("whatsapp", metrics.AdaptiveModeSplit)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp", "a", "b", "c")))
	require.Len(t, calls, 3)
	for i, wantID := range []string{"a", "b", "c"} {
		media, ok := calls[i].Content.(Media)
		require.True(t, ok)
		assert.Equal(t, "https://cdn/"+wantID+".png", media.URL)
		wantCaption := ""
		if i == 0 {
			wantCaption = "caption"
		}
		assert.Equal(t, wantCaption, media.Caption)
	}
	require.Len(t, tracker.delivered, 3)
	assert.Equal(t, []string{"a"}, tracker.delivered[0].ids)
	assert.Equal(t, "p-1", tracker.delivered[0].value)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-1", pub.updates[0].ExternalID)
	assert.Equal(t, float64(1), adaptiveDelta("whatsapp", metrics.AdaptiveModeSplit)-before)
}

func TestWorker_EmailCombinedSendsOneMediaGroup(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "email", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	logs := &captureLogger{}
	w.SetChannelLogger(logs)
	before := adaptiveDelta("email", metrics.AdaptiveModeCombined)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("email", "a", "b")))
	require.Len(t, calls, 1)
	group, ok := calls[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "caption", group.Caption)
	assert.Len(t, group.Items, 2)
	require.Len(t, tracker.delivered, 1)
	assert.Len(t, tracker.delivered[0].ids, 2)
	assert.Equal(t, float64(1), adaptiveDelta("email", metrics.AdaptiveModeCombined)-before)
	// Unidade única combinada também aparece no log de canal.
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "mode=combined") {
			found = true
		}
	}
	assert.True(t, found, "log de canal deve registrar o modo combined: %+v", logs.entries)
}

func TestWorker_EmailSecondBatchDropsHTMLBodyKeepsThreading(t *testing.T) {
	ids := attachmentIDs("a", 11) // 10 + 1 -> dois lotes
	raw := attachmentRaw("email", ids...)
	raw.Metadata = map[string]string{
		"subject":     "Assunto",
		"in_reply_to": "<a@x>",
		"references":  "<r@x>",
		"html_body":   "<p>corpo</p>",
	}
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	w := workerForTest(t, "email", sender, &captureStatusPublisher{}, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker(ids...))

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	assert.Equal(t, "<p>corpo</p>", calls[0].Metadata["html_body"])
	_, hasHTML := calls[1].Metadata["html_body"]
	assert.False(t, hasHTML, "html_body não pode ser repetido no segundo lote")
	for _, c := range calls {
		assert.Equal(t, "Assunto", c.Metadata["subject"])
		assert.Equal(t, "<a@x>", c.Metadata["in_reply_to"])
		assert.Equal(t, "<r@x>", c.Metadata["references"])
	}
}

func TestWorker_TelegramAlbumsGroupedAndLogsSingleUnitGroup(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "telegram", sender, &captureStatusPublisher{}, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker("a", "b"))
	logs := &captureLogger{}
	w.SetChannelLogger(logs)
	before := adaptiveDelta("telegram", metrics.AdaptiveModeGrouped)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("telegram", "a", "b")))
	require.Len(t, calls, 1)
	_, ok := calls[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, float64(1), adaptiveDelta("telegram", metrics.AdaptiveModeGrouped)-before)
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "mode=grouped") && strings.Contains(e.message, "units=1") {
			found = true
		}
	}
	assert.True(t, found, "álbum de unidade única deve aparecer no log do canal: %+v", logs.entries)
}

func TestWorker_PermanentFailureContinuesAndAggregates(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if len(calls) == 1 {
			return nil, Permanentf("bad file")
		}
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp", "a", "b", "c")))
	require.Len(t, calls, 3)
	require.Len(t, tracker.failed, 1)
	assert.Equal(t, "a", tracker.failed[0].ids[0])
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "fa.png"))
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "bad file"))
}

func TestWorker_RetryAfterPermanentAndTransientKeepsFailedOutcome(t *testing.T) {
	var calls []*Message
	attempt := 1
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if attempt == 1 {
			if len(calls) == 1 {
				return nil, Permanentf("bad file")
			}
			return nil, errors.New("timeout")
		}
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b", "c")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b", "c")

	require.Error(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2) // a falhou permanente; b deu timeout
	require.Empty(t, pub.updates, "não publica status final antes de concluir")

	attempt = 2
	calls = nil
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2, "retry envia b e c, não reenvia a")
	for _, c := range calls {
		if media, ok := c.Content.(Media); ok {
			assert.NotEqual(t, "https://cdn/a.png", media.URL)
			assert.Equal(t, "", media.Caption, "legenda pertence ao anexo original a")
		}
	}
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status, "A falhou permanentemente; mensagem lógica termina failed")
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "fa.png"))
}

func TestWorker_RetryKeepsOriginalFirstExternalIDAndCaption(t *testing.T) {
	var calls []*Message
	attempt := 1
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if attempt == 1 {
			if len(calls) == 2 {
				return nil, errors.New("timeout")
			}
			return &Receipt{ProviderMessageID: "p-A"}, nil
		}
		return &Receipt{ProviderMessageID: "p-B"}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)

	attempt = 2
	calls = nil
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 1, "só b falta")
	media, ok := calls[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "https://cdn/b.png", media.URL)
	assert.Equal(t, "", media.Caption, "b não recebe a legenda de a")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-A", pub.updates[0].ExternalID, "ID externo deve ser o da primeira unidade original (a), não o de b (p-B)")
}

func TestWorker_StatusPublishFailureRetriesWithoutResending(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &flakyStatusPublisher{failNext: true}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(context.Background(), raw), "falha ao publicar status não pode dar ACK")
	require.Len(t, calls, 2)
	require.Empty(t, pub.updates)
	assert.Equal(t, "sent", tracker.records["a"].Status)
	assert.Equal(t, "sent", tracker.records["b"].Status)

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2, "retry não pode chamar o provedor de novo")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
	assert.Equal(t, "p-1", pub.updates[0].ExternalID)
}

func TestWorker_PreludeOutcomeAndHTMLSurviveRetry(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		buttons, failPrelude, failMedia bool
		wantStatus, wantID              string
	}{
		{"audio text success", false, false, false, "sent", "p-body"},
		{"buttons success", true, false, false, "sent", "p-body"},
		{"buttons failed but media sent", true, true, false, "failed", ""},
		{"audio text sent but media failed", false, false, true, "failed", "p-body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := attachmentRaw("whatsapp", "a")
			raw.Metadata["html_body"] = "<p>original</p>"
			if tc.buttons {
				raw.ContentType = "interactive"
				raw.Metadata["quick_replies"] = `[{"id":"yes","title":"Sim"}]`
			} else {
				raw.Attachments[0].Type = "audio"
				raw.Attachments[0].MimeType = "audio/ogg"
			}
			timeout := errors.New("timeout")
			var calls []*Message
			sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
				calls = append(calls, m)
				switch len(calls) {
				case 1:
					if tc.failPrelude {
						return nil, Permanentf("corpo rejeitado")
					}
					return &Receipt{ProviderMessageID: "p-body"}, nil
				case 2:
					return nil, timeout
				default:
					if tc.failMedia {
						return nil, Permanentf("anexo rejeitado")
					}
					return &Receipt{ProviderMessageID: "p-media"}, nil
				}
			})
			pub := &captureStatusPublisher{}
			w := workerForTest(t, raw.ChannelType, sender, pub, nil)
			w.SetDeliveryTracker(newFakeAttachmentTracker(entity.OutboundPreludeID, "a"))
			require.ErrorIs(t, w.handle(t.Context(), raw), timeout)
			require.Empty(t, pub.updates)
			require.NoError(t, w.handle(t.Context(), raw))
			require.Len(t, calls, 3)
			if tc.buttons {
				require.IsType(t, Interactive{}, calls[0].Content)
				require.Len(t, calls[0].Content.(Interactive).Buttons, 1)
			} else {
				require.IsType(t, Text{}, calls[0].Content)
			}
			require.IsType(t, Media{}, calls[1].Content)
			require.Equal(t, calls[1].Content, calls[2].Content)
			assert.Equal(t, "<p>original</p>", calls[0].Meta("html_body"))
			assert.Empty(t, calls[1].Meta("html_body"))
			assert.Empty(t, calls[2].Meta("html_body"))
			require.Len(t, pub.updates, 1)
			assert.Equal(t, tc.wantStatus, pub.updates[0].Status)
			assert.Equal(t, tc.wantID, pub.updates[0].ExternalID)
			if tc.failPrelude {
				assert.Contains(t, pub.updates[0].ErrorMessage, "corpo rejeitado")
			}
			if tc.failMedia {
				assert.Contains(t, pub.updates[0].ErrorMessage, "anexo rejeitado")
			}
		})
	}
}

func TestWorker_ResolverFailureFinalizesAccumulatedOutcome(t *testing.T) {
	raw := attachmentRaw("whatsapp", "sent", "rejected", "retry")
	calls := 0
	sender := senderFunc(func(context.Context, *Message) (*Receipt, error) {
		calls++
		switch calls {
		case 1:
			return &Receipt{ProviderMessageID: "original"}, nil
		case 2:
			return nil, Permanentf("rejeição anterior")
		default:
			return nil, errors.New("timeout")
		}
	})
	pub := &flakyStatusPublisher{failNext: true}
	w := workerForTest(t, raw.ChannelType, sender, pub, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker("sent", "rejected", "retry"))
	require.ErrorContains(t, w.handle(t.Context(), raw), "timeout")
	// Sem cache nem factory registrada, a resolução agora falha permanentemente.
	w.resolver.Invalidate(raw.ChannelID)
	delete(w.resolver.factories, raw.ChannelType)
	require.ErrorContains(t, w.handle(t.Context(), raw), "nats unavailable")
	require.Empty(t, pub.updates)
	require.NoError(t, w.handle(t.Context(), raw))
	require.Equal(t, 3, calls, "nenhuma unidade é reenviada")
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.Equal(t, "original", pub.updates[0].ExternalID)
	assert.Contains(t, pub.updates[0].ErrorMessage, "rejeição anterior")
	assert.Contains(t, pub.updates[0].ErrorMessage, "no outbound sender")
}

func TestWorker_ProgressWriteFailureDoesNotAck(t *testing.T) {
	sender := senderFunc(func(_ context.Context, _ *Message) (*Receipt, error) {
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "whatsapp", sender, &captureStatusPublisher{}, nil)
	tracker := newFakeAttachmentTracker("a")
	tracker.failDeliveredErr = errors.New("db down")
	w.SetDeliveryTracker(tracker)

	err := w.handle(context.Background(), attachmentRaw("whatsapp", "a"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db down")
}

func TestWorker_InvalidAttachmentFailsOnlyThatUnit(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp_official", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "bad", "c")
	w.SetDeliveryTracker(tracker)

	raw := attachmentRaw("whatsapp_official", "a", "bad", "c")
	raw.Attachments[1] = nats.AttachmentData{
		ID: "bad", Type: "image", URL: "https://cdn/bad.gif",
		Filename: "bad.gif", MimeType: "image/gif", SizeBytes: 10,
	}
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	require.Len(t, tracker.failed, 1)
	assert.Equal(t, "bad", tracker.failed[0].ids[0])
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "bad.gif"))
	assert.True(t, strings.Contains(pub.updates[0].ErrorMessage, "image/gif"))
}

func TestWorker_BridgeRemotePlansIndividualUnitsAndTracks(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp_remote", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("whatsapp_remote", "a", "b")))
	require.Len(t, calls, 2)
	require.Len(t, tracker.delivered, 2)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "sent", pub.updates[0].Status)
}

func TestWorker_UnknownChannelKeepsLegacyFallbackWithoutMarkingSent(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: "p-1"}, nil
	})
	w := workerForTest(t, "mystery_channel", sender, &captureStatusPublisher{}, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	logs := &captureLogger{}
	w.SetChannelLogger(logs)

	require.NoError(t, w.handle(context.Background(), attachmentRaw("mystery_channel", "a", "b")))
	require.Len(t, calls, 1, "fallback legado envia somente o primeiro anexo")
	assert.Empty(t, tracker.delivered, "itens não entregues não podem ser marcados sent")
	found := false
	for _, e := range logs.entries {
		if strings.Contains(e.message, "omitido") {
			found = true
		}
	}
	assert.True(t, found, "fallback deve avisar explicitamente os itens omitidos: %+v", logs.entries)
}

func TestWorker_CampaignWithoutTrackerSendsAllUnits(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	campaignRepo := testutil.NewMockCampaignRepository()
	campaignRepo.Recipients["rcpt1"] = &entity.CampaignRecipient{ID: "rcpt1", CampaignID: "camp1"}
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, campaignRepo)
	raw := attachmentRaw("whatsapp", "a", "b")
	raw.Metadata = map[string]string{"campaign_id": "camp1", "campaign_recipient_id": "rcpt1"}

	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	rcpt := campaignRepo.Recipients["rcpt1"]
	assert.Equal(t, entity.RecipientSent, rcpt.Status)
	assert.Equal(t, "p-1", rcpt.MessageID)
	assert.Empty(t, pub.updates)
}

type failingCampaignUpdateRepo struct {
	*testutil.MockCampaignRepository
	err error
}

func (r *failingCampaignUpdateRepo) UpdateRecipientStatus(_ context.Context, _ string, _ entity.RecipientStatus, _, _ string) error {
	return r.err
}

func TestWorker_TextStatusPublishFailureAcksWithoutResend(t *testing.T) {
	for _, tc := range []struct {
		name      string
		senderErr error
	}{
		{"sent path", nil},
		{"permanent failure path", Permanentf("invalid recipient")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []*Message
			sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
				calls = append(calls, m)
				if tc.senderErr != nil {
					return nil, tc.senderErr
				}
				return &Receipt{ProviderMessageID: "p-1"}, nil
			})
			pub := &flakyStatusPublisher{failNext: true}
			w := workerForTest(t, "whatsapp", sender, pub, nil)
			raw := attachmentRaw("whatsapp")

			require.NoError(t, w.handle(context.Background(), raw), "falha ao publicar status em texto puro deve ACK")
			require.Len(t, calls, 1)
			assert.Empty(t, pub.updates)
		})
	}
}

func TestWorker_CampaignRecipientUpdateFailureAcksWithoutResend(t *testing.T) {
	for _, tc := range []struct {
		name      string
		senderErr error
	}{
		{"sent path", nil},
		{"permanent failure path", Permanentf("invalid recipient")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []*Message
			sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
				calls = append(calls, m)
				if tc.senderErr != nil {
					return nil, tc.senderErr
				}
				return &Receipt{ProviderMessageID: "p-1"}, nil
			})
			base := testutil.NewMockCampaignRepository()
			base.Recipients["rcpt1"] = &entity.CampaignRecipient{ID: "rcpt1", CampaignID: "camp1"}
			campaigns := &failingCampaignUpdateRepo{MockCampaignRepository: base, err: errors.New("db down")}
			w := workerForTest(t, "whatsapp", sender, &captureStatusPublisher{}, campaigns)
			raw := attachmentRaw("whatsapp")
			raw.Metadata = map[string]string{"campaign_id": "camp1", "campaign_recipient_id": "rcpt1"}

			require.NoError(t, w.handle(context.Background(), raw), "falha ao atualizar destinatário da campanha deve ACK")
			require.Len(t, calls, 1)
		})
	}
}

func TestWorker_MixedRetryPreservesBlockedReason(t *testing.T) {
	var calls []*Message
	attempt := 1
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		if attempt == 1 {
			if len(calls) == 1 {
				return nil, Blocked(metrics.BlockReasonAllowlist, "sandbox guard: %s", "not allowed")
			}
			return nil, errors.New("timeout")
		}
		return &Receipt{ProviderMessageID: "p-b"}, nil
	})
	pub := &captureStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 2)
	require.Empty(t, pub.updates)
	require.Equal(t, "failed", tracker.records["a"].Status)
	assert.Equal(t, metrics.BlockReasonAllowlist, tracker.records["a"].BlockedReason)

	attempt = 2
	calls = nil
	require.NoError(t, w.handle(context.Background(), raw))
	require.Len(t, calls, 1)
	require.Len(t, pub.updates, 1)
	assert.Equal(t, "failed", pub.updates[0].Status)
	assert.Equal(t, metrics.BlockReasonAllowlist, pub.updates[0].BlockedReason, "retry misto deve preservar blocked_by do progresso persistido")
}
