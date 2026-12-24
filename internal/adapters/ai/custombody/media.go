package custombody

import (
	"mime"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/media"
)

// OutputMedia is one structurally valid media item extracted from a Responses
// payload, in response order.
type OutputMedia struct {
	Kind     string
	URL      string
	MIME     string
	Format   string
	Filename string
	Data     []byte
}

// MediaDiscard reports one media item discarded during validation/extraction.
type MediaDiscard struct {
	Index  int
	Reason string
}

// ValidateResponsesAndMedia validates and extracts media in one pass. Validity
// of inline bytes requires a concrete MIME detected from the bytes
// (media.ResolveInlineMIME), the same rule the Chat extractor uses.
func ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error) {
	if resp.Error != nil || resp.Status == "failed" {
		return nil, nil, ErrResponseFailed
	}
	hasText := resp.OutputText != nil
	for _, item := range resp.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" {
				if part.Text == nil {
					return nil, nil, ErrInvalidResponse
				}
				hasText = true // an explicit empty string is valid
			}
		}
	}
	if apiKey != "" && strings.Contains(resp.Text(), apiKey) {
		return nil, nil, ErrCredentialLeak
	}
	var files []OutputMedia
	var discarded []MediaDiscard
	remaining, index := media.MaxMediaBytes, 0
	add := func(meta OutputMedia, urls, datas []string) {
		index++
		declared := media.NormalizeMIME(meta.MIME)
		undetectable := false
		tryInline := func(raw string) bool {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				return false
			}
			// Responses audio data URLs have their own encoded-size ceiling
			// (50 MiB), checked before decoding; another alternative in the
			// same item may still be valid.
			if meta.Kind == "audio" && strings.HasPrefix(raw, "data:") && len(raw) > media.ResponsesAudioMaxBytes {
				return false
			}
			var data []byte
			var dataMime string
			var ok bool
			if strings.HasPrefix(raw, "data:") {
				dataMime, data, ok = media.ParseBase64DataURL(raw, remaining)
			} else {
				data, ok = media.DecodeBase64(raw, remaining)
			}
			if !ok {
				return false
			}
			mime, ok := media.ResolveInlineMIME(firstMIMEType(declared, dataMime), data)
			if !ok {
				undetectable = true
				return false
			}
			remaining -= len(data)
			cand := meta
			cand.MIME, cand.Data, cand.URL = mime, data, ""
			files = append(files, cand)
			return true
		}
		for _, raw := range urls {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if strings.HasPrefix(raw, "data:") {
				if tryInline(raw) {
					return
				}
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				continue
			}
			cand := meta
			cand.URL = raw
			cand.MIME = ""
			if parsedMIME, _, err := mime.ParseMediaType(declared); err == nil &&
				strings.Contains(parsedMIME, "/") && !strings.Contains(parsedMIME, "*") &&
				parsedMIME != "application/octet-stream" {
				cand.MIME = parsedMIME
			}
			files = append(files, cand)
			return
		}
		for _, raw := range datas {
			if tryInline(raw) {
				return
			}
		}
		reason := "invalid_media"
		if undetectable {
			reason = "undetectable_mime"
		}
		discarded = append(discarded, MediaDiscard{Index: index, Reason: reason})
	}
	for _, item := range resp.Output {
		if item.Type == "image_generation_call" {
			// Only completed generations carry media. Known non-terminal
			// states are ignored (no attachment and no discard/issue); any
			// other state is a malformed item and is reported as such.
			if item.Status == "failed" || item.Status == "in_progress" {
				continue
			}
			var datas []string
			if item.Status == "completed" && item.Result != nil {
				datas = []string{*item.Result}
			}
			add(OutputMedia{Kind: "image"}, nil, datas)
			continue
		}
		for _, p := range item.Content {
			var kind string
			var urls, datas []string
			switch p.Type {
			case "output_image", "input_image", "image_url":
				kind = "image"
				urls = []string{string(p.ImageURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_audio", "output_audio", "audio_url":
				kind = "audio"
				urls = []string{string(p.AudioURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_file", "output_file", "file_url":
				kind = "document"
				urls = []string{string(p.FileURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_video", "output_video", "video_url":
				kind = "video"
				urls = []string{string(p.VideoURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			default:
				continue
			}
			add(OutputMedia{Kind: kind, MIME: p.MimeType, Format: p.FormatMIME(), Filename: p.Filename}, urls, datas)
		}
	}
	if !hasText && len(files) == 0 {
		return nil, discarded, ErrInvalidResponse
	}
	return files, discarded, nil
}

func firstMIMEType(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
