package outbound

import (
	"strings"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/plugin"
)

// DeliveryUnit is one provider delivery produced by planDelivery.
type DeliveryUnit struct {
	Content       Content
	AttachmentIDs []string
	Prelude       bool // Unidade original de texto/conteúdo estruturado, sem UUID de anexo.
	First         bool // Dono original de html_body e do ID externo da mensagem.
	// Err carries a plan-time permanent validation failure for this unit; the
	// worker marks AttachmentIDs failed and continues with the other units.
	Err error
}

func (u DeliveryUnit) progressIDs() []string {
	if u.Prelude {
		return []string{entity.OutboundPreludeID}
	}
	return u.AttachmentIDs
}

// deliveryPrelude uses the original payload, not the pending subset. It is
// called for known channels with attachments only.
func deliveryPrelude(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities) Content {
	if isStructuredContent(raw) {
		return translate(raw).Content
	}
	first := raw.Attachments[0]
	if raw.Content != "" && channelDropsAudioCaption(raw.ChannelType) &&
		mediaTypeForAttachment(first) == MediaAudio &&
		validateAttachment(caps, raw.ChannelType, first, 0) == nil {
		return Text{Body: raw.Content}
	}
	return nil
}

// planDelivery turns the transport payload into ordered delivery units using
// the channel's capabilities. progress is the persisted progress in order
// (position, created_at, id): resolved items are skipped and break contiguous
// groups/batches. Caption belongs only to original attachment index 0.
func planDelivery(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities, progress []entity.AttachmentDeliveryProgress) ([]DeliveryUnit, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw.Attachments) == 0 || caps == nil {
		return []DeliveryUnit{{Content: translate(raw).Content, First: true}}, nil
	}

	resolved := make(map[string]bool, len(progress))
	for _, p := range progress {
		if p.Status != "" && p.Status != "pending" {
			resolved[p.ID] = true
		}
	}
	n := len(raw.Attachments)
	isResolved := func(idx int) bool {
		return raw.Attachments[idx].ID != "" && resolved[raw.Attachments[idx].ID]
	}

	prelude := deliveryPrelude(raw, caps)
	var units []DeliveryUnit
	if prelude != nil && !resolved[entity.OutboundPreludeID] {
		units = append(units, DeliveryUnit{Content: prelude, Prelude: true, First: true})
	}
	batchBody := func(idx int) int64 {
		if idx == 0 && prelude == nil {
			return plugin.DeliveryBodyBytes(raw.ChannelType, raw.Content, raw.Metadata["html_body"])
		}
		return plugin.DeliveryBodyBytes(raw.ChannelType, "", "")
	}
	invalid := make([]error, n)
	for i, att := range raw.Attachments {
		if isResolved(i) {
			continue
		}
		invalid[i] = validateAttachment(caps, raw.ChannelType, att, batchBody(i))
	}

	captionFor := func(idx int) string {
		if prelude != nil || idx != 0 {
			return ""
		}
		return raw.Content
	}
	appendSingle := func(idx int) {
		att := raw.Attachments[idx]
		caption := captionFor(idx)
		media := mediaFromAttachment(att, caption)
		units = append(units, DeliveryUnit{
			Content:       media,
			AttachmentIDs: []string{att.ID},
			First:         idx == 0 && prelude == nil,
		})
	}
	appendBatch := func(idxs []int, startIdx int) {
		if len(idxs) == 1 {
			appendSingle(idxs[0])
			return
		}
		caption := captionFor(startIdx)
		items := make([]Media, 0, len(idxs))
		ids := make([]string, 0, len(idxs))
		for _, idx := range idxs {
			att := raw.Attachments[idx]
			items = append(items, mediaFromAttachment(att, ""))
			ids = append(ids, att.ID)
		}
		units = append(units, DeliveryUnit{
			Content:       MediaGroup{Items: items, Caption: caption},
			AttachmentIDs: ids,
			First:         startIdx == 0 && prelude == nil,
		})
	}
	appendInvalid := func(idx int) {
		units = append(units, DeliveryUnit{
			AttachmentIDs: []string{raw.Attachments[idx].ID},
			First:         idx == 0 && prelude == nil,
			Err:           invalid[idx],
		})
	}

	switch {
	case len(caps.MediaGroupRules) > 0:
		for i := 0; i < n; {
			if isResolved(i) {
				i++
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				i++
				continue
			}
			rule := matchingGroupRule(caps.MediaGroupRules, attachmentType(raw.Attachments[i]))
			if rule == nil {
				appendSingle(i)
				i++
				continue
			}
			idxs := []int{i}
			j := i + 1
			for j < n && len(idxs) < rule.MaxItems && !isResolved(j) && invalid[j] == nil &&
				ruleContainsType(rule, attachmentType(raw.Attachments[j])) {
				idxs = append(idxs, j)
				j++
			}
			appendBatch(idxs, i)
			i = j
		}
	case caps.MaxAttachments > 1:
		for i := 0; i < n; {
			if isResolved(i) {
				i++
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				i++
				continue
			}
			budget := caps.MaxTotalMediaSize
			if budget > 0 {
				budget -= batchBody(i)
			}
			var idxs []int
			var total int64
			j := i
			for j < n && len(idxs) < caps.MaxAttachments {
				if isResolved(j) || invalid[j] != nil {
					break
				}
				att := raw.Attachments[j]
				cost := plugin.AttachmentBudgetBytes(raw.ChannelType, plugin.AttachmentInput{
					SizeBytes: att.SizeBytes, Filename: att.Filename, MimeType: att.MimeType,
				})
				if budget > 0 && len(idxs) > 0 && total+cost > budget {
					break
				}
				idxs = append(idxs, j)
				total += cost
				j++
			}
			appendBatch(idxs, i)
			i = j
		}
	default:
		for i := 0; i < n; i++ {
			if isResolved(i) {
				continue
			}
			if invalid[i] != nil {
				appendInvalid(i)
				continue
			}
			appendSingle(i)
		}
	}

	return units, nil
}

func isStructuredContent(raw *nats.OutboundMessage) bool {
	switch strings.ToLower(raw.ContentType) {
	case "template", "interactive", "reaction":
		return true
	default:
		return false
	}
}

func channelDropsAudioCaption(channelType string) bool {
	return channelType == "whatsapp" || channelType == "whatsapp_unofficial" || channelType == "whatsapp_official"
}

func validateAttachment(caps *plugin.ChannelCapabilities, channelType string, att nats.AttachmentData, bodyBytes int64) error {
	return plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
		URL:       att.URL,
		Type:      att.Type,
		MimeType:  att.MimeType,
		Filename:  att.Filename,
		SizeBytes: att.SizeBytes,
		BodyBytes: bodyBytes,
	})
}

func attachmentType(att nats.AttachmentData) string {
	return plugin.NormalizeAttachmentType(plugin.AttachmentInput{Type: att.Type, MimeType: att.MimeType})
}

func matchingGroupRule(rules []plugin.MediaGroupRule, attType string) *plugin.MediaGroupRule {
	for i := range rules {
		if ruleContainsType(&rules[i], attType) && rules[i].MaxItems > 0 {
			return &rules[i]
		}
	}
	return nil
}

func ruleContainsType(rule *plugin.MediaGroupRule, attType string) bool {
	for _, t := range rule.Types {
		if string(t) == attType {
			return true
		}
	}
	return false
}

func mediaTypeForAttachment(att nats.AttachmentData) MediaType {
	switch attachmentType(att) {
	case string(plugin.ContentTypeImage):
		return MediaImage
	case string(plugin.ContentTypeVideo):
		return MediaVideo
	case string(plugin.ContentTypeAudio):
		return MediaAudio
	default:
		return MediaDocument
	}
}

func mediaFromAttachment(att nats.AttachmentData, caption string) Media {
	return Media{
		Type:     mediaTypeForAttachment(att),
		URL:      att.URL,
		Caption:  caption,
		Filename: att.Filename,
		MimeType: att.MimeType,
	}
}
