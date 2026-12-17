package upstreamerr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestUpstreamError_New_RedactsAPIKey(t *testing.T) {
	e := New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123")

	diag := e.SanitizedUpstreamDiagnostic()
	assert.Contains(t, diag, "[redacted]")
	assert.NotContains(t, diag, "sk-test-123")
}

func TestUpstreamError_New_RedactsEffectiveKey(t *testing.T) {
	// B5-1: the gateway echoes the effective key (net/http trims trailing
	// spaces/tabs from the header), so a raw key with trailing whitespace
	// must still be redacted after normalization.
	e := New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123 \t ")

	diag := e.SanitizedUpstreamDiagnostic()
	assert.Contains(t, diag, "[redacted]")
	assert.NotContains(t, diag, "sk-test-123")
}

func TestUpstreamError_New_TruncatesBody(t *testing.T) {
	e := New(500, strings.Repeat("x", 1000), "")

	assert.Equal(t, 512, utf8.RuneCountInString(e.Body))
}

func TestUpstreamError_New_TruncatesMultibyteByRunes(t *testing.T) {
	e := New(402, strings.Repeat("é", 600), "")

	assert.Equal(t, 512, utf8.RuneCountInString(e.Body))
	assert.Equal(t, 1024, len(e.Body))
}

func TestUpstreamError_Error_IncludesStatus(t *testing.T) {
	e := New(402, "credits exhausted", "")

	assert.Equal(t, "API error (402): credits exhausted", e.Error())
	assert.Equal(t, e.Error(), e.SanitizedUpstreamDiagnostic())
}

func TestUpstreamError_Wrap_RedactsAndSanitizes(t *testing.T) {
	e := Wrap(fmt.Errorf("API error (401): invalid key %s", "sk-or-secret"), "sk-or-secret")

	assert.Equal(t, 401, e.StatusCode)
	assert.Contains(t, e.Body, "invalid key [redacted]")
	assert.NotContains(t, e.Body, "sk-or-secret")
	assert.Equal(t, "API error (401): invalid key [redacted]", e.Error())
	assert.Equal(t, e.Error(), e.SanitizedUpstreamDiagnostic())
}

func TestUpstreamError_Wrap_WithoutStatusPrefix(t *testing.T) {
	e := Wrap(errors.New("connection reset by peer"), "sk-or-secret")

	assert.Equal(t, 0, e.StatusCode)
	assert.Equal(t, "connection reset by peer", e.Error())
	assert.Equal(t, "connection reset by peer", e.Body)
}

func TestUpstreamError_Wrap_Truncates(t *testing.T) {
	e := Wrap(errors.New(strings.Repeat("x", 1000)), "")

	assert.Equal(t, 512, utf8.RuneCountInString(e.Body))
}
