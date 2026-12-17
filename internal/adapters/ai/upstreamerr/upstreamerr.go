// Package upstreamerr builds sanitized error diagnostics for dedicated AI
// gateways (OpenRouter, Opencode Go/Zen): upstream bodies never expose the API
// key and are truncated before reaching logs or responses.
package upstreamerr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/egress"
)

const MaxDiagnosticRunes = 512

// MaxErrorBodyBytes is the read budget dedicated AI adapters give non-200
// upstream bodies, including envelope overhead.
const MaxErrorBodyBytes = 8 * 1024

const redactedMarker = "[redacted]"

// UpstreamError is a sanitized upstream failure: the HTTP status when known
// and the upstream body with the API key redacted and truncated.
type UpstreamError struct {
	StatusCode int    // HTTP status of the failure; 0 when it carries none
	Body       string // sanitized: API key redacted, truncated to MaxDiagnosticRunes runes

	cause error
}

// New builds a sanitized upstream error. apiKey is normalized with
// egress.NormalizeAPIKey before redaction so the effective value sent in the
// Authorization header (net/http trims trailing spaces/tabs) is always found.
func New(statusCode int, body, apiKey string) *UpstreamError {
	return &UpstreamError{StatusCode: statusCode, Body: sanitize(body, apiKey)}
}

// Transport retains the cause for errors.Is/As without rendering any URL or
// redirect Location that net/http may have included.
func Transport(cause error) *UpstreamError {
	return &UpstreamError{Body: "transport error", cause: cause}
}

// ReadHTTPError publishes only decoded envelope fields from a complete body.
// A body that fills the budget is discarded: EOF was not observed within it.
func ReadHTTPError(resp *http.Response, limit int64, apiKey string, includeType bool) *UpstreamError {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err == nil && int64(len(raw)) < limit {
		var envelope struct {
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error.Message != "" {
			message := envelope.Error.Message
			if includeType && envelope.Error.Type != "" {
				message = envelope.Error.Type + ": " + message
			}
			return New(resp.StatusCode, message, apiKey)
		}
	}
	return &UpstreamError{StatusCode: resp.StatusCode, Body: "body unavailable: redaction not guaranteed"}
}

// Wrap passes through a sanitized error or extracts the "API error (<status>): "
// prefix from a plain error, then sanitizes the remaining text like New.
func Wrap(err error, apiKey string) *UpstreamError {
	if upstream, ok := err.(*UpstreamError); ok {
		return upstream
	}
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
	return &UpstreamError{StatusCode: statusCode, Body: sanitize(text, apiKey), cause: err}
}

// Error returns "API error (<status>): <body>" when the error carries a status,
// or the sanitized body alone when it carries none.
func (e *UpstreamError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.Body)
	}
	return e.Body
}

// Unwrap exposes the wrapped error for errors.Is/As checks; the rendered
// message stays sanitized.
func (e *UpstreamError) Unwrap() error { return e.cause }

// SanitizedUpstreamDiagnostic is the text safe for logs and responses; it
// equals Error.
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string { return e.Error() }

// ContainsKey reports whether text contains the effective API key in raw or
// JSON-escaped form.
func ContainsKey(text, apiKey string) bool {
	key := egress.NormalizeAPIKey(apiKey)
	if key == "" {
		return false
	}
	for _, form := range keyForms(key) {
		if strings.Contains(text, form) {
			return true
		}
	}
	return false
}

// IntentEchoesKey checks the caller-visible fields after intent JSON decoding.
func IntentEchoesKey(name string, entities map[string]string, apiKey string) bool {
	if ContainsKey(name, apiKey) {
		return true
	}
	for k, v := range entities {
		if ContainsKey(k, apiKey) || ContainsKey(v, apiKey) {
			return true
		}
	}
	return false
}

// sanitize redacts the effective API key from text (raw and JSON-escaped
// forms), drops a key fragment cut at the end of a truncated body, and
// truncates the result to MaxDiagnosticRunes runes.
func sanitize(text, apiKey string) string {
	if key := egress.NormalizeAPIKey(apiKey); key != "" {
		forms := keyForms(key)
		for _, form := range forms {
			text = strings.ReplaceAll(text, form, redactedMarker)
		}
		text = trimTruncatedKeySuffix(text, forms)
	}
	if utf8.RuneCountInString(text) > MaxDiagnosticRunes {
		text = string([]rune(text)[:MaxDiagnosticRunes])
	}
	return text
}

// keyForms returns the representations of key that must be redacted: the raw
// key plus its JSON-escaped forms (HTML-escaped, non-HTML-escaped and with
// escaped slashes), longest first so escaped forms win over raw substrings.
func keyForms(key string) []string {
	seen := map[string]bool{}
	var forms []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		forms = append(forms, s)
	}
	add(key)
	if escaped, ok := jsonEscaped(key, true); ok {
		add(escaped)
	}
	if escaped, ok := jsonEscaped(key, false); ok {
		add(escaped)
	}
	for _, form := range append([]string{}, forms...) {
		if strings.Contains(form, "/") {
			add(strings.ReplaceAll(form, "/", `\/`))
		}
	}
	sort.Slice(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

// jsonEscaped returns key encoded as JSON string contents without the
// surrounding quotes.
func jsonEscaped(key string, escapeHTML bool) (string, bool) {
	if escapeHTML {
		encoded, err := json.Marshal(key)
		if err != nil || len(encoded) < 2 {
			return "", false
		}
		return string(encoded[1 : len(encoded)-1]), true
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(key); err != nil {
		return "", false
	}
	encoded := strings.TrimSuffix(buf.String(), "\n")
	if len(encoded) < 2 {
		return "", false
	}
	return encoded[1 : len(encoded)-1], true
}

// trimTruncatedKeySuffix removes a suffix that is a proper prefix of any key
// form: a body truncated in the middle of the key would otherwise publish the
// key fragment left at the cut.
func trimTruncatedKeySuffix(text string, forms []string) string {
	if strings.HasSuffix(text, redactedMarker) {
		return text
	}
	trim := 0
	for _, form := range forms {
		max := len(form) - 1
		if max > len(text) {
			max = len(text)
		}
		for n := max; n > trim; n-- {
			if strings.HasSuffix(text, form[:n]) {
				trim = n
				break
			}
		}
	}
	if trim > 0 {
		return text[:len(text)-trim]
	}
	return text
}
