package outbound

import (
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func planAtt(id, typ, url string, size int64) nats.AttachmentData {
	mime := "application/pdf"
	switch typ {
	case "image":
		mime = "image/png"
	case "video":
		mime = "video/mp4"
	case "audio":
		mime = "audio/ogg"
	}
	return nats.AttachmentData{
		ID: id, Type: typ, URL: url, Filename: "f" + id + "." + typ,
		MimeType: mime, SizeBytes: size,
	}
}

func planRaw(channelType, caption string, atts ...nats.AttachmentData) *nats.OutboundMessage {
	return &nats.OutboundMessage{
		ID: "msg-1", ChannelID: "ch-1", ChannelType: channelType,
		RecipientID: "5511999", ContentType: "text", Content: caption,
		Attachments: atts,
	}
}

func progressOf(id, status string) entity.AttachmentDeliveryProgress {
	return entity.AttachmentDeliveryProgress{ID: id, Status: status}
}

func TestPlanDelivery_WithoutAttachmentsKeepsLegacyBehavior(t *testing.T) {
	raw := &nats.OutboundMessage{
		ChannelType: "whatsapp", ContentType: "image", Content: "cap",
		Metadata: map[string]string{"media_url": "https://cdn/legacy.jpg"},
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "https://cdn/legacy.jpg", media.URL)
	assert.Equal(t, "cap", media.Caption)

	textRaw := &nats.OutboundMessage{ChannelType: "whatsapp", ContentType: "text", Content: "hi"}
	units, err = planDelivery(textRaw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	txt, ok := units[0].Content.(Text)
	require.True(t, ok)
	assert.Equal(t, "hi", txt.Body)
}

func TestPlanDelivery_IndividualChannelOneUnitPerAttachment(t *testing.T) {
	raw := planRaw("whatsapp", "caption",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
		planAtt("a3", "document", "https://cdn/3.pdf", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)
	wantIDs := []string{"a1", "a2", "a3"}
	wantCaps := []string{"caption", "", ""}
	for i, u := range units {
		require.Nil(t, u.Err)
		media, ok := u.Content.(Media)
		require.True(t, ok)
		assert.Equal(t, wantCaps[i], media.Caption)
		assert.Equal(t, []string{wantIDs[i]}, u.AttachmentIDs)
	}
}

func TestPlanDelivery_CombinedChannelSingleMediaGroup(t *testing.T) {
	raw := planRaw("email", "corpo",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "document", "https://cdn/2.pdf", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("email"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "corpo", group.Caption)
	require.Len(t, group.Items, 2)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
}

func TestPlanDelivery_CombinedChannelBreaksOnMaxAttachments(t *testing.T) {
	var atts []nats.AttachmentData
	for i := 0; i < 12; i++ {
		id := "a" + string(rune('a'+i))
		atts = append(atts, planAtt(id, "image", "https://cdn/x.png", 10))
	}
	raw := planRaw("email", "corpo", atts...)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("email"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	first, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, first.Items, 10)
	assert.Equal(t, "corpo", first.Caption)
	second, ok := units[1].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, second.Items, 2)
	assert.Equal(t, "", second.Caption)
}

func TestPlanDelivery_EmailBudgetIncludesFramingAndHTML(t *testing.T) {
	const mib = int64(1 << 20)
	caps := plugin.CapabilitiesFor("email")
	a18 := planAtt("a1", "document", "https://cdn/1.pdf", 18*mib) // Base64 = 24 MiB
	a1m := planAtt("a2", "document", "https://cdn/2.pdf", 786432) // Base64 = 1 MiB
	raw := planRaw("email", "", a18, a1m)
	units, err := planDelivery(raw, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2, "25 MiB de Base64 sozinho não deixa espaço para MIME e CRLF")

	fits := planRaw("email", "curto",
		planAtt("a1", "document", "https://cdn/1.pdf", 17*mib),
		planAtt("a2", "document", "https://cdn/2.pdf", mib))
	units, err = planDelivery(fits, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.IsType(t, MediaGroup{}, units[0].Content)

	fits.Metadata = map[string]string{"html_body": strings.Repeat("=", 96<<10)}
	units, err = planDelivery(fits, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2, "o HTML quebra um lote que caberia com o texto curto")
	require.NoError(t, units[0].Err)
	require.NoError(t, units[1].Err)
	assert.True(t, units[0].First)
	assert.False(t, units[1].First)

	// 18 MiB brutos passam; 18 MiB + 1 excede o limite por arquivo.
	overPerFile := planRaw("email", "", planAtt("big", "document", "https://cdn/big.pdf", 18*mib+1))
	units, err = planDelivery(overPerFile, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Error(t, units[0].Err)
	assert.Contains(t, units[0].Err.Error(), "18 MB")
}

func TestPlanDelivery_SMSBudgetReservesBody(t *testing.T) {
	const mib = int64(1 << 20)
	caps := plugin.CapabilitiesFor("sms")
	body := "abc" // 3 bytes
	// 3 MiB + (5 MiB - 3 MiB - 3 bytes) + 3 bytes de corpo = 5 MiB exatos.
	a1 := planAtt("a1", "image", "https://cdn/1.png", 3*mib)
	a2 := planAtt("a2", "image", "https://cdn/2.png", 5*mib-3*mib-int64(len(body)))
	raw := planRaw("sms", body, a1, a2)
	units, err := planDelivery(raw, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
	assert.Equal(t, body, group.Caption)

	// +1 byte no próximo anexo quebra o lote.
	raw3 := planRaw("sms", body, a1, a2, planAtt("a3", "image", "https://cdn/3.png", 1))
	units, err = planDelivery(raw3, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	assert.Equal(t, []string{"a3"}, units[1].AttachmentIDs)

	// Um único anexo de 5 MiB + corpo não cabe nem sozinho.
	alone := planRaw("sms", body, planAtt("only", "image", "https://cdn/only.png", 5*mib))
	units, err = planDelivery(alone, caps, nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Error(t, units[0].Err)
	assert.Contains(t, units[0].Err.Error(), "limite total")
}

func TestPlanDelivery_TelegramGroupsContiguousStreaksWithoutReordering(t *testing.T) {
	raw := planRaw("telegram", "álbum",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "document", "https://cdn/3.pdf", 10),
		planAtt("a4", "image", "https://cdn/4.jpg", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)

	first, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "álbum", first.Caption)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)

	doc, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaDocument, doc.Type)
	assert.Equal(t, "", doc.Caption)

	last, ok := units[2].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaImage, last.Type)
	assert.Equal(t, []string{"a4"}, units[2].AttachmentIDs)
}

func TestPlanDelivery_TelegramCapsGroupAtMaxItems(t *testing.T) {
	var atts []nats.AttachmentData
	for i := 0; i < 11; i++ {
		id := "i" + string(rune('a'+i))
		atts = append(atts, planAtt(id, "image", "https://cdn/x.jpg", 10))
	}
	raw := planRaw("telegram", "cap", atts...)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Len(t, group.Items, 10)
	tail, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", tail.Caption)
}

func TestPlanDelivery_TelegramDoesNotGroupAcrossResolvedItem(t *testing.T) {
	raw := planRaw("telegram", "cap",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "image", "https://cdn/3.jpg", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{progressOf("a2", "sent")}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("telegram"), progress)
	require.NoError(t, err)
	require.Len(t, units, 2, "[a1, a2(resolvido), a3] não pode virar um álbum")
	first, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a1"}, units[0].AttachmentIDs)
	assert.Equal(t, "cap", first.Caption)
	second, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a3"}, units[1].AttachmentIDs)
	assert.Equal(t, "", second.Caption)
}

func TestPlanDelivery_MetaImageBatchAndIndividualNonImage(t *testing.T) {
	raw := planRaw("facebook", "lote",
		planAtt("a1", "image", "https://cdn/1.jpg", 10),
		planAtt("a2", "image", "https://cdn/2.jpg", 10),
		planAtt("a3", "video", "https://cdn/3.mp4", 10),
		planAtt("a4", "image", "https://cdn/4.jpg", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("facebook"), nil)
	require.NoError(t, err)
	require.Len(t, units, 3)
	group, ok := units[0].Content.(MediaGroup)
	require.True(t, ok)
	assert.Equal(t, "lote", group.Caption)
	assert.Equal(t, []string{"a1", "a2"}, units[0].AttachmentIDs)
	video, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaVideo, video.Type)
	assert.Equal(t, "", video.Caption)
	single, ok := units[2].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a4"}, units[2].AttachmentIDs)
	_ = single
}

func TestPlanDelivery_ValidationErrorsBecomeFailedUnits(t *testing.T) {
	const mib = int64(1 << 20)
	badMime := nats.AttachmentData{
		ID: "bad-mime", Type: "image", URL: "https://cdn/bad.gif",
		Filename: "bad.gif", MimeType: "image/gif", SizeBytes: 10,
	}
	badSize := nats.AttachmentData{
		ID: "bad-size", Type: "image", URL: "https://cdn/big.png",
		Filename: "big.png", MimeType: "image/png", SizeBytes: 6 * mib,
	}
	badURL := nats.AttachmentData{
		ID: "no-url", Type: "image", URL: "", Filename: "no-url.png", MimeType: "image/png", SizeBytes: 10,
	}
	negative := nats.AttachmentData{
		ID: "neg", Type: "image", URL: "https://cdn/neg.png", Filename: "neg.png", MimeType: "image/png", SizeBytes: -1,
	}
	raw := planRaw("whatsapp_official", "ok",
		planAtt("ok1", "image", "https://cdn/ok.png", 10),
		badMime,
		badSize,
		badURL,
		negative,
		planAtt("ok2", "image", "https://cdn/ok2.png", 10),
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp_official"), nil)
	require.NoError(t, err)
	require.Len(t, units, 6)

	first, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "ok", first.Caption)
	require.Nil(t, units[0].Err)

	require.Error(t, units[1].Err)
	assert.Contains(t, units[1].Err.Error(), "image/gif")
	require.Error(t, units[2].Err)
	assert.Contains(t, units[2].Err.Error(), "big.png")
	assert.Contains(t, units[2].Err.Error(), "5 MB")
	require.Error(t, units[3].Err)
	assert.Contains(t, units[3].Err.Error(), "sem URL")
	require.Error(t, units[4].Err)
	assert.Contains(t, units[4].Err.Error(), "tamanho inválido")

	last, ok := units[5].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", last.Caption)
}

func TestPlanDelivery_CaptionStaysWithOriginalFirstAttachmentOnly(t *testing.T) {
	raw := planRaw("whatsapp", "legenda",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent", ExternalID: "ext-1"},
		progressOf("a2", "pending"),
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), progress)
	require.NoError(t, err)
	require.Len(t, units, 1)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, []string{"a2"}, units[0].AttachmentIDs)
	assert.Equal(t, "", media.Caption, "legenda não pode migrar para o anexo restante")

	allResolved := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent", ExternalID: "ext-1"},
		{ID: "a2", Status: "failed", Error: "boom"},
	}
	units, err = planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), allResolved)
	require.NoError(t, err)
	assert.Empty(t, units)
}

func TestPlanDelivery_StructuredContentPreservesQuickReplies(t *testing.T) {
	raw := planRaw("webchat", "Escolha", planAtt("a1", "image", "https://cdn/1.png", 10))
	raw.ContentType = "interactive"
	raw.Metadata = map[string]string{
		"interactive_body": "Escolha",
		"quick_replies":    `[{"id":"sim","title":"Sim"},{"id":"nao","title":"Não"}]`,
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("webchat"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	inter, ok := units[0].Content.(Interactive)
	require.True(t, ok, "botões devem sobreviver quando há anexos")
	assert.Len(t, inter.Buttons, 2)
	assert.Empty(t, units[0].AttachmentIDs)
	media, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, "", media.Caption, "corpo já saiu na unidade estruturada")
	assert.Equal(t, []string{"a1"}, units[1].AttachmentIDs)
}

func TestPlanDelivery_PreviouslyResolvedPreludeIsNotReplanned(t *testing.T) {
	raw := planRaw("webchat", "Escolha", planAtt("a1", "image", "https://cdn/1.png", 10))
	raw.ContentType = "interactive"
	raw.Metadata = map[string]string{"quick_replies": `[{"id":"sim","title":"Sim"}]`}
	caps := plugin.CapabilitiesFor("webchat")
	for _, status := range []string{"sent", "failed"} {
		t.Run(status, func(t *testing.T) {
			units, err := planDelivery(raw, caps, []entity.AttachmentDeliveryProgress{
				{ID: entity.OutboundPreludeID, Status: status},
			})
			require.NoError(t, err)
			require.Len(t, units, 1)
			assert.False(t, units[0].First)
			assert.Equal(t, []string{"a1"}, units[0].progressIDs())

			units, err = planDelivery(raw, caps, []entity.AttachmentDeliveryProgress{
				{ID: "a1", Status: status},
			})
			require.NoError(t, err)
			require.Len(t, units, 1)
			assert.True(t, units[0].First)
			assert.Equal(t, []string{entity.OutboundPreludeID}, units[0].progressIDs())
		})
	}
}

func TestPlanDelivery_WhatsAppAudioCaptionBecomesTextUnit(t *testing.T) {
	raw := planRaw("whatsapp", "ouve isso",
		nats.AttachmentData{
			ID: "a1", Type: "audio", URL: "https://cdn/a.ogg",
			Filename: "a.ogg", MimeType: "audio/ogg", SizeBytes: 10,
		},
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 2)
	txt, ok := units[0].Content.(Text)
	require.True(t, ok)
	assert.Equal(t, "ouve isso", txt.Body)
	assert.Empty(t, units[0].AttachmentIDs)
	media, ok := units[1].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaAudio, media.Type)
	assert.Equal(t, "", media.Caption)
	assert.Equal(t, []string{"a1"}, units[1].AttachmentIDs)
}

func TestPlanDelivery_NormalizesTypeForValidationAndMedia(t *testing.T) {
	raw := planRaw("whatsapp", "cap",
		nats.AttachmentData{
			ID: "a1", Type: "IMAGE", URL: "https://cdn/1.png",
			Filename: "1.png", MimeType: "image/png", SizeBytes: 10,
		},
	)
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), nil)
	require.NoError(t, err)
	require.Len(t, units, 1)
	require.Nil(t, units[0].Err)
	media, ok := units[0].Content.(Media)
	require.True(t, ok)
	assert.Equal(t, MediaImage, media.Type)
}

func TestPlanDelivery_SkipsResolvedAndReturnsNilWhenAllResolved(t *testing.T) {
	raw := planRaw("whatsapp", "cap",
		planAtt("a1", "image", "https://cdn/1.png", 10),
		planAtt("a2", "image", "https://cdn/2.png", 10),
		planAtt("a3", "image", "https://cdn/3.png", 10),
	)
	progress := []entity.AttachmentDeliveryProgress{
		{ID: "a1", Status: "sent"},
		{ID: "a2", Status: "sent"},
		{ID: "a3", Status: "pending"},
	}
	units, err := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), progress)
	require.NoError(t, err)
	require.Len(t, units, 1)
	assert.Equal(t, []string{"a3"}, units[0].AttachmentIDs)
	first := units[0].Content.(Media)
	assert.Equal(t, "", first.Caption)

	assert.Empty(t, func() []DeliveryUnit {
		all := []entity.AttachmentDeliveryProgress{
			{ID: "a1", Status: "sent"}, {ID: "a2", Status: "sent"}, {ID: "a3", Status: "failed", Error: "x"},
		}
		u, _ := planDelivery(raw, plugin.CapabilitiesFor("whatsapp"), all)
		return u
	}())
}
