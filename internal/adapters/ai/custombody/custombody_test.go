package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesMinOutputTokens(t *testing.T) {
	assert.Equal(t, 16, ResponsesMinOutputTokens)
}

func TestScanJSON(t *testing.T) {
	t.Run("accepts clean json", func(t *testing.T) {
		require.NoError(t, ScanJSON([]byte(`{"output_text":"ok","body":{"a":[1,2]}}`), "sk-test-key"))
	})

	t.Run("rejects malformed json", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(` `), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{} {}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("rejects duplicate keys in the same object", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":"a","output_text":"b"}`), ""), ErrInvalidResponse)
	})

	t.Run("rejects case-variant duplicate keys like encoding/json field matching", func(t *testing.T) {
		// encoding/json matches struct fields case-insensitively, so a later
		// "Error":null could hide an earlier non-null "error" before
		// ValidateResponses; the scan must reject it as a duplicate.
		assert.ErrorIs(t, ScanJSON([]byte(`{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":"a","OUTPUT_TEXT":"b"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","Text":"a","text":"b"}]}]}`), ""), ErrInvalidResponse)
	})

	t.Run("matches encoding/json Unicode folding without merging distinct keys", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"status":"failed","\u017ftatus":"completed"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"key":"a","\u212aey":"b"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"Σ":"a","ς":"b"}`), ""), ErrInvalidResponse)
		require.NoError(t, ScanJSON([]byte(`{"i":"a","İ":"b"}`), ""))
	})

	t.Run("legacy scan compares literal keys", func(t *testing.T) {
		require.NoError(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"b"}`), "sk-test-key"))
		assert.ErrorIs(t, ScanLegacyJSON([]byte(`{"model":"a","model":"b"}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"sk-test-key"}`), "sk-test-key"), ErrCredentialLeak)
	})

	t.Run("rejects credential in a string value", func(t *testing.T) {
		err := ScanJSON([]byte(`{"output_text":"value sk-test-key leaked"}`), "sk-test-key")
		assert.ErrorIs(t, err, ErrCredentialLeak)
		assert.NotContains(t, err.Error(), "sk-test-key")
	})

	t.Run("field names are never checked as values", func(t *testing.T) {
		require.NoError(t, ScanJSON([]byte(`{"sk-test-key":"ok"}`), "sk-test-key"))
	})

	t.Run("rejects duplicate keys nested inside output", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"a","text":"b"}]}]}`), ""), ErrInvalidResponse)
	})
}

func TestResponsesResponse_Text(t *testing.T) {
	t.Run("concatenates output_text parts", func(t *testing.T) {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"a"},{"type":"output_text","text":"b"}]}]}`), &r))
		assert.Equal(t, "ab", r.Text())
	})

	t.Run("falls back to output_text field", func(t *testing.T) {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"reasoning","content":[{"type":"summary_text","text":"ignored"}]}],"output_text":"fallback"}`), &r))
		assert.Equal(t, "fallback", r.Text())
	})

	t.Run("empty when nothing", func(t *testing.T) {
		assert.Equal(t, "", (&ResponsesResponse{}).Text())
	})
}

func TestValidateResponses(t *testing.T) {
	valid := func(raw string) *ResponsesResponse {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &r))
		return &r
	}

	t.Run("accepts complete and partial valid", func(t *testing.T) {
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output_text":"ok"}`), "sk-test-key"))
		require.NoError(t, ValidateResponses(valid(`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`), "sk-test-key"))
	})

	t.Run("explicit empty text is valid; missing or null text is invalid", func(t *testing.T) {
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output_text":""}`), "sk-test-key"))
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`), "sk-test-key"))
		assert.ErrorIs(t, ValidateResponses(valid(`{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"output_text":null}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("failed status and in-band error", func(t *testing.T) {
		assert.ErrorIs(t, ValidateResponses(valid(`{"status":"failed","output_text":"x"}`), "sk-test-key"), ErrResponseFailed)
		assert.ErrorIs(t, ValidateResponses(valid(`{"error":{"message":"boom"}}`), "sk-test-key"), ErrResponseFailed)
		assert.ErrorIs(t, ValidateResponses(valid(`{"error":"boom"}`), "sk-test-key"), ErrResponseFailed)
	})

	t.Run("missing output text", func(t *testing.T) {
		assert.ErrorIs(t, ValidateResponses(valid(`{}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"status":"completed","output":[]}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("rejects credential in concatenated text", func(t *testing.T) {
		r := valid(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`)
		err := ValidateResponses(r, "sk-test-key")
		assert.ErrorIs(t, err, ErrCredentialLeak)
		assert.NotContains(t, err.Error(), "sk-test-key")
	})

	t.Run("credential equal to field name still ok", func(t *testing.T) {
		r := valid(`{"status":"completed","output_text":"ok"}`)
		require.NoError(t, ValidateResponses(r, "output_text"))
	})
}
