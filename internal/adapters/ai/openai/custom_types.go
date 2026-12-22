package openai

import (
	"encoding/json"
	"errors"
)

// customContent is the message body of the custom multimodal wire (R2/R3): a
// JSON string for a text-only message, byte-identical to the platform marshal
// of the same string, or a JSON array of parts. It only ever holds a closed
// value (a string or a typed slice), never an arbitrary interface. The
// constructors below are its only producers: json.Marshal cannot fail on a
// string or on these typed slices, and a failure leaves the payload empty so
// MarshalJSON reports it instead of sending null.
type customContent struct {
	raw json.RawMessage
}

// MarshalJSON returns the payload unchanged. An empty payload is a programming
// error: emitting null as content would reach the endpoint as an invalid body.
func (c customContent) MarshalJSON() ([]byte, error) {
	if len(c.raw) == 0 {
		return nil, errors.New("custom content is empty")
	}
	return c.raw, nil
}

// textContent wraps a message text as the JSON string content (R3: identical
// bytes to the #16 marshal of the same string, including the empty one).
func textContent(text string) customContent {
	raw, err := json.Marshal(text)
	if err != nil {
		return customContent{}
	}
	return customContent{raw: raw}
}

// chatPartsContent wraps Chat Completions parts as the JSON array content.
func chatPartsContent(parts []customChatPart) customContent {
	raw, err := json.Marshal(parts)
	if err != nil {
		return customContent{}
	}
	return customContent{raw: raw}
}

// responsesPartsContent wraps Responses parts as the JSON array content.
func responsesPartsContent(parts []customResponsesPart) customContent {
	raw, err := json.Marshal(parts)
	if err != nil {
		return customContent{}
	}
	return customContent{raw: raw}
}

// customChatPart is one part of a Chat Completions content array (R4). Text is
// present on the text part (even empty) and omitted from media parts; the
// media fields appear only on their own part.
type customChatPart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text"`
	ImageURL   *customImageURL   `json:"image_url,omitempty"`
	InputAudio *customInputAudio `json:"input_audio,omitempty"`
	File       *customFile       `json:"file,omitempty"`
}

// MarshalJSON drops an empty text from the media parts: only the text part
// carries text, and there the key is always present, even empty (Task 1
// contract). The outer *string shadows the embedded Text field: nil omits the
// key, a non-nil pointer emits it even when empty.
func (p customChatPart) MarshalJSON() ([]byte, error) {
	type chatPartAlias customChatPart
	wire := struct {
		chatPartAlias
		Text *string `json:"text,omitempty"`
	}{chatPartAlias: chatPartAlias(p)}
	if p.Type == "text" || p.Text != "" {
		wire.Text = &p.Text
	}
	return json.Marshal(wire)
}

type customImageURL struct {
	URL string `json:"url"`
}

type customInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type customFile struct {
	FileData string `json:"file_data"`
	Filename string `json:"filename,omitempty"`
}

// customResponsesPart is one part of a Responses input content array (R4).
type customResponsesPart struct {
	Type     string             `json:"type"`
	Text     string             `json:"text"`
	ImageURL string             `json:"image_url,omitempty"`
	AudioURL string             `json:"audio_url,omitempty"`
	FileData string             `json:"file_data,omitempty"`
	Filename string             `json:"filename,omitempty"`
	Format   *customAudioFormat `json:"format,omitempty"`
}

// MarshalJSON drops an empty text from the media parts: only input_text carries
// text, and there the key is always present, even empty (Task 1 contract). The
// outer *string shadows the embedded Text field: nil omits the key, a non-nil
// pointer emits it even when empty.
func (p customResponsesPart) MarshalJSON() ([]byte, error) {
	type responsesPartAlias customResponsesPart
	wire := struct {
		responsesPartAlias
		Text *string `json:"text,omitempty"`
	}{responsesPartAlias: responsesPartAlias(p)}
	if p.Type == "input_text" || p.Text != "" {
		wire.Text = &p.Text
	}
	return json.Marshal(wire)
}

type customAudioFormat struct {
	Type string `json:"type"`
}

// customMessage is one message of either custom request, role before content.
type customMessage struct {
	Role    string        `json:"role"`
	Content customContent `json:"content"`
}

// customChatRequest and customResponsesRequest carry the #16 tags and field
// order; store is always sent, never omitted.
type customChatRequest struct {
	Model       string          `json:"model"`
	Messages    []customMessage `json:"messages"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Temperature float64         `json:"temperature,omitempty"`
}

type customResponsesRequest struct {
	Model           string          `json:"model"`
	Input           []customMessage `json:"input"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	Store           bool            `json:"store"`
}

// mappedMessage is the intermediate message between the service request and the
// wire: notes are the degradation notes, retryNotes the notes a text-only retry
// appends, and parts the parts of the target style (customChatPart or
// customResponsesPart).
type mappedMessage struct {
	role       string
	text       string
	notes      []string
	retryNotes []string
	parts      []any
}
