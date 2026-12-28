package service

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

// O recibo traz o id do WhatsApp. Em MessageID, que é o UUID do Linktor, ele
// derruba o UPDATE e o "entregue" se perde na DLQ.
func TestChannelService_WhatsAppStatusUsesExternalID(t *testing.T) {
	producer := testutil.NewMockProducer()
	svc := NewChannelService(testutil.NewMockChannelRepository(), nil, producer)
	channel := &entity.Channel{ID: "ch-wa", TenantID: "t-1", Type: entity.ChannelTypeWhatsApp}
	at := time.Unix(7, 0)

	err := svc.publishWhatsAppStatus(context.Background(), channel, &plugin.StatusCallback{
		MessageID: "3EB0AABBCC", ExternalID: "3EB0AABBCC", Status: plugin.MessageStatusRead, Timestamp: at,
	})

	require.NoError(t, err)
	require.Len(t, producer.StatusUpdates, 1)
	update := producer.StatusUpdates[0]
	require.Empty(t, update.MessageID)
	require.Equal(t, "3EB0AABBCC", update.ExternalID)
	require.Equal(t, "read", update.Status)
	require.Equal(t, "whatsapp", update.ChannelType)
	require.Equal(t, at, update.Timestamp)
}
