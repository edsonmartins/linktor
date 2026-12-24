package mediamap

import "encoding/json"

// ChatPart is one part of a Chat Completions content array (R4). Text is
// present on the text part (even empty) and omitted from media parts; the
// media fields appear only on their own part.
type ChatPart struct {
	Type       string      `json:"type"`
	Text       string      `json:"text"`
	ImageURL   *ImageURL   `json:"image_url,omitempty"`
	InputAudio *InputAudio `json:"input_audio,omitempty"`
	File       *File       `json:"file,omitempty"`
}

// MarshalJSON drops an empty text from the media parts: only the text part
// carries text, and there the key is always present, even empty. The outer
// *string shadows the embedded Text field: nil omits the key, a non-nil
// pointer emits it even when empty.
func (p ChatPart) MarshalJSON() ([]byte, error) {
	type chatPartAlias ChatPart
	wire := struct {
		chatPartAlias
		Text *string `json:"text,omitempty"`
	}{chatPartAlias: chatPartAlias(p)}
	if p.Type == "text" || p.Text != "" {
		wire.Text = &p.Text
	}
	return json.Marshal(wire)
}

type ImageURL struct {
	URL string `json:"url"`
}

type InputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type File struct {
	FileData string `json:"file_data"`
	Filename string `json:"filename,omitempty"`
}
