package mediamap

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func marshalPart(t *testing.T, part ChatPart) map[string]any {
	t.Helper()
	raw, err := json.Marshal(part)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got), string(raw))
	return got
}

func TestChatPartMarshal(t *testing.T) {
	t.Run("text_preserva_vazio", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "text", Text: ""})
		assert.Equal(t, map[string]any{"type": "text", "text": ""}, got)
	})

	t.Run("text_com_valor", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "text", Text: "olá \"x\"\n"})
		assert.Equal(t, map[string]any{"type": "text", "text": "olá \"x\"\n"}, got)
	})

	t.Run("image_url", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,YWJj"}})
		assert.Equal(t, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:image/png;base64,YWJj"},
		}, got)
	})

	t.Run("input_audio", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "input_audio", InputAudio: &InputAudio{Data: "YWJj", Format: "wav"}})
		assert.Equal(t, map[string]any{
			"type":        "input_audio",
			"input_audio": map[string]any{"data": "YWJj", "format": "wav"},
		}, got)
	})

	t.Run("file_com_nome", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "file", File: &File{FileData: "data:application/pdf;base64,YWJj", Filename: "doc.pdf"}})
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{"file_data": "data:application/pdf;base64,YWJj", "filename": "doc.pdf"},
		}, got)
	})

	t.Run("file_sem_nome_omite_filename", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "file", File: &File{FileData: "data:application/octet-stream;base64,YWJj"}})
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{"file_data": "data:application/octet-stream;base64,YWJj"},
		}, got)
	})

	t.Run("parte_de_midia_omite_text", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", ImageURL: &ImageURL{URL: "u"}})
		_, hasText := got["text"]
		assert.False(t, hasText, "partes de mídia não carregam a chave text")
	})

	t.Run("text_nao_vazio_em_outro_tipo_aparece", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", Text: "x", ImageURL: &ImageURL{URL: "u"}})
		assert.Equal(t, map[string]any{
			"type":      "image_url",
			"text":      "x",
			"image_url": map[string]any{"url": "u"},
		}, got)
	})

	t.Run("slice_com_texto_vazio", func(t *testing.T) {
		raw, err := json.Marshal([]ChatPart{{Type: "text", Text: ""}})
		require.NoError(t, err)
		assert.JSONEq(t, `[{"type":"text","text":""}]`, string(raw))
	})
}
