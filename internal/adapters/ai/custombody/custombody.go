// Package custombody holds the shared custom JSON scanner and Responses validation.
package custombody

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
)

// ResponsesMinOutputTokens is the smallest max_output_tokens accepted by the
// OpenAI Responses API (observed: values below it are rejected). Both the
// validation probe and inference clamp up to this value.
const ResponsesMinOutputTokens = 16

// Sentinel errors keep the public messages identical to the historical ones.
var (
	ErrInvalidResponse = errors.New("invalid custom OpenAI response")
	ErrResponseFailed  = errors.New("custom OpenAI response failed")
	ErrCredentialLeak  = errors.New("custom OpenAI response contains a credential")
)

// maxCustomScanDepth caps JSON nesting scanned by ScanJSON so deep bodies are
// rejected before the scan allocates per-object frame state.
const maxCustomScanDepth = 128

// ScanJSON scans the raw JSON token stream: every string value is checked
// against the credential (when non-empty) and duplicate keys in the same object
// are rejected, so duplicate keys cannot hide a credential, a failed status or
// an in-band error from the final decode. Field names are keys, never values.
// Requires one complete JSON value. Keys use encoding/json Unicode folding.
func ScanJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, true)
}

// ScanLegacyJSON preserves literal duplicate-key checks for authenticated
// custom Chat Completions and Embeddings.
func ScanLegacyJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, false)
}

// foldJSONKey picks the smallest rune in each fold cycle, as encoding/json does.
func foldJSONKey(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, key)
}

func scanJSON(respBody []byte, apiKey string, strict bool) error {
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	var stack []frame
	seenRoot := false
	dec := json.NewDecoder(bytes.NewReader(respBody))
	// Keep out-of-range numeric literals from failing the token scan.
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			if strict && (!seenRoot || len(stack) != 0) {
				return ErrInvalidResponse
			}
			return nil
		}
		if err != nil {
			return ErrInvalidResponse
		}
		if strict && len(stack) == 0 {
			if seenRoot {
				return ErrInvalidResponse
			}
			seenRoot = true
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{object: true, keys: map[string]bool{}, expectKey: true})
			case '[':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{})
			case '}', ']':
				if len(stack) == 0 {
					return ErrInvalidResponse
				}
				stack[len(stack)-1] = frame{}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			case ',':
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			}
		case string:
			if len(stack) > 0 && stack[len(stack)-1].object && stack[len(stack)-1].expectKey {
				key := t
				if strict {
					key = foldJSONKey(key)
				}
				if stack[len(stack)-1].keys[key] {
					return ErrInvalidResponse
				}
				stack[len(stack)-1].keys[key] = true
				stack[len(stack)-1].expectKey = false
			} else {
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
				if apiKey != "" && strings.Contains(t, apiKey) {
					return ErrCredentialLeak
				}
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1].object && !stack[len(stack)-1].expectKey {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
}

// ResponsesResponse is the OpenAI Responses API response payload.
type ResponsesResponse struct {
	ID         string                `json:"id"`
	Model      string                `json:"model"`
	Status     string                `json:"status"`
	Output     []ResponsesOutputItem `json:"output"`
	OutputText *string               `json:"output_text"`
	Error      *json.RawMessage      `json:"error"`
	Usage      ResponsesUsage        `json:"usage"`
}

// ResponsesOutputItem is one entry of output[].
type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Content []ResponsesContentItem `json:"content"`
}

// ResponsesContentItem is one entry of output[].content[]. Text is a pointer
// so a missing key or explicit null is distinguishable from an explicit empty
// string (explicit "" is valid; missing/null is not).
type ResponsesContentItem struct {
	Type string  `json:"type"`
	Text *string `json:"text"`
}

// ResponsesUsage is the Responses API token usage block.
type ResponsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// Text returns every output[].content[] part with type "output_text"
// concatenated in order, falling back to the top-level output_text field when
// no output_text part carries text.
func (r *ResponsesResponse) Text() string {
	var b strings.Builder
	for _, item := range r.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" && part.Text != nil {
				b.WriteString(*part.Text)
			}
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	if r.OutputText != nil {
		return *r.OutputText
	}
	return ""
}

// ValidateResponses enforces the Responses contract on an already-decoded body:
// failed status or in-band error in HTTP 200 is an error; every output_text
// content part must carry a string text key (explicit "" is valid, missing or
// null is invalid); some text must exist in an output_text part or in the
// top-level output_text field (absence/null does not equal ""); a valid partial
// response (status "incomplete" with output_text) is accepted; and the FINAL
// concatenated text is checked against the credential (a token split across
// output_text parts only appears after concatenation).
func ValidateResponses(resp *ResponsesResponse, apiKey string) error {
	if resp.Error != nil || resp.Status == "failed" {
		return ErrResponseFailed
	}
	hasOutputText := false
	for _, item := range resp.Output {
		for _, part := range item.Content {
			if part.Type != "output_text" {
				continue
			}
			if part.Text == nil {
				return ErrInvalidResponse
			}
			hasOutputText = true
		}
	}
	if resp.OutputText != nil {
		hasOutputText = true
	}
	if !hasOutputText {
		return ErrInvalidResponse
	}
	if apiKey != "" && strings.Contains(resp.Text(), apiKey) {
		return ErrCredentialLeak
	}
	return nil
}
