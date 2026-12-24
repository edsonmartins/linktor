package openai

import (
	"bytes"
	"encoding/json"
	"testing"
)

// TestV6Content pins the private wire representation of the custom
// multimodal path (R2/R3): textContent keeps content as a JSON string,
// byte-identical to the platform marshal of the same string (including
// empty), and the part constructors emit a real JSON array — one object
// per part carrying exactly the type/text fields, with no base64, no
// foreign fields and no double escape.
func TestV6Content(t *testing.T) {
	texts := []struct{ name, value string }{
		{"empty", ""},
		{"quotes", "ele disse \"olá\" e \\ barra"},
		{"angles", "a < b & c > d"},
		{"newlines", "linha1\nlinha2\ttab\r\n"},
		{"unicode", "ação — ãõ ç 漢字 🎧"},
	}

	// checkSinglePart requires raw to be a real array with exactly one
	// object holding only the type/text keys, each decoding once to the
	// expected value: no base64 wrapper, no double escape, no foreign field.
	checkSinglePart := func(t *testing.T, raw []byte, wantType, wantText string) {
		t.Helper()
		if len(raw) == 0 || raw[0] != '[' {
			t.Fatalf("content is not a real JSON array: %s", raw)
		}
		var parts []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			t.Fatalf("content is not a decodable JSON array: %v (%s)", err, raw)
		}
		if len(parts) != 1 {
			t.Fatalf("expected 1 part, got %d: %s", len(parts), raw)
		}
		part := parts[0]
		if len(part) != 2 {
			t.Fatalf("expected only the type/text keys, got %d keys: %s", len(part), raw)
		}
		typeRaw, hasType := part["type"]
		textRaw, hasText := part["text"]
		if !hasType || !hasText {
			t.Fatalf("missing type/text keys: %s", raw)
		}
		var gotType, gotText string
		if err := json.Unmarshal(typeRaw, &gotType); err != nil || gotType != wantType {
			t.Fatalf("type = %q, want %q (%s)", gotType, wantType, raw)
		}
		if err := json.Unmarshal(textRaw, &gotText); err != nil || gotText != wantText {
			t.Fatalf("text does not decode once to the original value: got %q, want %q (%s)", gotText, wantText, raw)
		}
	}

	for _, tc := range texts {
		t.Run("textContent/"+tc.name, func(t *testing.T) {
			var content customContent = textContent(tc.value)
			got, err := json.Marshal(content)
			if err != nil {
				t.Fatalf("marshal textContent: %v", err)
			}
			want, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatalf("marshal reference string: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("content is not the byte-identical JSON string: got %s, want %s", got, want)
			}
		})
	}

	for _, tc := range texts {
		t.Run("chatPartsContent/"+tc.name, func(t *testing.T) {
			parts := []customChatPart{{Type: "text", Text: tc.value}}
			got, err := json.Marshal(chatPartsContent(parts))
			if err != nil {
				t.Fatalf("marshal chatPartsContent: %v", err)
			}
			want, err := json.Marshal(parts)
			if err != nil {
				t.Fatalf("marshal reference slice: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("content is not the byte-identical slice array: got %s, want %s", got, want)
			}
			checkSinglePart(t, got, "text", tc.value)
		})
	}

	for _, tc := range texts {
		t.Run("responsesPartsContent/"+tc.name, func(t *testing.T) {
			parts := []customResponsesPart{{Type: "input_text", Text: tc.value}}
			got, err := json.Marshal(responsesPartsContent(parts))
			if err != nil {
				t.Fatalf("marshal responsesPartsContent: %v", err)
			}
			want, err := json.Marshal(parts)
			if err != nil {
				t.Fatalf("marshal reference slice: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("content is not the byte-identical slice array: got %s, want %s", got, want)
			}
			checkSinglePart(t, got, "input_text", tc.value)
		})
	}
}
