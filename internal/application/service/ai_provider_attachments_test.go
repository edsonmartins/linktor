package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessage_WithAttachments(t *testing.T) {
	msg := Message{
		Role:    "user",
		Content: "olha isso",
		Attachments: []MediaAttachment{{
			ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: "https://cdn/a.png", SizeBytes: 100, Data: []byte{1, 2},
		}},
	}
	b, err := json.Marshal(msg)
	require.NoError(t, err)
	assert.Equal(t, `{"role":"user","content":"olha isso","attachments":[{"id":"att-1","type":"image","mime_type":"image/png","filename":"a.png","url":"https://cdn/a.png","size_bytes":100}]}`, string(b))
	assert.NotContains(t, string(b), `"data"`)

	var got Message
	require.NoError(t, json.Unmarshal(b, &got))
	msg.Attachments[0].Data = nil
	got.Attachments[0].Data = nil
	assert.Equal(t, msg, got)

	plain, err := json.Marshal(Message{Role: "user", Content: "x"})
	require.NoError(t, err)
	assert.Equal(t, `{"role":"user","content":"x"}`, string(plain))
	assert.NotContains(t, string(plain), `"attachments"`)

	minimal, err := json.Marshal(MediaAttachment{Type: "image"})
	require.NoError(t, err)
	assert.Equal(t, `{"type":"image"}`, string(minimal), "type é sempre presente; id/mime_type/filename/url/size_bytes usam omitempty")
}

func TestCompletionResponse_WithAttachments(t *testing.T) {
	resp := CompletionResponse{
		Content:          "ok",
		Attachments:      []MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("img"), SizeBytes: 3}},
		AttachmentIssues: []OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
	}
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Equal(t, `{"content":"ok","model":"","tokens_used":0,"prompt_tokens":0,"completion_tokens":0,"finish_reason":"","latency_ms":0,"attachments":[{"type":"image","mime_type":"image/png","size_bytes":3}]}`, string(b))
	assert.NotContains(t, string(b), `"data"`)
	assert.NotContains(t, string(b), `"AttachmentIssues"`)

	plain, err := json.Marshal(CompletionResponse{Content: "ok"})
	require.NoError(t, err)
	assert.Equal(t, `{"content":"ok","model":"","tokens_used":0,"prompt_tokens":0,"completion_tokens":0,"finish_reason":"","latency_ms":0}`, string(plain))
	assert.NotContains(t, string(plain), `"attachments"`)
}

func TestCompletionRequest_MessageIDNotSerialized(t *testing.T) {
	req := CompletionRequest{Model: "m", MessageID: "msg-1", Messages: []Message{{Role: "user", Content: "hi"}}}
	b, err := json.Marshal(req)
	require.NoError(t, err)
	assert.Equal(t, `{"messages":[{"role":"user","content":"hi"}],"model":"m","max_tokens":0,"temperature":0}`, string(b))
	assert.NotContains(t, string(b), "message_id")
	assert.NotContains(t, string(b), "msg-1")
}
