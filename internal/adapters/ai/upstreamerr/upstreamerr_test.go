package upstreamerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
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

func TestUpstreamError_Redact_DoesNotTruncate(t *testing.T) {
	text := "token sk-test-123 " + strings.Repeat("x", 600)

	redacted := Redact(text, "sk-test-123")

	assert.Equal(t, "token [redacted] "+strings.Repeat("x", 600), redacted)
	assert.Equal(t, 617, utf8.RuneCountInString(redacted))
	// New still truncates after redaction.
	assert.Equal(t, "token [redacted] "+strings.Repeat("x", 495), New(500, text, "sk-test-123").Body)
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

func TestUpstreamError_Wrap_WithholdsFreeText(t *testing.T) {
	e := Wrap(fmt.Errorf("API error (401): invalid key %s", "sk-or-secret"))

	assert.Equal(t, 401, e.StatusCode)
	assert.Equal(t, "message withheld: free text not redactable", e.Body)
	assert.Equal(t, "API error (401): message withheld: free text not redactable", e.Error())
	assert.NotContains(t, e.Error(), "sk-or-secret")
	assert.NotContains(t, e.Error(), "invalid key")
	assert.Equal(t, e.Error(), e.SanitizedUpstreamDiagnostic())
}

func TestUpstreamError_Wrap_WithoutStatusPrefix(t *testing.T) {
	e := Wrap(errors.New("connection reset by peer"))

	assert.Equal(t, 0, e.StatusCode)
	assert.Equal(t, "message withheld: free text not redactable", e.Error())
	assert.Equal(t, "message withheld: free text not redactable", e.Body)
	assert.NotContains(t, e.Error(), "connection reset")
}

func TestUpstreamError_Wrap_WithholdsLongFreeText(t *testing.T) {
	e := Wrap(errors.New(strings.Repeat("x", 1000)))

	assert.Equal(t, "message withheld: free text not redactable", e.Error())
	assert.NotContains(t, e.Error(), "xxx")
}

func TestUpstreamError_Wrap_PreservesCause(t *testing.T) {
	cause := errors.New("connection reset by peer")
	e := Wrap(cause)

	assert.ErrorIs(t, e, cause)
	assert.NotContains(t, e.Error(), "connection reset")
}

func TestUpstreamError_Wrap_WithholdsEncodedKeys(t *testing.T) {
	key := `sk-"esc"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])
	forms := map[string]string{
		"raw":             "API error (401): bad key " + key,
		"JSON-escaped":    "API error (401): bad key " + escaped,
		"unicode-escaped": `API error (401): bad key \u0073\u006b-\"esc\"`,
		"percent-encoded": "API error (401): bad key %73%6b-%22esc%22",
	}
	for name, text := range forms {
		t.Run(name, func(t *testing.T) {
			e := Wrap(errors.New(text))

			assert.Equal(t, 401, e.StatusCode)
			assert.Equal(t, "API error (401): message withheld: free text not redactable", e.Error())
			for _, forbidden := range []string{key, escaped, `\u0073\u006b`, "%73%6b", "bad key"} {
				assert.NotContains(t, e.Error(), forbidden)
			}
		})
	}
}

func TestUpstreamError_Envelope_KnownLabelsOnly(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		errType  string
		code     any
		wantBody string
	}{
		{"opencode AuthError", 401, "AuthError", nil, "AuthError: message withheld: free text not redactable"},
		{"opencode EntitlementError", 403, "EntitlementError", nil, "EntitlementError: message withheld: free text not redactable"},
		{"opencode MissingSessionID", 400, "MissingSessionID", nil, "MissingSessionID: message withheld: free text not redactable"},
		{"opencode RateLimitError", 429, "RateLimitError", nil, "RateLimitError: message withheld: free text not redactable"},
		{"openrouter numeric code", 402, "", float64(402), "error code 402: message withheld: free text not redactable"},
		{"openrouter string code", 401, "", "invalid_key", "error code invalid_key: message withheld: free text not redactable"},
		{"unknown type", 401, "AuthError sk-secret", nil, "message withheld: free text not redactable"},
		{"unknown numeric code", 400, "", float64(999), "message withheld: free text not redactable"},
		{"unknown string code", 400, "", "sk-secret", "message withheld: free text not redactable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := Envelope(tt.status, tt.errType, tt.code)

			assert.Equal(t, tt.status, e.StatusCode)
			assert.Equal(t, tt.wantBody, e.Body)
			assert.NotContains(t, e.Error(), "sk-secret")
		})
	}
}

func TestUpstreamError_ReadHTTPError_WithholdsEnvelopeFreeText(t *testing.T) {
	const key = "sk-oc-secret"
	forms := []struct {
		name string
		body string
	}{
		{"raw", `{"type":"error","error":{"type":"AuthError","message":"bad key ` + key + `"}}`},
		{"JSON-escaped", `{"type":"error","error":{"type":"AuthError","message":"bad key sk-\"esc\""}}`},
		{"unicode-escaped", `{"type":"error","error":{"type":"AuthError","message":"bad key \u0073\u006b-oc-secret"}}`},
		{"percent-encoded", `{"type":"error","error":{"type":"AuthError","message":"bad key %73%6b-oc-secret"}}`},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(form.body))}

			e := ReadHTTPError(resp, MaxErrorBodyBytes, true)

			assert.Equal(t, "API error (401): AuthError: message withheld: free text not redactable", e.Error())
			for _, forbidden := range []string{key, `sk-\"esc\"`, `\u0073\u006b`, `%73%6b`, "bad key"} {
				assert.NotContains(t, e.Error(), forbidden)
			}
		})
	}

	t.Run("unknown type is not published", func(t *testing.T) {
		body := `{"type":"error","error":{"type":"` + key + `","message":"leaked ` + key + `"}}`
		resp := &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(body))}

		e := ReadHTTPError(resp, MaxErrorBodyBytes, true)

		assert.Equal(t, "API error (401): message withheld: free text not redactable", e.Error())
		assert.NotContains(t, e.Error(), key)
		assert.NotContains(t, e.Error(), "leaked")
	})
}

func TestUpstreamError_New_RedactsJSONEscapedKey(t *testing.T) {
	key := `sk-"<secret>"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])

	e := New(401, `{"detail":"bad key `+escaped+`"}`, key)

	diag := e.SanitizedUpstreamDiagnostic()
	assert.Contains(t, diag, "[redacted]")
	assert.NotContains(t, diag, escaped)
	assert.NotContains(t, diag, key)
}

func TestUpstreamError_New_TrimsTruncatedKeySuffix(t *testing.T) {
	const key = "sk-oc-midsecret"

	t.Run("raw key cut mid-way", func(t *testing.T) {
		e := New(403, "quota exceeded for key "+key[:len(key)-3], key)

		assert.Equal(t, "quota exceeded for key ", e.Body)
		assert.NotContains(t, e.Body, key[:len(key)-3])
	})

	t.Run("JSON-escaped key cut mid-way", func(t *testing.T) {
		key := `sk-"secret"`
		encoded, err := json.Marshal(key)
		require.NoError(t, err)
		escapedKey := string(encoded[1 : len(encoded)-1])
		partial := escapedKey[:len(escapedKey)-4]
		e := New(403, `{"error":"bad `+partial, key)

		assert.NotContains(t, e.Body, partial)
	})
}

func TestUpstreamError_ContainsKey(t *testing.T) {
	key := `sk-"<secret>"`
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	escaped := string(encoded[1 : len(encoded)-1])

	assert.True(t, ContainsKey("bad key "+key, key))
	assert.True(t, ContainsKey("bad key "+escaped, key))
	assert.False(t, ContainsKey("no credential here", key))
	assert.False(t, ContainsKey("sk-\"<secret>", ""))
}

func TestUpstreamError_ContainsKey_URLEncodedForms(t *testing.T) {
	const key = "sk-test-123"
	for name, text := range map[string]string{
		"percent dashes":        "model/sk%2Dtest%2D123",
		"percent first letters": "%73%6B%2Dtest-123",
		"lowercase hex":         "%73k%2dtest%2d123",
		"double encoded":        "model/%2573k-test-123",
		"literal percent":       "50% off sk%2Dtest%2D123",
		"invalid hex":           "%zz sk%2Dtest%2D123",
		"trailing percent":      "sk%2Dtest%2D123%",
		"double with invalid":   "%zz sk%252Dtest%252D123",
		"triple with invalid":   "%zz %252573k-test-123",
	} {
		t.Run(name, func(t *testing.T) {
			assert.True(t, ContainsKey(text, key))
		})
	}

	const specialKey = "sk test+123"
	assert.True(t, ContainsKey("prefix/"+url.PathEscape(specialKey), specialKey))
	assert.True(t, ContainsKey("prefix/"+url.QueryEscape(specialKey), specialKey))
	assert.True(t, ContainsKey("%zz %73k%20test+123", specialKey))
	assert.True(t, ContainsKey("%zz %73k+test%2B123", specialKey))
	assert.False(t, ContainsKey("model/sk-test-999", key))
	assert.False(t, ContainsKey("sk%zz%2Dtest%2D123", key))
	// Decoding that still changes on the last allowed pass is not stabilized
	// and blocks the field even when a fourth pass would only then reveal the key.
	assert.True(t, ContainsKey("%zz %25252573k-test-123", key))
	// Fail-closed: an unstable field is blocked even without the key in it.
	assert.True(t, ContainsKey("model%2525252Dv2", key))
}

func TestUpstreamError_KeyForms(t *testing.T) {
	forms := NewKeyForms("sk-test-123 \t ")
	assert.True(t, forms.Contains("raw sk-test-123"))
	assert.True(t, forms.Contains("sk%2Dtest%2D123"))
	assert.False(t, forms.Contains("no credential here"))
	assert.False(t, NewKeyForms(" \t ").Contains("anything"))
}

func TestUpstreamError_IntentEchoesKey_URLEncoded(t *testing.T) {
	const key = "sk-test-123"
	assert.True(t, IntentEchoesKey("%73k-test-123", nil, key))
	assert.True(t, IntentEchoesKey("question", map[string]string{"field": "sk%2Dtest%2D123"}, key))
	assert.True(t, IntentEchoesKey("question", map[string]string{"sk%2Dtest%2D123": "value"}, key))
	assert.False(t, IntentEchoesKey("question", map[string]string{"field": "value"}, key))
}

func TestUpstreamError_New_RedactsURLEncodedKey(t *testing.T) {
	const key = `sk-"esc"`
	encoded := url.PathEscape(key)

	e := New(401, "bad key "+encoded, key)

	assert.NotContains(t, e.Body, encoded)
	assert.Contains(t, e.Body, "[redacted]")
}

func TestUpstreamError_StructuredCodeAndClassification(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		code       any
		wantCode   any
		wantStatus int
	}{
		{"inline_documented_4xx", http.StatusOK, float64(402), float64(402), 402},
		{"inline_documented_429_int", http.StatusOK, 429, 429, 429},
		{"inline_documented_5xx", http.StatusOK, float64(502), float64(502), 502},
		{"inline_documented_string", http.StatusOK, "invalid_key", "invalid_key", http.StatusOK},
		{"inline_absent_code", http.StatusOK, nil, nil, http.StatusOK},
		{"inline_unknown_numeric", http.StatusOK, float64(999), float64(999), http.StatusOK},
		{"inline_unknown_string", http.StatusOK, "sk-or-secret-code", "sk-or-secret-code", http.StatusOK},
		{"inline_fractional_numeric", http.StatusOK, 402.5, 402.5, http.StatusOK},
		{"statusless_documented_4xx", 0, float64(402), float64(402), 402},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := Envelope(tt.status, "", tt.code)

			assert.Equal(t, tt.wantCode, e.Code, "código original preservado em campo estruturado")
			assert.Equal(t, tt.wantStatus, e.HTTPStatus(), "classificação lê só o código estruturado documentado")
			assert.NotContains(t, e.Error(), "sk-or-secret-code")
		})
	}
}

func TestUpstreamError_HTTPStatusRealStatusWins(t *testing.T) {
	t.Run("real 4xx wins over 5xx code", func(t *testing.T) {
		e := Envelope(http.StatusBadRequest, "", float64(503))
		assert.Equal(t, http.StatusBadRequest, e.HTTPStatus())
		assert.Equal(t, float64(503), e.Code)
		assert.True(t, mediamap.RetryEligible(e, 1))
	})
	t.Run("real 5xx wins over 4xx code", func(t *testing.T) {
		e := Envelope(http.StatusServiceUnavailable, "", float64(400))
		assert.Equal(t, http.StatusServiceUnavailable, e.HTTPStatus())
		assert.Equal(t, float64(400), e.Code)
		assert.False(t, mediamap.RetryEligible(e, 1))
	})
	t.Run("embedded classification only for status 200 or 0", func(t *testing.T) {
		ok200 := Envelope(http.StatusOK, "", float64(402))
		assert.Equal(t, 402, ok200.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(ok200, 1), "erro embutido em HTTP 200 reconhecido como 4xx habilita retry")

		statusless := Envelope(0, "", float64(402))
		assert.Equal(t, 402, statusless.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(statusless, 1), "choice sem status com 4xx reconhecido habilita retry")

		for _, status := range []int{http.StatusCreated, http.StatusFound, http.StatusNoContent, http.StatusNotModified} {
			e := Envelope(status, "", float64(402))
			assert.Equal(t, status, e.HTTPStatus(), "status real %d governa; código embutido não classifica", status)
			assert.Equal(t, float64(402), e.Code)
			assert.False(t, mediamap.RetryEligible(e, 1), "status real %d com código embutido não habilita retry", status)
		}
	})
	t.Run("new and transport carry no structured code", func(t *testing.T) {
		choiceErr := New(0, "OpenRouter choice reported an error", "")
		assert.Nil(t, choiceErr.Code)
		assert.Zero(t, choiceErr.HTTPStatus())
		transportErr := Transport(errors.New("dial tcp"))
		assert.Nil(t, transportErr.Code)
		assert.Zero(t, transportErr.HTTPStatus())
	})
	t.Run("wrap text status keeps the legacy diagnostic but never enables retry", func(t *testing.T) {
		e := Wrap(errors.New("API error (401): HOSTILE_FREE_TEXT"))
		assert.Equal(t, http.StatusUnauthorized, e.StatusCode, "diagnóstico legado preservado")
		assert.Equal(t, "API error (401): message withheld: free text not redactable", e.Error())
		assert.Nil(t, e.Code)
		assert.Zero(t, e.HTTPStatus(), "status inferido de texto livre não classifica retry")
		assert.False(t, mediamap.RetryEligible(e, 1), "status inferido de texto livre não habilita retry")
		assert.NotContains(t, e.Error(), "HOSTILE_FREE_TEXT")
	})
	t.Run("read http error preserves the envelope code", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusPaymentRequired,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":402,"message":"credits sk-secret"}}`)),
		}
		e := ReadHTTPError(resp, MaxErrorBodyBytes, false)
		assert.Equal(t, float64(402), e.Code)
		assert.Equal(t, http.StatusPaymentRequired, e.HTTPStatus())
		assert.NotContains(t, e.Error(), "credits")
	})
	t.Run("read http error keeps unknown code without classification", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"weird_code","message":"secret"}}`)),
		}
		e := ReadHTTPError(resp, MaxErrorBodyBytes, false)
		assert.Equal(t, "weird_code", e.Code)
		assert.Equal(t, http.StatusBadRequest, e.HTTPStatus())
		assert.NotContains(t, e.Error(), "weird_code")
	})
}

func TestUpstreamError_StructuredCodeNotSerialized(t *testing.T) {
	hostileCodes := []any{
		"https://cdn.example/a.png?sig=HOSTILE_URL sk-or-secret HOSTILE_MEDIA",
		map[string]any{
			"url":   "https://cdn.example/b.png?sig=HOSTILE_URL",
			"key":   "sk-or-secret",
			"media": "HOSTILE_MEDIA",
		},
	}
	for _, code := range hostileCodes {
		e := Envelope(http.StatusOK, "", code)

		raw, err := json.Marshal(e)
		require.NoError(t, err)
		serialized := string(raw)
		for _, forbidden := range []string{"HOSTILE_URL", "HOSTILE_MEDIA", "cdn.example", "sk-or-secret", `"Code"`} {
			assert.NotContains(t, serialized, forbidden, "Code não pode ser serializado em JSON")
		}
		assert.Equal(t, code, e.Code, "valor estruturado continua legível internamente")
		assert.NotContains(t, e.Error(), "HOSTILE")
	}
}
