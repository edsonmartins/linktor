package plugin

const mib = 1 << 20

func rule(t ContentType, maxBytes int64, mimes ...string) MediaRule {
	return MediaRule{Type: t, MimeTypes: mimes, MaxSizeBytes: maxBytes}
}

func groupRule(maxItems int, types ...ContentType) MediaGroupRule {
	return MediaGroupRule{Types: types, MaxItems: maxItems}
}

var (
	capWhatsApp = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: true, SupportsReplies: true, SupportsForwarding: true,
		MaxMessageLength: 65536,
		MaxMediaSize:     64 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/webp",
			"video/mp4", "video/3gpp",
			"audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg",
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 16*mib, "image/jpeg", "image/png", "image/webp"),
			rule(ContentTypeVideo, 16*mib, "video/mp4", "video/3gpp"),
			rule(ContentTypeAudio, 16*mib, "audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg"),
			rule(ContentTypeDocument, 64*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
	}

	capWhatsAppOfficial = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
			ContentTypeTemplate, ContentTypeInteractive,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: true,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: false,
		SupportsReactions: true, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength: 4096,
		MaxMediaSize:     64 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png",
			"audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg",
			"video/mp4", "video/3gp",
			"application/pdf", "application/vnd.ms-powerpoint", "application/msword",
			"application/vnd.ms-excel",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.openxmlformats-officedocument.presentationml.presentation",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"text/plain",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 5*mib, "image/jpeg", "image/png"),
			rule(ContentTypeVideo, 16*mib, "video/mp4", "video/3gp"),
			rule(ContentTypeAudio, 16*mib, "audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg"),
			rule(ContentTypeDocument, 64*mib,
				"application/pdf", "application/vnd.ms-powerpoint", "application/msword",
				"application/vnd.ms-excel",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				"application/vnd.openxmlformats-officedocument.presentationml.presentation",
				"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
				"text/plain"),
		},
	}

	capTelegram = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation, ContentTypeContact,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: false, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength: 4096,
		MaxMediaSize:     20 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "image/webp",
			"video/mp4",
			"audio/mpeg", "audio/ogg", "audio/mp4",
			"application/pdf", "application/zip", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 5*mib, "image/jpeg", "image/png", "image/gif", "image/webp"),
			rule(ContentTypeVideo, 20*mib, "video/mp4"),
			rule(ContentTypeAudio, 20*mib, "audio/mpeg", "audio/ogg", "audio/mp4"),
			rule(ContentTypeDocument, 20*mib, "application/pdf", "application/zip",
				"application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(10, ContentTypeImage, ContentTypeVideo),
			groupRule(10, ContentTypeDocument),
			groupRule(10, ContentTypeAudio),
		},
	}

	capEmail = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{ContentTypeText, ContentTypeDocument},
		SupportsMedia:         true, SupportsTemplates: true, SupportsReplies: true,
		MaxMessageLength:  0,
		MaxMediaSize:      18 * mib, // teto bruto por arquivo
		MaxAttachments:    10,
		MaxTotalMediaSize: 25 * mib, // mensagem inteira (anexos em Base64 + corpo)
		SupportedMediaTypes: []string{
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.ms-excel",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"image/jpeg", "image/png", "image/gif",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 18*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeDocument, 18*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				"application/vnd.ms-excel",
				"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"),
		},
	}

	capSMS = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{ContentTypeText, ContentTypeImage},
		SupportsMedia:         true,
		MaxMessageLength:      1600,
		MaxMediaSize:          5 * mib,
		MaxAttachments:        10,
		MaxTotalMediaSize:     5 * mib, // corpo + anexos na mesma MMS
		SupportedMediaTypes:   []string{"image/jpeg", "image/png", "image/gif"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 0, "image/jpeg", "image/png", "image/gif"),
		},
	}

	capRCS = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo,
			ContentTypeDocument, ContentTypeLocation, ContentTypeInteractive,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: false,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: true, SupportsForwarding: false,
		MaxMessageLength:  3072,
		MaxMediaSize:      64 * mib,
		MaxAttachments:    1,
		MaxTotalMediaSize: 64 * mib,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif",
			"video/mp4", "video/3gpp",
			"audio/mp3", "audio/aac",
			"application/pdf",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeVideo, 64*mib, "video/mp4", "video/3gpp"),
			rule(ContentTypeAudio, 64*mib, "audio/mp3", "audio/aac"),
			rule(ContentTypeDocument, 64*mib, "application/pdf"),
		},
	}

	capFacebook = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
			ContentTypeDocument, ContentTypeLocation,
		},
		SupportsMedia: true, SupportsLocation: true, SupportsTemplates: true,
		SupportsInteractive: true, SupportsReadReceipts: true, SupportsTypingIndicator: true,
		SupportsReactions: false, SupportsReplies: false, SupportsForwarding: false,
		MaxMessageLength: 2000,
		MaxMediaSize:     25 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "video/mp4", "audio/mpeg", "application/pdf",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 8*mib, "image/jpeg", "image/png", "image/gif"),
			rule(ContentTypeVideo, 25*mib, "video/mp4"),
			rule(ContentTypeAudio, 25*mib, "audio/mpeg"),
			rule(ContentTypeDocument, 25*mib, "application/pdf"),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(30, ContentTypeImage),
		},
	}

	capInstagram = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio,
		},
		SupportsMedia: true, SupportsReadReceipts: true, SupportsReactions: true,
		MaxMessageLength: 1000,
		MaxMediaSize:     25 * mib,
		MaxAttachments:   1,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "video/mp4", "audio/mp4", "*/*",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 8*mib, "image/jpeg", "image/png"),
			rule(ContentTypeVideo, 25*mib, "video/mp4"),
			rule(ContentTypeAudio, 25*mib, "audio/mp4"),
			rule(ContentTypeDocument, 25*mib),
		},
		MediaGroupRules: []MediaGroupRule{
			groupRule(10, ContentTypeImage),
		},
	}

	capWebChat = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeDocument,
		},
		SupportsMedia: true, SupportsInteractive: true, SupportsReadReceipts: true,
		SupportsTypingIndicator: true, SupportsReplies: true,
		MaxMessageLength: 4096,
		MaxMediaSize:     10 * mib,
		MaxAttachments:   5,
		SupportedMediaTypes: []string{
			"image/jpeg", "image/png", "image/gif", "image/webp",
			"application/pdf", "application/msword",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 10*mib, "image/jpeg", "image/png", "image/gif", "image/webp"),
			rule(ContentTypeDocument, 10*mib, "application/pdf", "application/msword",
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
		},
	}

	capTeams = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:       true,
		MaxMediaSize:        64 * mib,
		MaxAttachments:      10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capSlack = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:       true,
		MaxMediaSize:        64 * mib,
		MaxAttachments:      10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capMattermost = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:       true,
		MaxMediaSize:        64 * mib,
		MaxAttachments:      10,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capDireto = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:       true,
		MaxMediaSize:        25 * mib,
		MaxAttachments:      1,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 25*mib), rule(ContentTypeVideo, 25*mib),
			rule(ContentTypeAudio, 25*mib), rule(ContentTypeDocument, 25*mib),
		},
	}

	// capWhatsAppRemotePlan is only the outbound planning profile for the
	// Linktor Bridge channel. The bridge adapter keeps its own dynamic
	// GetChannelInfo and stays out of the static CapabilitiesFor table; outbound
	// still plans one unit per attachment instead of dropping files.
	capWhatsAppRemotePlan = &ChannelCapabilities{
		SupportedContentTypes: []ContentType{
			ContentTypeText, ContentTypeImage, ContentTypeVideo, ContentTypeAudio, ContentTypeDocument,
		},
		SupportsMedia:       true,
		MaxMessageLength:    65536,
		MaxMediaSize:        64 * mib,
		MaxAttachments:      1,
		SupportedMediaTypes: []string{"*/*"},
		MediaRules: []MediaRule{
			rule(ContentTypeImage, 64*mib), rule(ContentTypeVideo, 64*mib),
			rule(ContentTypeAudio, 64*mib), rule(ContentTypeDocument, 64*mib),
		},
	}

	capabilitiesTable = map[string]*ChannelCapabilities{
		"whatsapp":            capWhatsApp,
		"whatsapp_unofficial": capWhatsApp,
		"whatsapp_official":   capWhatsAppOfficial,
		"telegram":            capTelegram,
		"email":               capEmail,
		"sms":                 capSMS,
		"rcs":                 capRCS,
		"facebook":            capFacebook,
		"instagram":           capInstagram,
		"webchat":             capWebChat,
		"teams":               capTeams,
		"slack":               capSlack,
		"mattermost":          capMattermost,
		"direto":              capDireto,
	}
)

// CapabilitiesFor returns the central capability definition for a channel type.
// Unknown types (including whatsapp_remote, whose adapter is dynamic) return nil.
func CapabilitiesFor(channelType string) *ChannelCapabilities {
	return capabilitiesTable[channelType]
}

// BridgeCapabilities returns the outbound planning profile for the
// whatsapp_remote bridge channel.
func BridgeCapabilities() *ChannelCapabilities { return capWhatsAppRemotePlan }

// DeliveryCapabilitiesFor shares the bridge delivery profile without adding
// the bridge to the static adapter table.
func DeliveryCapabilitiesFor(channelType string) *ChannelCapabilities {
	if channelType == string(ChannelTypeWhatsAppRemote) {
		return BridgeCapabilities()
	}
	return CapabilitiesFor(channelType)
}
