// Package upstreamerr builds sanitized error diagnostics for dedicated AI
// gateways (OpenRouter, Opencode Go/Zen): upstream bodies never expose the API
// key and are truncated before reaching logs or responses.
package upstreamerr

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/egress"
)

const MaxDiagnosticRunes = 512

// MaxErrorBodyBytes is the read budget dedicated AI adapters give non-200
// upstream bodies, including envelope overhead.
const MaxErrorBodyBytes = 8 * 1024

// UpstreamError is a sanitized upstream failure: the HTTP status when known
// and the upstream body with the API key redacted and truncated.
type UpstreamError struct {
	StatusCode int    // HTTP status of the failure; 0 when it carries none
	Body       string // sanitized: API key redacted, truncated to MaxDiagnosticRunes runes
}

// New builds a sanitized upstream error. apiKey is normalized with
// egress.NormalizeAPIKey before redaction so the effective value sent in the
// Authorization header (net/http trims trailing spaces/tabs) is always found.
func New(statusCode int, body, apiKey string) *UpstreamError {
	return &UpstreamError{StatusCode: statusCode, Body: sanitize(body, apiKey)}
}

// Wrap extracts the status from the "API error (<status>): " prefix produced by
// openai.Client when present; the remaining text (or the whole err.Error()
// when there is no prefix) becomes the sanitized Body. StatusCode is 0 when no
// prefix is present. apiKey is normalized like New.
func Wrap(err error, apiKey string) *UpstreamError {
	text := err.Error()
	statusCode := 0
	if rest, ok := strings.CutPrefix(text, "API error ("); ok {
		if end := strings.Index(rest, "): "); end >= 0 {
			if code, parseErr := strconv.Atoi(rest[:end]); parseErr == nil {
				statusCode = code
				text = rest[end+len("): "):]
			}
		}
	}
	return New(statusCode, text, apiKey)
}

// Error returns "API error (<status>): <body>" when the error carries a status,
// or the sanitized body alone when it carries none.
func (e *UpstreamError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.Body)
	}
	return e.Body
}

// SanitizedUpstreamDiagnostic is the text safe for logs and responses; it
// equals Error.
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string { return e.Error() }

// sanitize redacts the effective API key from text and truncates it to
// MaxDiagnosticRunes runes.
func sanitize(text, apiKey string) string {
	if key := egress.NormalizeAPIKey(apiKey); key != "" {
		text = strings.ReplaceAll(text, key, "[redacted]")
	}
	if utf8.RuneCountInString(text) > MaxDiagnosticRunes {
		text = string([]rune(text)[:MaxDiagnosticRunes])
	}
	return text
}
