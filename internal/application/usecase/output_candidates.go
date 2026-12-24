package usecase

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

type outputCandidate struct {
	input    *AttachmentInput
	index    int
	key      string
	data     []byte
	uploaded bool
}

func canonicalOutputType(mimeType string) string {
	return media.CanonicalType(mimeType)
}

// outputIssueReason maps adapter-reported discard reasons into the closed set
// accepted by the use case. Unknown or hostile text never reaches logs/notes.
func outputIssueReason(reason string) string {
	switch r := strings.ToLower(strings.TrimSpace(reason)); r {
	case "invalid_media", "undetectable_mime", "invalid_part":
		return r
	default:
		return "invalid_media"
	}
}

func outputFilename(att service.MediaAttachment, idx int, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	mime := media.NormalizeMIME(mimeType)
	if mime == "" {
		mime = media.NormalizeMIME(att.MimeType)
	}
	typ := canonicalOutputType(mime)
	ext := ".bin"
	if mime != "" {
		ext = media.ExtensionForMIME(mime)
	}
	return fmt.Sprintf("%s-%d%s", typ, idx, ext)
}

func outputNote(filename, reason, channelName string) string {
	if strings.Contains(reason, "no canal ") {
		return fmt.Sprintf(`[Anexo %q não enviado: %s.]`, filename, reason)
	}
	return fmt.Sprintf(`[Anexo %q não enviado: %s no canal %s.]`, filename, reason, channelName)
}

func validOutputURL(raw string) bool {
	u, err := url.Parse(raw)
	return raw == strings.TrimSpace(raw) && err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func validMediaOrigin(base string) bool {
	origin, err := url.Parse(base)
	return err == nil && origin.Hostname() != "" && (origin.Scheme == "https" || origin.Scheme == "http") &&
		origin.User == nil && (origin.Path == "" || origin.Path == "/") &&
		origin.RawQuery == "" && origin.Fragment == ""
}

// outputLogMIME logs only known, normalized MIME types.
func outputLogMIME(raw string) string {
	m := media.NormalizeMIME(raw)
	if m == "" || len(m) > 128 {
		return ""
	}
	for _, r := range m {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '/' || r == '.' || r == '+' || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	slash := strings.IndexByte(m, '/')
	if slash <= 0 || slash == len(m)-1 || strings.IndexByte(m[slash+1:], '/') >= 0 {
		return ""
	}
	// Keep HTML visible in rejection logs even though it is not a supported attachment.
	if m != "text/html" && media.ExtensionForMIME(m) == ".bin" {
		return ""
	}
	return m
}

func outputLogType(raw string) string {
	switch t := strings.ToLower(strings.TrimSpace(raw)); t {
	case "image", "video", "audio", "document":
		return t
	default:
		return ""
	}
}

func outputLogIdentity(att service.MediaAttachment, detectedMIME string) (string, string) {
	mimeType := outputLogMIME(detectedMIME)
	if mimeType == "" {
		mimeType = outputLogMIME(att.MimeType)
	}
	return outputLogType(media.TypeForMIME(mimeType, att.Type)), mimeType
}

func outputLogFields(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) []zap.Field {
	fields := append(logMessageIDField(input.MessageID),
		zap.String("conversation_id", input.ConversationID),
		zap.String("channel_type", channelType),
		zap.Int("attachment_index", idx),
		zap.String("reason", reason),
	)
	if typ = outputLogType(typ); typ != "" {
		fields = append(fields, zap.String("type", typ))
	}
	if mimeType = outputLogMIME(mimeType); mimeType != "" {
		fields = append(fields, zap.String("mime_type", mimeType))
	}
	return fields
}

func (uc *GenerateAIResponseUseCase) logOutputSkipped(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_skipped", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) logOutputRejected(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_rejected", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) collectOutputCandidates(
	ctx context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]outputCandidate, []string) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	var candidates []outputCandidate
	var notes []string
	for _, issue := range issues {
		notes = append(notes, outputNote(fmt.Sprintf("anexo-%d", issue.Index), "mídia inválida", channelName))
		uc.logOutputSkipped(input, channelType, issue.Index, "", "", outputIssueReason(issue.Reason))
	}
	remaining := media.MaxMediaBytes
	originOK := validMediaOrigin(uc.mediaBase)
	for i, att := range attachments {
		idx := i + 1
		data := att.Data
		declaredMime := att.MimeType
		logType, logMime := outputLogIdentity(att, "")
		// Without a media store nothing can be persisted: refuse before any
		// GET or validation and report the storage note.
		if uc.mediaStore == nil {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "armazenamento de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "storage_unavailable")
			continue
		}
		if len(data) == 0 && att.URL != "" {
			if !validOutputURL(att.URL) {
				notes = append(notes, outputNote(outputFilename(att, idx, ""), "URL inválida", channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_url")
				continue
			}
			if remaining <= 0 {
				notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "tamanho acima do limite", channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, "too_large")
				continue
			}
			fetched, _, err := media.FetchMediaWithPolicyLimit(ctx, att.URL, att.Filename, uc.egressPolicy, min(remaining, media.MaxMediaBytes))
			if err != nil {
				reason, text := "download_failed", "falha ao obter o arquivo"
				if stderrors.Is(err, media.ErrTooLarge) {
					reason, text = "too_large", "tamanho acima do limite"
				}
				notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), text, channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, reason)
				continue
			}
			data = fetched
		}
		if len(data) == 0 {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "mídia inválida", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_media")
			continue
		}
		if len(data) > remaining {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "tamanho acima do limite", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "too_large")
			continue
		}
		mimeType, allowed := media.ValidateOutputMedia(declaredMime, data)
		logType, logMime = outputLogIdentity(att, mimeType)
		if !allowed {
			notes = append(notes, outputNote(outputFilename(att, idx, mimeType), "MIME incompatível ou conteúdo ativo não permitido", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "mime_rejected")
			continue
		}
		filename := outputFilename(att, idx, mimeType)
		if !originOK {
			notes = append(notes, outputNote(filename, "origem pública de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "media_origin_unavailable")
			continue
		}
		key := fmt.Sprintf("attachments/%s/ai/%s%s", input.TenantID, uuid.New().String(), media.ExtensionForMIME(mimeType))
		in := &AttachmentInput{
			Type: canonicalOutputType(mimeType), URL: media.ProxyURL(uc.mediaBase, key),
			Filename: filename, MimeType: mimeType, SizeBytes: int64(len(data)),
		}
		if err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
			URL: in.URL, Type: in.Type, MimeType: in.MimeType, Filename: in.Filename, SizeBytes: in.SizeBytes,
		}); err != nil {
			notes = append(notes, outputNote(filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, idx, logType, logMime, "capability_rejected")
			continue
		}
		remaining -= len(data)
		candidates = append(candidates, outputCandidate{input: in, index: idx, key: key, data: data})
	}
	return candidates, notes
}
