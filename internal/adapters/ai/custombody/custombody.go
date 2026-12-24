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
	return scanJSON(respBody, apiKey, true, 0, false)
}

// ScanLegacyJSON preserves literal duplicate-key checks for authenticated
// custom Chat Completions and Embeddings.
func ScanLegacyJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, false, 0, false)
}

// ScanCompletionJSON is the custom completion scanner: it keeps the duplicate
// key/credential checks and caps the token count so a body near the wire limit
// cannot amplify into millions of tiny tokens/parts.
func ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error {
	return scanJSON(respBody, apiKey, strict, 32768, true)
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

func scanJSON(respBody []byte, apiKey string, strict bool, maxTokens int, conditionalDup bool) error {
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
	for count := 0; ; count++ {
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
		// Checked after EOF so a body with exactly maxTokens tokens is accepted.
		if maxTokens > 0 && count >= maxTokens {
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
				if (!conditionalDup || strict || apiKey != "") && stack[len(stack)-1].keys[key] {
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

// ResponsesOutputItem is one entry of output[]. Status/Result carry
// image_generation_call output; Content carries message parts.
type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Status  string                 `json:"status,omitempty"`
	Result  *string                `json:"result,omitempty"`
	Content []ResponsesContentItem `json:"content"`
}

// URLValue decodes a media URL field that may be a JSON string or an object
// carrying "url" (e.g. {"url": "https://..."}). Unknown shapes are ignored
// instead of failing the whole response decode.
type URLValue string

func (v *URLValue) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = URLValue(s)
		return nil
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &obj); err == nil {
		*v = URLValue(obj.URL)
		return nil
	}
	*v = ""
	return nil
}

// ResponsesContentItem is one entry of output[].content[]. Text is a pointer so
// a missing key or explicit null is distinguishable from an explicit empty
// string (explicit "" is valid; missing/null is not). Media fields mirror the
// known Responses media parts; citations/annotations are never read.
type ResponsesContentItem struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text"`
	ImageURL URLValue        `json:"image_url,omitempty"`
	AudioURL URLValue        `json:"audio_url,omitempty"`
	FileURL  URLValue        `json:"file_url,omitempty"`
	VideoURL URLValue        `json:"video_url,omitempty"`
	URL      URLValue        `json:"url,omitempty"`
	FileData string          `json:"file_data,omitempty"`
	Data     string          `json:"data,omitempty"`
	Format   json.RawMessage `json:"format,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Filename string          `json:"filename,omitempty"`
}

// FormatMIME extracts a MIME from format when it is a string or {"type":...}.
func (c ResponsesContentItem) FormatMIME() string {
	if len(c.Format) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(c.Format, &s); err == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(c.Format, &obj); err == nil {
		return obj.Type
	}
	return ""
}

// ResponsesUsage is the Responses API token usage block.
type ResponsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// UnmarshalJSON isolates malformed media in output[] without weakening the
// envelope or strict decoding of message content.
func (r *ResponsesResponse) UnmarshalJSON(data []byte) error {
	type responseAlias ResponsesResponse
	var decoded responseAlias
	wire := struct {
		*responseAlias
		Output []json.RawMessage `json:"output"`
	}{responseAlias: &decoded}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for _, raw := range wire.Output {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		var item ResponsesOutputItem
		if err := json.Unmarshal(raw, &item); err != nil {
			switch probe.Type {
			case "image_generation_call":
				// Keep its type for the extractor's invalid_media issue even
				// when content decoding failed (e.g. malformed output_text).
				item = ResponsesOutputItem{Type: probe.Type}
			case "message":
				return err
			default:
				if errors.Is(err, ErrInvalidResponse) {
					return err
				}
				continue
			}
		}
		decoded.Output = append(decoded.Output, item)
	}
	*r = ResponsesResponse(decoded)
	return nil
}

// UnmarshalJSON decodes type and status before interpreting content. Content
// is parsed part by part: a media part with a wrong-typed field is reduced to
// its type with no payload (so validation discards only that part) instead of
// failing the whole response. Parts with neither output_text nor media type
// carry no validation, extraction or Text() meaning and are not stored.
// output_text decodes only text (strict: a malformed text value fails the
// response) and ignores media fields, matching the previous decoder.
// Non-terminal image_generation_call items (failed or in_progress) return
// before content is parsed, so malformed content cannot turn an ignored state
// into a malformed item.
func (o *ResponsesOutputItem) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type    string          `json:"type"`
		Status  json.RawMessage `json:"status,omitempty"`
		Result  json.RawMessage `json:"result,omitempty"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*o = ResponsesOutputItem{Type: wire.Type}
	if wire.Type == "image_generation_call" && len(wire.Status) > 0 {
		if err := json.Unmarshal(wire.Status, &o.Status); err != nil {
			return err
		}
		if o.Status == "failed" || o.Status == "in_progress" {
			return nil
		}
	}
	if len(wire.Result) > 0 && string(wire.Result) != "null" {
		var result string
		if err := json.Unmarshal(wire.Result, &result); err == nil {
			o.Result = &result
		}
	}
	if len(wire.Content) > 0 && string(wire.Content) != "null" {
		dec := json.NewDecoder(bytes.NewReader(wire.Content))
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			var parts []json.RawMessage
			return json.Unmarshal(wire.Content, &parts)
		}
		var part contentPart
		for dec.More() {
			part = contentPart{}
			if err := dec.Decode(&part); err != nil {
				return err
			}
			if part.keep {
				o.Content = append(o.Content, part.item)
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	return nil
}

// contentPart decodes one output[].content[] element, materializing only the
// parts that carry validation, extraction or Text() meaning.
type contentPart struct {
	item  ResponsesContentItem
	probe struct {
		Type string `json:"type"`
	}
	keep bool
}

func (p *contentPart) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &p.probe); err != nil {
		return nil
	}
	if p.probe.Type == "output_text" {
		var text struct {
			Text *string `json:"text"`
		}
		if err := json.Unmarshal(data, &text); err != nil {
			return ErrInvalidResponse
		}
		p.item = ResponsesContentItem{Type: "output_text", Text: text.Text}
		p.keep = true
		return nil
	}
	if !isResponsesMediaPartType(p.probe.Type) {
		// Parts with no text or media semantics (empty objects, unknown
		// types) affect neither validation, extraction nor Text(); dropping
		// them keeps a body packed with tiny parts from amplifying memory.
		return nil
	}
	if err := json.Unmarshal(data, &p.item); err != nil {
		p.item = ResponsesContentItem{Type: p.probe.Type}
	}
	p.keep = true
	return nil
}

// isResponsesMediaPartType reports the content part types handled by
// ValidateResponsesAndMedia.
func isResponsesMediaPartType(typ string) bool {
	switch typ {
	case "output_image", "input_image", "image_url",
		"input_audio", "output_audio", "audio_url",
		"input_file", "output_file", "file_url",
		"input_video", "output_video", "video_url":
		return true
	}
	return false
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

// ValidateResponses enforces the Responses contract on an already-decoded body
// using the same media validation/extraction decision as the adapter.
func ValidateResponses(resp *ResponsesResponse, apiKey string) error {
	_, _, err := ValidateResponsesAndMedia(resp, apiKey)
	return err
}
