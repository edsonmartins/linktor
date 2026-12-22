package media

import (
	"encoding/base64"
	"strings"
)

// MaxMediaBytes caps download/base64 media (64 MiB).
const MaxMediaBytes = 64 << 20

// ResponsesAudioMaxBytes caps the encoded data URL for Responses audio
// (50 MiB), including the data: prefix and base64 payload.
const ResponsesAudioMaxBytes = 50 << 20

// FitsBase64 reports whether raw is canonical base64 (length multiple of 4 and
// no line breaks) whose decoded size is in (0, limit].
func FitsBase64(raw string, limit int) bool {
	if raw == "" || len(raw)%4 != 0 || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	size := base64.StdEncoding.DecodedLen(len(raw))
	if strings.HasSuffix(raw, "==") {
		size -= 2
	} else if strings.HasSuffix(raw, "=") {
		size--
	}
	return size > 0 && size <= limit
}

// DecodeBase64 checks the decoded size before decoding, so oversized payloads
// are rejected without allocating the decoded buffer.
func DecodeBase64(raw string, limit int) ([]byte, bool) {
	if !FitsBase64(raw, limit) {
		return nil, false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// ParseBase64DataURL parses data:<mime>[;param...];base64,<payload> without
// splitting the metadata, so a header with many separators does not allocate
// proportionally to them. The payload limit is checked before decoding.
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil, false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return "", nil, false
	}
	meta := raw[len("data:"):comma]
	if len(meta) < len(";base64") || !strings.EqualFold(meta[len(meta)-len(";base64"):], ";base64") {
		return "", nil, false
	}
	if semi := strings.IndexByte(meta, ';'); semi > 0 {
		declared = strings.TrimSpace(meta[:semi])
	}
	data, ok = DecodeBase64(raw[comma+1:], limit)
	if !ok {
		return "", nil, false
	}
	return declared, data, true
}