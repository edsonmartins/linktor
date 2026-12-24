package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAttachment_RejectsUnsupportedTypeAndMime(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/fig.webp", Type: "sticker", Filename: "fig.webp", MimeType: "image/webp", SizeBytes: 10,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.False(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "sticker")
	assert.Contains(t, attErr.Message, "WhatsApp")

	err = ValidateAttachment(CapabilitiesFor("telegram"), "telegram", AttachmentInput{
		URL: "https://cdn/foto.bmp", Type: "image", Filename: "foto.bmp", MimeType: "image/bmp", SizeBytes: 10,
	})
	require.Error(t, err)
	attErr, ok = err.(*AttachmentError)
	require.True(t, ok)
	assert.False(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "image/bmp")
	assert.Contains(t, attErr.Message, "Telegram")
}

func TestValidateAttachment_EmptyMimeValidatesByType(t *testing.T) {
	assert.NoError(t, ValidateAttachment(CapabilitiesFor("telegram"), "telegram", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", SizeBytes: 1 << 20,
	}))
	assert.NoError(t, ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", MimeType: "IMAGE/PNG; charset=binary", SizeBytes: 10,
	}))
}

func TestValidateAttachment_SizeLimitMessage(t *testing.T) {
	size := int64(7549747) // ~7,2 MiB
	err := ValidateAttachment(CapabilitiesFor("whatsapp_official"), "whatsapp_official", AttachmentInput{
		URL: "https://cdn/foto.png", Type: "image", Filename: "foto.png", MimeType: "image/png", SizeBytes: size,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.True(t, attErr.TooLarge)
	assert.Equal(t,
		`"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no canal WhatsApp Official`,
		attErr.Message)
}

func TestValidateAttachment_TotalLimitMessage(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("sms"), "sms", AttachmentInput{
		URL: "https://cdn/grande.png", Type: "image", Filename: "grande.png", MimeType: "image/png", SizeBytes: 6 << 20,
	})
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.True(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "grande.png")
	assert.Contains(t, attErr.Message, "limite total")
	assert.Contains(t, attErr.Message, "5 MB")
	assert.Contains(t, attErr.Message, "SMS")
}

func TestValidateAttachment_RejectsNegativeSizeAndEmptyURL(t *testing.T) {
	err := ValidateAttachment(CapabilitiesFor("whatsapp"), "whatsapp", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png", SizeBytes: -1,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tamanho inválido")

	err = ValidateAttachment(CapabilitiesFor("email"), "email", AttachmentInput{
		URL: "", Type: "document", Filename: "a.pdf", MimeType: "application/pdf", SizeBytes: 10,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sem URL")
	// Upload ainda não tem URL; a validação de upload não exige URL.
	assert.NoError(t, ValidateUpload(CapabilitiesFor("email"), "email", AttachmentInput{
		URL: "", Type: "document", Filename: "a.pdf", MimeType: "application/pdf", SizeBytes: 10,
	}))
}

func TestAttachmentWireSizeAndBudgetBoundaries(t *testing.T) {
	const mib = int64(1 << 20)
	assert.Equal(t, int64(78), AttachmentWireSize("email", 57))
	assert.Equal(t, int64(84), AttachmentWireSize("email", 58))
	assert.Equal(t, int64(10), AttachmentWireSize("whatsapp", 10))

	emailCaps := CapabilitiesFor("email")
	att := AttachmentInput{
		URL: "https://cdn/a.pdf", Type: "document", Filename: "a.pdf",
		MimeType: "application/pdf", SizeBytes: 18 * mib,
	}
	assert.NoError(t, ValidateAttachment(emailCaps, "email", att))
	att.BodyBytes = DeliveryBodyBytes("email", "curto", strings.Repeat("=", int(mib/4)))
	assert.Equal(t, DeliveryBodyBytes("email", "", "")+mib+4*int64(len("curto")), att.BodyBytes)
	require.ErrorContains(t, ValidateAttachment(emailCaps, "email", att), "limite total")
	bridge := DeliveryCapabilitiesFor("whatsapp_remote")
	require.Same(t, BridgeCapabilities(), bridge)
	att.SizeBytes = 65 * mib
	require.ErrorContains(t, ValidateAttachment(bridge, "whatsapp_remote", att), "64 MB")
	tooBig := ValidateAttachment(emailCaps, "email", AttachmentInput{
		URL: "https://cdn/a.pdf", Type: "document", Filename: "a.pdf",
		MimeType: "application/pdf", SizeBytes: 18*mib + 1,
	})
	require.Error(t, tooBig)
	assert.Contains(t, tooBig.Error(), "18 MB")

	smsCaps := CapabilitiesFor("sms")
	assert.NoError(t, ValidateAttachment(smsCaps, "sms", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png",
		MimeType: "image/png", SizeBytes: 5*mib - 3, BodyBytes: 3,
	}))
	err := ValidateAttachment(smsCaps, "sms", AttachmentInput{
		URL: "https://cdn/a.png", Type: "image", Filename: "a.png",
		MimeType: "image/png", SizeBytes: 5 * mib, BodyBytes: 3,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "limite total")
}

func TestValidateAttachment_NilCapabilitiesSkips(t *testing.T) {
	assert.NoError(t, ValidateAttachment(nil, "whatsapp_remote", AttachmentInput{URL: "https://cdn/a", Type: "image", SizeBytes: 99 << 20}))
}

func TestDeliveryBodyBytes_EmailBudgetsTextAndHTMLTogether(t *testing.T) {
	const mib = int64(1 << 20)
	html := "<p>ok</p>"
	text := strings.Repeat("a", int(mib)) // texto muito maior que o HTML
	got := DeliveryBodyBytes("email", text, html)
	assert.Equal(t, int64(32<<10)+4*(int64(len(text))+int64(len(html))), got)
	assert.Equal(t, int64(32<<10)+4*int64(len(html)), DeliveryBodyBytes("email", "", html))

	// O orçamento combinado precisa cortar o envio no teto de 25 MiB.
	att := AttachmentInput{
		URL: "https://cdn/a.pdf", Type: "document", Filename: "a.pdf",
		MimeType: "application/pdf", SizeBytes: 17 * mib, BodyBytes: got,
	}
	err := ValidateAttachment(CapabilitiesFor("email"), "email", att)
	require.Error(t, err)
	attErr, ok := err.(*AttachmentError)
	require.True(t, ok)
	assert.True(t, attErr.TooLarge)
	assert.Contains(t, attErr.Message, "limite total")
}

func TestNormalizeAttachmentType(t *testing.T) {
	assert.Equal(t, "image", NormalizeAttachmentType(AttachmentInput{MimeType: "image/png"}))
	assert.Equal(t, "video", NormalizeAttachmentType(AttachmentInput{MimeType: "video/mp4"}))
	assert.Equal(t, "audio", NormalizeAttachmentType(AttachmentInput{MimeType: "audio/ogg"}))
	assert.Equal(t, "document", NormalizeAttachmentType(AttachmentInput{}))
	assert.Equal(t, "image", NormalizeAttachmentType(AttachmentInput{Type: "IMAGE"}))
}
