// Package upstreamerr builds local error diagnostics for dedicated AI gateways
// (OpenRouter, Opencode Go/Zen): upstream free text is never published; only
// the HTTP status and documented error types or codes leave the package.
package upstreamerr

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

// maxSuccessBodyBytes allows generous completion payloads (8 MiB) while
// bounding memory even if a dedicated gateway ignores token limits.
const maxSuccessBodyBytes = 8 << 20

const redactedMarker = "[redacted]"

// withheldFreeText replaces upstream free text: redacting arbitrary upstream
// text into a finite set of key encodings cannot be guaranteed.
const withheldFreeText = "message withheld: free text not redactable"

// knownEnvelopeTypes are the documented Opencode error types whose fixed names
// may be published.
var knownEnvelopeTypes = map[string]bool{
	"AuthError":        true,
	"EntitlementError": true,
	"MissingSessionID": true,
	"RateLimitError":   true,
}

// knownEnvelopeNumericCodes are the documented OpenRouter error codes whose
// fixed numbers may be published.
var knownEnvelopeNumericCodes = map[int]bool{
	400: true, 401: true, 402: true, 403: true, 408: true, 429: true,
	502: true, 503: true, 504: true,
}

// knownEnvelopeStringCodes are the documented OpenRouter string error codes
// whose fixed names may be published.
var knownEnvelopeStringCodes = map[string]bool{
	"invalid_key": true,
}

// UpstreamError is a local upstream failure diagnostic: the HTTP status when
// known, the provider's structured error code when supplied (preserved for
// classification, never rendered or serialized) and local diagnostic text
// (never upstream free text).
type UpstreamError struct {
	StatusCode int    // HTTP status of the failure; 0 when it carries none
	Body       string // local diagnostic text; upstream free text is withheld

	// Code is the provider's structured error code exactly as supplied in the
	// response envelope (JSON-decoded number or string); nil when the provider
	// gave none. It is excluded from JSON serialization and never rendered or
	// logged: only documented labels appear in Body.
	Code any `json:"-"`

	// statusFromText marks StatusCode as inferred from legacy error text by
	// Wrap; it feeds only the diagnostic prefix and never retry classification.
	statusFromText bool

	cause error
}

// New builds a sanitized upstream error from local diagnostic text. apiKey is
// normalized with egress.NormalizeAPIKey before redaction so the effective
// value sent in the Authorization header (net/http trims trailing spaces/tabs)
// is always found. Upstream free text must go through Envelope instead.
func New(statusCode int, body, apiKey string) *UpstreamError {
	return &UpstreamError{StatusCode: statusCode, Body: sanitize(body, apiKey)}
}

// Envelope builds a local diagnostic for a parsed upstream error envelope: the
// status is preserved, a documented error type or code is named, the free-text
// message is always withheld, and the original structured code is preserved in
// Code (never rendered or serialized) so retry classification never reads
// diagnostic text.
func Envelope(statusCode int, errType string, code any) *UpstreamError {
	body := withheldFreeText
	if label := envelopeLabel(errType, code); label != "" {
		body = label + ": " + withheldFreeText
	}
	return &UpstreamError{StatusCode: statusCode, Body: body, Code: code}
}

func envelopeLabel(errType string, code any) string {
	if knownEnvelopeTypes[errType] {
		return errType
	}
	switch c := code.(type) {
	case float64:
		if n := int(c); float64(n) == c && knownEnvelopeNumericCodes[n] {
			return fmt.Sprintf("error code %d", n)
		}
	case int:
		if knownEnvelopeNumericCodes[c] {
			return fmt.Sprintf("error code %d", c)
		}
	case string:
		if knownEnvelopeStringCodes[c] {
			return "error code " + c
		}
	}
	return ""
}

// Transport retains the cause for errors.Is/As without rendering any URL or
// redirect Location that net/http may have included.
func Transport(cause error) *UpstreamError {
	return &UpstreamError{Body: "transport error", cause: cause}
}

// InvalidResponse retains the decoder cause without rendering upstream values.
func InvalidResponse(cause error) *UpstreamError {
	return &UpstreamError{Body: "invalid response from gateway", cause: cause}
}

// ReadSuccessBody reads a dedicated gateway response with one extra byte to
// detect overflow without accepting a truncated prefix.
func ReadSuccessBody(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxSuccessBodyBytes+1))
	if len(raw) > maxSuccessBodyBytes {
		return nil, &UpstreamError{Body: "gateway response exceeds size limit"}
	}
	if err != nil {
		return nil, Transport(err)
	}
	return raw, nil
}

// ReadHTTPError builds a local diagnostic from a complete decoded envelope:
// status plus a documented type or code, never the free-text message. A body
// that fills the budget is discarded: EOF was not observed within it.
func ReadHTTPError(resp *http.Response, limit int64, includeType bool) *UpstreamError {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err == nil && int64(len(raw)) < limit {
		var envelope struct {
			Error *struct {
				Type string          `json:"type"`
				Code json.RawMessage `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error != nil {
			var code any
			if len(envelope.Error.Code) > 0 {
				_ = json.Unmarshal(envelope.Error.Code, &code)
			}
			errType := ""
			if includeType {
				errType = envelope.Error.Type
			}
			return Envelope(resp.StatusCode, errType, code)
		}
	}
	return &UpstreamError{StatusCode: resp.StatusCode, Body: "body unavailable: redaction not guaranteed"}
}

// Wrap passes through a sanitized error or converts any other error into a
// local diagnostic: the "API error (<status>): " prefix is preserved when
// present, free text is withheld, and the cause stays reachable via Unwrap.
// A status parsed from the legacy text is marked statusFromText: it shapes the
// diagnostic only and never enables retry classification.
func Wrap(err error) *UpstreamError {
	if upstream, ok := err.(*UpstreamError); ok {
		return upstream
	}
	statusCode := 0
	statusFromText := false
	text := err.Error()
	if rest, ok := strings.CutPrefix(text, "API error ("); ok {
		if end := strings.Index(rest, "): "); end >= 0 {
			if code, parseErr := strconv.Atoi(rest[:end]); parseErr == nil {
				statusCode = code
				statusFromText = true
			}
		}
	}
	return &UpstreamError{StatusCode: statusCode, Body: withheldFreeText, cause: err, statusFromText: statusFromText}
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

// HTTPStatus returns the HTTP status used by retry classification. A status
// inferred from legacy error text by Wrap never applies: only a real HTTP
// status or a documented numeric structured code is classified. The real
// status governs whenever it is not HTTP 200 nor absent (0), including other
// non-200 statuses such as 201 or 302; embedded codes are classified only for
// HTTP 200 (or a statusless in-band diagnostic, 0). Absent, non-numeric or
// unknown codes keep the original status and never classify as 4xx. Only
// structured fields are read — never Body or any free text. It structurally
// implements mediamap.StatusError.
func (e *UpstreamError) HTTPStatus() int {
	if e.statusFromText {
		return 0
	}
	if e.StatusCode != http.StatusOK && e.StatusCode != 0 {
		return e.StatusCode
	}
	if status := documentedCodeStatus(e.Code); status != 0 {
		return status
	}
	return e.StatusCode
}

// documentedCodeStatus maps a documented numeric error code to its HTTP
// status; any other value (absent, string, non-integral, unknown) is 0.
func documentedCodeStatus(code any) int {
	switch c := code.(type) {
	case float64:
		if n := int(c); float64(n) == c && knownEnvelopeNumericCodes[n] {
			return n
		}
	case int:
		if knownEnvelopeNumericCodes[c] {
			return c
		}
	}
	return 0
}

// SanitizedUpstreamDiagnostic is the text safe for logs and responses; it
// equals Error.
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string { return e.Error() }

// KeyForms holds the precomputed representations of the effective API key
// that must never be published: raw, JSON-escaped and URL-encoded forms. Build
// it once with NewKeyForms and reuse it across many checks.
type KeyForms struct {
	key   string
	forms []string
}

// NewKeyForms normalizes apiKey and precomputes its forms. An empty key yields
// a KeyForms that matches nothing.
func NewKeyForms(apiKey string) KeyForms {
	key := egress.NormalizeAPIKey(apiKey)
	if key == "" {
		return KeyForms{}
	}
	return KeyForms{key: key, forms: keyForms(key)}
}

// Contains reports whether text contains the key in any precomputed form,
// directly or after URL percent-decoding.
func (k KeyForms) Contains(text string) bool {
	if k.key == "" {
		return false
	}
	return containsKeyForms(text, k.forms)
}

// ContainsKey reports whether text contains the effective API key in raw,
// JSON-escaped or URL-encoded form, or URL-decodes to a text containing it.
func ContainsKey(text, apiKey string) bool {
	return NewKeyForms(apiKey).Contains(text)
}

// IntentEchoesKey checks the caller-visible fields after intent JSON decoding.
func IntentEchoesKey(name string, entities map[string]string, apiKey string) bool {
	forms := NewKeyForms(apiKey)
	if forms.Contains(name) {
		return true
	}
	for k, v := range entities {
		if forms.Contains(k) || forms.Contains(v) {
			return true
		}
	}
	return false
}

// containsKeyForms reports whether text contains any key form directly or after
// URL percent-decoding (path and query flavors), so reversible URL encodings
// of the key are blocked too. Text that still changes after the decode pass
// budget is not stabilized and is treated as containing the key.
func containsKeyForms(text string, forms []string) bool {
	for _, form := range forms {
		if strings.Contains(text, form) {
			return true
		}
	}
	variants, stabilized := urlDecodedVariants(text)
	if !stabilized {
		return true
	}
	for _, decoded := range variants {
		for _, form := range forms {
			if strings.Contains(decoded, form) {
				return true
			}
		}
	}
	return false
}

// urlDecodedVariants returns the path- and query-decoded candidates (including
// repeated decodes, so double-encoded forms are caught) and whether decoding
// stabilized within the pass budget. A field that still changes on the last
// allowed pass is reported as not stabilized so callers fail closed.
func urlDecodedVariants(text string) ([]string, bool) {
	if !strings.ContainsAny(text, "%+") {
		return nil, true
	}
	var variants []string
	for _, query := range []bool{false, true} {
		current := text
		stabilized := false
		for range 3 {
			decoded := unescapeValidURLBytes(current, query)
			if decoded == current {
				stabilized = true
				break
			}
			variants = append(variants, decoded)
			current = decoded
		}
		if !stabilized {
			return variants, false
		}
	}
	return variants, true
}

// unescapeValidURLBytes keeps malformed escapes literal so they cannot mask
// valid escapes elsewhere in the field.
func unescapeValidURLBytes(text string, query bool) string {
	var decoded strings.Builder
	decoded.Grow(len(text))
	var b [1]byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '%' && i+2 < len(text):
			if _, err := hex.Decode(b[:], []byte(text[i+1:i+3])); err == nil {
				c = b[0]
				i += 2
			}
		case c == '+' && query:
			c = ' '
		}
		decoded.WriteByte(c)
	}
	return decoded.String()
}

// Redact replaces the effective API key in text (raw, JSON-escaped and
// URL-encoded forms) with the redacted marker and drops a key fragment cut at
// the end, without truncating the text.
func Redact(text, apiKey string) string {
	if key := egress.NormalizeAPIKey(apiKey); key != "" {
		forms := keyForms(key)
		for _, form := range forms {
			text = strings.ReplaceAll(text, form, redactedMarker)
		}
		text = trimTruncatedKeySuffix(text, forms)
	}
	return text
}

// sanitize redacts the effective API key from text and truncates the result to
// MaxDiagnosticRunes runes.
func sanitize(text, apiKey string) string {
	text = Redact(text, apiKey)
	if utf8.RuneCountInString(text) > MaxDiagnosticRunes {
		text = string([]rune(text)[:MaxDiagnosticRunes])
	}
	return text
}

// keyForms returns the representations of key that must be redacted: the raw
// key plus its JSON-escaped forms (HTML-escaped, non-HTML-escaped and with
// escaped slashes) and their URL path/query percent-encoded forms, longest
// first so escaped forms win over raw substrings.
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
	for _, form := range append([]string{}, forms...) {
		add(url.PathEscape(form))
		add(url.QueryEscape(form))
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
