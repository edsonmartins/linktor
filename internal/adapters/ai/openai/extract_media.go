package openai

import (
	"fmt"
	"mime"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// resolveChatMedia resolves the alternatives of one output media candidate
// (R6): URLs first — data URLs included — then inline data, and the first
// success wins. An HTTP(S) URL needs a hostname and carries no userinfo nor
// fragment; it is never downloaded here. Inline bytes decode within the
// available balance before allocating (media.ParseBase64DataURL /
// media.DecodeBase64) and require a concrete detected MIME
// (media.ResolveInlineMIME) with the declared MIME or data URL header as
// metadata; a declared MIME never rescues undetectable bytes, and no MIME is
// invented from extensions or hints. The returned reason is closed:
// "undetectable_mime" when bytes decoded without a detectable MIME and no
// alternative succeeded, "invalid_media" otherwise (insufficient balance
// included).
func resolveChatMedia(meta custombody.OutputMedia, urls, inline []string, balance int) (custombody.OutputMedia, string) {
	declared := media.NormalizeMIME(meta.MIME)
	undetectable := false
	tryInline := func(raw string) (custombody.OutputMedia, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return custombody.OutputMedia{}, false
		}
		var data []byte
		var dataMIME string
		var ok bool
		if strings.HasPrefix(raw, "data:") {
			dataMIME, data, ok = media.ParseBase64DataURL(raw, balance)
		} else {
			data, ok = media.DecodeBase64(raw, balance)
		}
		if !ok {
			return custombody.OutputMedia{}, false
		}
		candidate := declared
		if candidate == "" {
			candidate = dataMIME
		}
		resolvedMIME, ok := media.ResolveInlineMIME(candidate, data)
		if !ok {
			undetectable = true
			return custombody.OutputMedia{}, false
		}
		cand := meta
		cand.MIME, cand.Data, cand.URL = resolvedMIME, data, ""
		return cand, true
	}
	for _, raw := range urls {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "data:") {
			if cand, ok := tryInline(raw); ok {
				return cand, ""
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
		return cand, ""
	}
	for _, raw := range inline {
		if cand, ok := tryInline(raw); ok {
			return cand, ""
		}
	}
	reason := "invalid_media"
	if undetectable {
		reason = "undetectable_mime"
	}
	return custombody.OutputMedia{}, reason
}

// outputAttachment converts one resolved media item of either style into the
// response attachment (R6) without redecoding bytes: the normalized valid MIME
// is the metadata — a known audio Format is the metadata fallback when nothing
// declared one — the type comes from media.TypeForMIME or the preserved hint
// for URL-only references, the filename is media.SafeFilename or the
// <type>-<index><ext> fallback, and SizeBytes is the byte count carried.
func outputAttachment(meta custombody.OutputMedia, index int) service.MediaAttachment {
	mimeType := media.NormalizeMIME(meta.MIME)
	if mimeType == "" {
		mimeType = media.NormalizeMIME(formatStringToMIME(meta.Format))
	}
	attachmentType := media.TypeForMIME(mimeType, meta.Kind)
	filename := media.SafeFilename(meta.Filename)
	if filename == "" {
		filename = fmt.Sprintf("%s-%d%s", attachmentType, index, media.ExtensionForMIME(mimeType))
	}
	return service.MediaAttachment{
		Type:      attachmentType,
		MimeType:  mimeType,
		Filename:  filename,
		URL:       meta.URL,
		Data:      meta.Data,
		SizeBytes: int64(len(meta.Data)),
	}
}

// formatStringToMIME maps the metadata Format of a resolved item to a MIME:
// the known audio formats (wav/mp3) and any value already carrying a MIME
// shape. It never invents a MIME from an extension or a hint.
func formatStringToMIME(format string) string {
	format = strings.TrimSpace(format)
	switch strings.ToLower(format) {
	case "wav":
		return "audio/wav"
	case "mp3":
		return "audio/mpeg"
	}
	if strings.Contains(format, "/") {
		return format
	}
	return ""
}

// logOutputIssues records the discards of a total rejection (R9): one
// ai_output_attachment_skipped event per issue with only the 1-based index and
// the closed reason — never URL, bytes, raw MIME or credential. On the success
// path the issues travel to V4 through the response instead.
func logOutputIssues(issues []service.OutputAttachmentIssue) {
	for _, issue := range issues {
		logger.Warn("ai_output_attachment_skipped",
			zap.Int("attachment_index", issue.Index),
			zap.String("reason", issue.Reason),
		)
	}
}
