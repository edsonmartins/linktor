package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
)

// TestChatContractInputContent pins the input contract: ChatMessage.Content is
// any so text-only stays a JSON string (byte-identical) and attachments
// serialize as a []mediamap.ChatPart array.
func TestChatContractInputContent(t *testing.T) {
	content, ok := reflect.TypeOf(ChatMessage{}).FieldByName("Content")
	require.True(t, ok)
	require.Equal(t, reflect.Interface, content.Type.Kind(),
		"ChatMessage.Content (entrada) deve ser any: string sem anexos, []mediamap.ChatPart com anexos")

	msg := ChatMessage{Role: "user"}
	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf("oi"))
	raw, err := json.Marshal(ChatCompletionRequest{Model: "m", Messages: []ChatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":"oi"}]}`, string(raw),
		"texto-only continua content string")

	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf([]mediamap.ChatPart{{Type: "text", Text: "oi"}}))
	raw, err = json.Marshal(ChatCompletionRequest{Model: "m", Messages: []ChatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"oi"}]}]}`, string(raw),
		"entrada multipart: content é o array de partes")
}

// TestChatContractResponseStrictText pins the response contract: Choice.Message
// decodes content strictly as string; a numeric content is an unmarshal error.
func TestChatContractResponseStrictText(t *testing.T) {
	message, ok := reflect.TypeOf(Choice{}).FieldByName("Message")
	require.True(t, ok)
	content, ok := message.Type.FieldByName("Content")
	require.True(t, ok)
	assert.Equal(t, reflect.String, content.Type.Kind(),
		"resposta decodifica content estritamente como string")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":42},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "gpt-4", Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err, "content numérico na resposta não pode ser aceito")
}
