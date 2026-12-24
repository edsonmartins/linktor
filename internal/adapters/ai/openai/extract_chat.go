package openai

import (
	"encoding/json"
	"strings"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// extractChat decodes the first choice of a custom Chat Completions envelope
// into the completion response (R6 -> A3). It consumes resolveChatMedia,
// outputAttachment and logOutputIssues. The model argument is the normalized
// credential: the concatenated text must never contain it (R9) and the error
// never echoes it. In-band error semantics (OpenRouter) are not activated: no
// error field is ever read.
func extractChat(raw json.RawMessage, model string) (*service.CompletionResponse, error) {
	var envelope chatOutEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, custombody.ErrInvalidResponse
	}
	if len(envelope.Choices) == 0 {
		return nil, custombody.ErrInvalidResponse
	}

	var text strings.Builder
	var attachments []service.MediaAttachment
	var issues []service.OutputAttachmentIssue
	balance := media.MaxMediaBytes
	index := 0

	// addCandidate resolves one media candidate (1-based index) and appends the
	// attachment or its discard issue; the balance only decreases by accepted
	// bytes, so discarded candidates never consume it.
	addCandidate := func(meta custombody.OutputMedia, urls, inline []string) {
		index++
		resolved, reason := resolveChatMedia(meta, urls, inline, balance)
		if reason != "" {
			issues = append(issues, service.OutputAttachmentIssue{Index: index, Reason: reason})
			return
		}
		attachments = append(attachments, outputAttachment(resolved, index))
		balance -= len(resolved.Data)
	}
	// discardCandidate records a media candidate that could not be decoded.
	discardCandidate := func(reason string) {
		index++
		issues = append(issues, service.OutputAttachmentIssue{Index: index, Reason: reason})
	}
	// handlePart processes one content array element.
	handlePart := func(part chatOutPart) {
		typ := strings.ToLower(strings.TrimSpace(part.Type))
		if typ == "text" {
			text.WriteString(part.Text)
			return
		}
		if typ == "annotations" || typ == "url_citation" || typ == "file_citation" {
			return
		}
		meta := chatOutPartOutputMedia(&part)
		urls, inline := chatOutPartSources(&part)
		kind := chatOutPartKind(typ)
		if kind == "" {
			// Generic part: only with a concrete MIME and a media source,
			// never an arbitrary URL.
			mime := media.NormalizeMIME(meta.MIME)
			if mime == "" || !chatOutHasSource(urls, inline) {
				return
			}
			kind = media.TypeForMIME(mime, "")
		}
		meta.Kind = kind
		addCandidate(meta, urls, inline)
	}

	msg := envelope.Choices[0].Message
	if trimmed := strings.TrimSpace(string(msg.Content)); trimmed != "" {
		var asString string
		if err := json.Unmarshal(msg.Content, &asString); err == nil {
			text.WriteString(asString)
		} else {
			var parts []json.RawMessage
			if err := json.Unmarshal(msg.Content, &parts); err != nil {
				discardCandidate("invalid_part")
			} else {
				for _, rawPart := range parts {
					var part chatOutPart
					if err := json.Unmarshal(rawPart, &part); err != nil {
						if !chatOutTextOrExcluded(rawPart) {
							discardCandidate("invalid_part")
						}
						continue
					}
					handlePart(part)
				}
			}
		}
	}
	if raw := msg.Audio; len(raw) > 0 && string(raw) != "null" {
		var audio chatOutMedia
		if err := json.Unmarshal(raw, &audio); err != nil {
			discardCandidate("invalid_part")
		} else {
			addCandidate(
				custombody.OutputMedia{Kind: "audio", MIME: audio.MimeType, Format: chatOutFormatString(audio.Format), Filename: audio.Filename},
				[]string{audio.URL},
				[]string{audio.Data, audio.FileData},
			)
		}
	}
	if raw := msg.Images; len(raw) > 0 && string(raw) != "null" {
		var images []json.RawMessage
		if err := json.Unmarshal(raw, &images); err != nil {
			discardCandidate("invalid_part")
		} else {
			for _, rawImage := range images {
				var image chatOutImage
				if err := json.Unmarshal(rawImage, &image); err != nil {
					discardCandidate("invalid_part")
					continue
				}
				addCandidate(
					custombody.OutputMedia{Kind: "image", MIME: image.MimeType, Filename: image.Filename},
					[]string{image.URL, string(image.ImageURL)},
					nil,
				)
			}
		}
	}

	if model != "" && strings.Contains(text.String(), model) {
		return nil, custombody.ErrCredentialLeak
	}
	content := text.String()
	if strings.TrimSpace(content) == "" && len(attachments) == 0 {
		logOutputIssues(issues)
		return nil, custombody.ErrInvalidResponse
	}

	return &service.CompletionResponse{
		Content:          content,
		Model:            envelope.Model,
		PromptTokens:     envelope.Usage.PromptTokens,
		CompTokens:       envelope.Usage.CompletionTokens,
		TokensUsed:       envelope.Usage.TotalTokens,
		FinishReason:     envelope.Choices[0].FinishReason,
		Attachments:      attachments,
		AttachmentIssues: issues,
	}, nil
}

// chatOutEnvelope is the private completion envelope: model, the choices (only
// the first is decoded) and the token usage. An in-band error field is never
// read, so OpenRouter error semantics stay off.
type chatOutEnvelope struct {
	Model   string          `json:"model"`
	Choices []chatOutChoice `json:"choices"`
	Usage   Usage           `json:"usage"`
}

type chatOutChoice struct {
	FinishReason string         `json:"finish_reason"`
	Message      chatOutMessage `json:"message"`
}

type chatOutMessage struct {
	Content json.RawMessage `json:"content"`
	Audio   json.RawMessage `json:"audio"`
	Images  json.RawMessage `json:"images"`
}

// chatOutPart is one element of a Chat Completions content array. Media fields
// may appear directly or inside the nested containers; the *_url fields accept
// a string or {"url":...}. A wrong-typed field fails the decode so the part is
// discarded as invalid_part instead of invalidating its siblings.
type chatOutPart struct {
	Type       string              `json:"type"`
	Text       string              `json:"text"`
	ImageURL   custombody.URLValue `json:"image_url"`
	AudioURL   custombody.URLValue `json:"audio_url"`
	VideoURL   custombody.URLValue `json:"video_url"`
	URL        string              `json:"url"`
	FileURL    string              `json:"file_url"`
	Data       string              `json:"data"`
	FileData   string              `json:"file_data"`
	Format     json.RawMessage     `json:"format"`
	MimeType   string              `json:"mime_type"`
	Filename   string              `json:"filename"`
	Audio      *chatOutMedia       `json:"audio"`
	InputAudio *chatOutMedia       `json:"input_audio"`
	File       *chatOutMedia       `json:"file"`
	InputFile  *chatOutMedia       `json:"input_file"`
	OutputFile *chatOutMedia       `json:"output_file"`
}

// chatOutMedia is a nested media container (audio/input_audio/file/...) or the
// message-level audio.
type chatOutMedia struct {
	URL      string          `json:"url"`
	FileURL  string          `json:"file_url"`
	Data     string          `json:"data"`
	FileData string          `json:"file_data"`
	Format   json.RawMessage `json:"format"`
	MimeType string          `json:"mime_type"`
	Filename string          `json:"filename"`
}

// chatOutImage is one element of message.images.
type chatOutImage struct {
	ImageURL custombody.URLValue `json:"image_url"`
	URL      string              `json:"url"`
	MimeType string              `json:"mime_type"`
	Filename string              `json:"filename"`
}

// chatOutPartKind returns the fixed attachment kind of a known media part type;
// "" means the type is not a known media type and gets generic handling.
func chatOutPartKind(typ string) string {
	switch typ {
	case "image_url", "image", "input_image":
		return "image"
	case "audio", "input_audio", "output_audio", "audio_url":
		return "audio"
	case "file", "input_file", "output_file", "file_url":
		return "document"
	case "video", "video_url", "input_video", "output_video":
		return "video"
	default:
		return ""
	}
}

// chatOutPartSources gathers the URL and inline-data alternatives of a part:
// direct fields first, then the nested containers, so an invalid alternative
// never hides a valid one.
func chatOutPartSources(part *chatOutPart) (urls, inline []string) {
	urls = []string{string(part.ImageURL), string(part.AudioURL), string(part.VideoURL), part.URL, part.FileURL}
	inline = []string{part.Data, part.FileData}
	for _, nested := range chatOutNested(part) {
		urls = append(urls, nested.URL, nested.FileURL)
		inline = append(inline, nested.Data, nested.FileData)
	}
	return urls, inline
}

// chatOutPartOutputMedia merges the metadata of a part: direct fields win, the
// nested containers fill the gaps (only one is normally present).
func chatOutPartOutputMedia(part *chatOutPart) custombody.OutputMedia {
	meta := custombody.OutputMedia{MIME: part.MimeType, Format: chatOutFormatString(part.Format), Filename: part.Filename}
	for _, nested := range chatOutNested(part) {
		if meta.MIME == "" {
			meta.MIME = nested.MimeType
		}
		if meta.Format == "" {
			meta.Format = chatOutFormatString(nested.Format)
		}
		if meta.Filename == "" {
			meta.Filename = nested.Filename
		}
	}
	return meta
}

// chatOutNested returns the non-nil nested media containers of a part, in a
// stable order.
func chatOutNested(part *chatOutPart) []*chatOutMedia {
	var out []*chatOutMedia
	for _, nested := range []*chatOutMedia{part.Audio, part.InputAudio, part.File, part.InputFile, part.OutputFile} {
		if nested != nil {
			out = append(out, nested)
		}
	}
	return out
}

func chatOutHasSource(urls, inline []string) bool {
	for _, u := range urls {
		if strings.TrimSpace(u) != "" {
			return true
		}
	}
	for _, d := range inline {
		if strings.TrimSpace(d) != "" {
			return true
		}
	}
	return false
}

// chatOutFormatString extracts a format token from a JSON string or {"type":...}.
func chatOutFormatString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Type
	}
	return ""
}

// chatOutTextOrExcluded reports whether a part that failed to decode is a text
// or annotation/citation part, which never count as media candidates.
func chatOutTextOrExcluded(raw json.RawMessage) bool {
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(probe.Type)) {
	case "text", "annotations", "url_citation", "file_citation":
		return true
	}
	return false
}
