package outbound

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

type tenantProbe struct {
	active bool
	err    error
}

func (p *tenantProbe) IsTenantActive(_ context.Context, id string) (bool, error) {
	if id != "tenant-1" {
		return false, errors.New("wrong tenant")
	}
	return p.active, p.err
}

func TestTenantWorker(t *testing.T) {
	ctx := t.Context()
	pub, sender, logs := &flakyStatusPublisher{}, &countingSender{}, &captureLogger{}
	campaigns := testutil.NewMockCampaignRepository()
	campaigns.Recipients["r"] = &entity.CampaignRecipient{}
	w := workerForTest(t, "whatsapp", sender, pub, campaigns)
	w.SetChannelLogger(logs)
	raw := attachmentRaw("whatsapp")
	probe := &tenantProbe{err: errors.New("db")}
	w.SetTenantChecker(probe)
	require.ErrorIs(t, w.handle(ctx, raw), probe.err)
	require.Empty(t, pub.updates)
	require.Empty(t, logs.entries)
	require.Zero(t, sender.calls)
	probe.err = nil
	require.NoError(t, w.handle(ctx, raw))
	require.Len(t, logs.entries, 1)
	require.Equal(t, "tenant_inactive", logs.entries[0].metadata["blocked_by"])
	require.Len(t, pub.updates, 1)
	require.Equal(t, "failed", pub.updates[0].Status)
	require.Equal(t, "tenant_inactive", pub.updates[0].BlockedReason)
	require.Equal(t, raw.ID, pub.updates[0].MessageID)
	old := logs.entries[0]
	raw.ID = "retry"
	pub.failNext = true
	require.Error(t, w.handle(ctx, raw))
	require.NoError(t, w.handle(ctx, raw))
	raw.ID = "campaign"
	raw.Metadata["campaign_recipient_id"] = "r"
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, entity.RecipientFailed, campaigns.Recipients["r"].Status)
	require.Len(t, pub.updates, 3)
	require.Equal(t, "failed", pub.updates[2].Status)
	require.Zero(t, sender.calls)
	delete(raw.Metadata, "campaign_recipient_id")
	raw.ID = "active"
	probe.active = true
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, 1, sender.calls)
	require.Equal(t, "sent", pub.updates[3].Status)
	raw.ID = "legacy"
	w.SetTenantChecker(nil)
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, 2, sender.calls)
	require.Equal(t, old, logs.entries[0])
}

type tenantActivity map[string]bool

func (p tenantActivity) IsTenantActive(_ context.Context, id string) (bool, error) {
	return p[id], nil
}

func TestTenantWorker_ChannelOwnershipIsolation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ownerActive bool
		warmCache   bool
	}{
		{"suspended owner, cold cache", false, false},
		{"suspended owner, warm cache", false, true},
		{"active owner, warm cache", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := testutil.NewMockChannelRepository()
			ch := entity.NewChannel("tenant-2", entity.ChannelTypeWhatsApp, "b", "")
			ch.ID = "chan-b"
			repo.Channels[ch.ID] = ch
			sender := &countingSender{}
			r := NewResolver(repo)
			r.Register(factoryFunc{t: "whatsapp", s: sender})
			if tc.warmCache {
				_, err := r.For(t.Context(), "chan-b")
				require.NoError(t, err)
			}
			pub := &flakyStatusPublisher{}
			w := NewWorker(nil, pub, r, nil, 0)
			w.SetTenantChecker(tenantActivity{"tenant-1": true, "tenant-2": tc.ownerActive})
			raw := attachmentRaw("whatsapp")
			raw.TenantID = "tenant-1"
			raw.ChannelID = "chan-b"

			require.NoError(t, w.handle(t.Context(), raw))
			require.Zero(t, sender.calls, "mensagem de outro tenant não pode usar o sender do canal")
			require.Len(t, pub.updates, 1)
			require.Equal(t, "failed", pub.updates[0].Status)
			require.Equal(t, "channel_tenant_mismatch", pub.updates[0].BlockedReason)

			if tc.ownerActive {
				raw.ID = "msg-owner"
				raw.TenantID = "tenant-2"
				require.NoError(t, w.handle(t.Context(), raw))
				require.Equal(t, 1, sender.calls)
				require.Len(t, pub.updates, 2)
				require.Equal(t, "sent", pub.updates[1].Status)
			}
		})
	}
}

func TestTenantWorker_FinalizesDeliveredProgressWhenTenantSuspended(t *testing.T) {
	var calls []*Message
	sender := senderFunc(func(_ context.Context, m *Message) (*Receipt, error) {
		calls = append(calls, m)
		return &Receipt{ProviderMessageID: fmt.Sprintf("p-%d", len(calls))}, nil
	})
	pub := &flakyStatusPublisher{failNext: true}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	w.SetDeliveryTracker(newFakeAttachmentTracker("a", "b"))
	probe := tenantActivity{"tenant-1": true}
	w.SetTenantChecker(probe)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.Error(t, w.handle(t.Context(), raw), "falha ao publicar status não pode dar ACK")
	require.Len(t, calls, 2)
	require.Empty(t, pub.updates)

	probe["tenant-1"] = false
	require.NoError(t, w.handle(t.Context(), raw))
	require.Len(t, calls, 2, "retry não pode reenviar unidades já concluídas")
	require.Len(t, pub.updates, 1)
	require.Equal(t, "sent", pub.updates[0].Status, "entrega concluída preserva o desfecho mesmo com tenant suspenso")
	require.Equal(t, "p-1", pub.updates[0].ExternalID)
}

func TestTenantWorker_BlocksOnlyPendingUnitsWhenTenantSuspended(t *testing.T) {
	timeout := errors.New("timeout")
	calls := 0
	sender := senderFunc(func(_ context.Context, _ *Message) (*Receipt, error) {
		calls++
		if calls == 1 {
			return &Receipt{ProviderMessageID: "p-A"}, nil
		}
		return nil, timeout
	})
	pub := &flakyStatusPublisher{}
	w := workerForTest(t, "whatsapp", sender, pub, nil)
	tracker := newFakeAttachmentTracker("a", "b")
	w.SetDeliveryTracker(tracker)
	probe := tenantActivity{"tenant-1": true}
	w.SetTenantChecker(probe)
	raw := attachmentRaw("whatsapp", "a", "b")

	require.ErrorIs(t, w.handle(t.Context(), raw), timeout)
	require.Equal(t, 2, calls)
	require.Empty(t, pub.updates)

	probe["tenant-1"] = false
	require.NoError(t, w.handle(t.Context(), raw))
	require.Equal(t, 2, calls, "unidade pendente bloqueada não é enviada nem reenvia a concluída")
	require.Equal(t, "sent", tracker.records["a"].Status)
	require.Equal(t, "failed", tracker.records["b"].Status)
	require.Len(t, pub.updates, 1)
	require.Equal(t, "failed", pub.updates[0].Status)
	require.Equal(t, "p-A", pub.updates[0].ExternalID)
	require.Equal(t, "tenant_inactive", pub.updates[0].BlockedReason)
}
