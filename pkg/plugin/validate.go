package plugin

import (
	"fmt"
	"strings"
)

// AttachmentInput is the minimal attachment metadata validated against a
// channel's capabilities. BodyBytes is the message body cost that shares the
// channel total budget (SMS/email) with the first attachment.
type AttachmentInput struct {
	URL       string
	Type      string
	MimeType  string
	Filename  string
	SizeBytes int64
	BodyBytes int64
}

// AttachmentError is a capability validation failure. TooLarge lets the upload
// handler answer 413 instead of 400.
type AttachmentError struct {
	Message  string
	TooLarge bool
}

func (e *AttachmentError) Error() string { return e.Message }

// NormalizeAttachmentType returns the canonical attachment type: lower-case
// declared Type, else inferred from MimeType prefix, else document.
func NormalizeAttachmentType(att AttachmentInput) string {
	t := strings.ToLower(strings.TrimSpace(att.Type))
	if t != "" {
		return t
	}
	mime := strings.ToLower(strings.TrimSpace(att.MimeType))
	switch {
	case strings.HasPrefix(mime, "image/"):
		return string(ContentTypeImage)
	case strings.HasPrefix(mime, "video/"):
		return string(ContentTypeVideo)
	case strings.HasPrefix(mime, "audio/"):
		return string(ContentTypeAudio)
	default:
		return string(ContentTypeDocument)
	}
}

// AttachmentWireSize is the bytes an attachment occupies in the channel's
// total budget: email counts Base64-encoded size; other channels count raw bytes.
func AttachmentWireSize(channelType string, size int64) int64 {
	if size <= 0 {
		return 0
	}
	if channelType == "email" {
		encoded := ((size + 2) / 3) * 4
		return encoded + 2*((encoded+75)/76) // SMTP escreve CRLF inclusive na última linha.
	}
	return size
}

// DeliveryBodyBytes bounds the encoded body (text and HTML together when
// both are present) and reserves top-level SMTP headers, separators and
// customary routing headers for every email batch.
func DeliveryBodyBytes(channelType, text, html string) int64 {
	if channelType != "email" {
		return int64(len(text))
	}
	return 32<<10 + 4*int64(len(text)+len(html))
}

// AttachmentBudgetBytes includes part framing and encoded filename headers.
func AttachmentBudgetBytes(channelType string, att AttachmentInput) int64 {
	cost := AttachmentWireSize(channelType, att.SizeBytes)
	if channelType == "email" {
		cost += 512 + 8*int64(len(att.Filename)) + int64(len(att.MimeType))
	}
	return cost
}

// ValidateAttachment checks one outbound attachment against caps. Nil caps
// (unknown channel) skip validation. Empty MimeType validates by Type only.
// URL is required on the outbound path.
func ValidateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput) error {
	return validateAttachment(caps, channelType, att, true)
}

// ValidateUpload validates an uploaded file before it has a URL (URL is not
// required in this path).
func ValidateUpload(caps *ChannelCapabilities, channelType string, att AttachmentInput) error {
	return validateAttachment(caps, channelType, att, false)
}

func validateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput, requireURL bool) error {
	if caps == nil {
		return nil
	}
	attType := NormalizeAttachmentType(att)
	channelName := ChannelDisplayName(channelType)
	name := attachmentDisplayName(att)
	if att.SizeBytes < 0 {
		return &AttachmentError{Message: fmt.Sprintf("%s tem tamanho inválido", name)}
	}
	if requireURL && strings.TrimSpace(att.URL) == "" {
		return &AttachmentError{Message: fmt.Sprintf("%s sem URL não pode ser entregue no canal %s", name, channelName)}
	}
	rule := mediaRuleForType(caps, attType)
	if rule == nil {
		return &AttachmentError{Message: fmt.Sprintf("%s (tipo %q) não é suportado no canal %s", name, attType, channelName)}
	}
	mime := normalizedMime(att.MimeType)
	if mime != "" && len(rule.MimeTypes) > 0 && !mimeInList(rule.MimeTypes, mime) {
		return &AttachmentError{Message: fmt.Sprintf("%s (MIME %q) não é suportado no canal %s", name, att.MimeType, channelName)}
	}
	if rule.MaxSizeBytes > 0 && att.SizeBytes > rule.MaxSizeBytes {
		return &AttachmentError{
			TooLarge: true,
			Message: fmt.Sprintf("%s (%s) excede o limite de %s para %s no canal %s",
				name, formatMB(att.SizeBytes), formatMB(rule.MaxSizeBytes), typeLabelPt(attType), channelName),
		}
	}
	if caps.MaxTotalMediaSize > 0 {
		body := att.BodyBytes
		if channelType == "email" && body == 0 {
			body = DeliveryBodyBytes(channelType, "", "")
		}
		cost := AttachmentBudgetBytes(channelType, att) + body
		if cost > caps.MaxTotalMediaSize {
			return &AttachmentError{
				TooLarge: true,
				Message: fmt.Sprintf("%s (%s) excede o limite total de %s no canal %s",
					name, formatMB(cost), formatMB(caps.MaxTotalMediaSize), channelName),
			}
		}
	}
	return nil
}

// ChannelDisplayName maps a channel type to the name used in user-facing
// validation messages.
func ChannelDisplayName(channelType string) string {
	switch channelType {
	case "whatsapp", "whatsapp_unofficial":
		return "WhatsApp"
	case "whatsapp_official":
		return "WhatsApp Official"
	case "whatsapp_remote":
		return "WhatsApp Bridge"
	case "telegram":
		return "Telegram"
	case "email":
		return "Email"
	case "sms":
		return "SMS"
	case "rcs":
		return "RCS"
	case "facebook":
		return "Facebook"
	case "instagram":
		return "Instagram"
	case "webchat":
		return "Webchat"
	case "teams":
		return "Teams"
	case "slack":
		return "Slack"
	case "mattermost":
		return "Mattermost"
	case "direto":
		return "Direto"
	default:
		return channelType
	}
}

func mediaRuleForType(caps *ChannelCapabilities, attType string) *MediaRule {
	for i := range caps.MediaRules {
		if string(caps.MediaRules[i].Type) == attType {
			return &caps.MediaRules[i]
		}
	}
	return nil
}

func attachmentDisplayName(att AttachmentInput) string {
	if strings.TrimSpace(att.Filename) != "" {
		return fmt.Sprintf("%q", att.Filename)
	}
	return "anexo"
}

func normalizedMime(mime string) string {
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	switch mime {
	case "video/3gp":
		return "video/3gpp"
	case "audio/mp3", "audio/x-mpeg":
		return "audio/mpeg"
	default:
		return mime
	}
}

func mimeInList(allowed []string, mime string) bool {
	for _, a := range allowed {
		if normalizedMime(a) == mime {
			return true
		}
	}
	return false
}

func formatMB(n int64) string {
	const mb = 1 << 20
	if n <= 0 {
		return "0 MB"
	}
	s := strings.Replace(fmt.Sprintf("%.1f", float64(n)/float64(mb)), ".", ",", 1)
	s = strings.TrimSuffix(s, ",0")
	return s + " MB"
}

func typeLabelPt(attType string) string {
	switch attType {
	case "image":
		return "imagens"
	case "video":
		return "vídeos"
	case "audio":
		return "áudios"
	case "document":
		return "documentos"
	case "sticker":
		return "figurinhas"
	default:
		return attType
	}
}
