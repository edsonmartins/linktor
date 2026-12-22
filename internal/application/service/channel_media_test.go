package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

// natsMaxPayload é o limite padrão do broker.
const natsMaxPayload = 1 << 20

func publishDocument(t *testing.T, base64Bytes int, rehost func(context.Context, *nats.InboundMessage)) *nats.InboundMessage {
	t.Helper()
	producer := testutil.NewMockProducer()
	svc := NewChannelService(testutil.NewMockChannelRepository(), nil, producer)
	svc.SetRehost(rehost)
	channel := &entity.Channel{ID: "ch-wa", TenantID: "t-1", Type: entity.ChannelTypeWhatsApp}

	err := svc.publishWhatsAppInbound(context.Background(), channel, &plugin.InboundMessage{
		ID: "m-1", SenderID: "5511999999999", ContentType: plugin.ContentTypeDocument,
		Attachments: []*plugin.Attachment{{
			Type: "document", Filename: "comprovante.pdf", MimeType: "application/pdf", SizeBytes: 1_500_000,
			Metadata: map[string]string{"data": strings.Repeat("A", base64Bytes), "data_encoding": "base64"},
		}},
	})
	require.NoError(t, err)
	require.Len(t, producer.InboundMessages, 1)

	msg := producer.InboundMessages[0]
	raw, err := json.Marshal(msg)
	require.NoError(t, err)
	require.Less(t, len(raw), natsMaxPayload, "o NATS recusaria a mensagem")
	return msg
}

// O arquivo grande vai para o object store e a fila leva só o endereço.
func TestPublishWhatsAppInbound_LargeMediaIsStoredBeforePublishing(t *testing.T) {
	msg := publishDocument(t, 2_000_000, func(ctx context.Context, m *nats.InboundMessage) {
		_, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline, "um store lento não pode prender a sessão")
		m.Attachments[0].URL = "/api/v1/media/inbound/comprovante.pdf"
		delete(m.Attachments[0].Metadata, "data")
		delete(m.Attachments[0].Metadata, "data_encoding")
	})

	require.Equal(t, "/api/v1/media/inbound/comprovante.pdf", msg.Attachments[0].URL)
}

// Object store fora do ar: a mensagem chega com o registro do arquivo.
func TestPublishWhatsAppInbound_LargeMediaWithoutStoreKeepsMessage(t *testing.T) {
	msg := publishDocument(t, 2_000_000, func(context.Context, *nats.InboundMessage) {})

	att := msg.Attachments[0]
	require.Empty(t, att.Metadata["data"])
	require.Equal(t, "comprovante.pdf", att.Filename)
	require.Equal(t, int64(1_500_000), att.SizeBytes)
}

// O que cabe segue inline quando o store falha: o consumidor tenta de novo.
func TestPublishWhatsAppInbound_SmallMediaStaysInline(t *testing.T) {
	msg := publishDocument(t, 1000, nil)

	require.Len(t, msg.Attachments[0].Metadata["data"], 1000)
}
