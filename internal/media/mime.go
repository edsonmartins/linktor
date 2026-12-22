package media

import (
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
)

// NormalizeMIME lowercases a MIME type, strips parameters and maps common
// aliases to one canonical form.
func NormalizeMIME(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "audio/mp3":
		return "audio/mpeg"
	case "audio/x-wav":
		return "audio/wav"
	case "image/jpg":
		return "image/jpeg"
	default:
		return m
	}
}

// ExtensionForMIME returns a deterministic file extension for known media types.
func ExtensionForMIME(mimeType string) string {
	switch NormalizeMIME(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4":
		return ".m4a"
	case "audio/webm":
		return ".webm"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "text/plain":
		return ".txt"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

// DetectMIME returns the concrete MIME inferred from bytes. Generic
// application/octet-stream (unknown) is not a detectable MIME. WebM containers
// are refined by their Tracks element so audio-only WebM is audio/webm instead
// of the video/webm mimetype.Detect reports for every WebM.
func DetectMIME(data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	detected := NormalizeMIME(mimetype.Detect(data).String())
	if detected == "" || detected == "application/octet-stream" {
		return "", false
	}
	if detected == "video/webm" {
		if refined, ok := webmMIME(data); ok {
			detected = refined
		}
	}
	return detected, true
}

// ResolveInlineMIME is the shared validity rule for inline media bytes: a
// concrete detected MIME is required. A concrete declared MIME is metadata and
// is kept so callers can verify it against the bytes before upload.
func ResolveInlineMIME(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared == "" || declared == "application/octet-stream" {
		return detected, true
	}
	return declared, true
}

// TypeForMIME derives the canonical attachment type from the MIME; an already
// canonical hint is preserved when there is no MIME (URL-only references).
func TypeForMIME(mime, hint string) string {
	if NormalizeMIME(mime) != "" {
		return CanonicalType(mime)
	}
	switch hint = strings.ToLower(strings.TrimSpace(hint)); hint {
	case "image", "video", "audio", "document":
		return hint
	}
	return ""
}

// CanonicalType derives image|video|audio|document from a MIME type or
// preserves a type that is already canonical.
func CanonicalType(mimeType string) string {
	m := NormalizeMIME(mimeType)
	switch m {
	case "image", "video", "audio", "document":
		return m
	}
	return storage.AttachmentTypeFromMime(m)
}

// ValidateOutputMedia detects the effective MIME from bytes and enforces the
// untrusted-output policy: concrete detected MIME, declared metadata must match
// when concrete, and only reviewed non-active MIME families are allowed inline.
func ValidateOutputMedia(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared != "" && declared != "application/octet-stream" && declared != detected {
		return detected, false
	}
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"audio/wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm",
		"video/mp4", "video/webm", "video/quicktime", "text/plain":
		return detected, true
	default:
		return detected, false
	}
}
