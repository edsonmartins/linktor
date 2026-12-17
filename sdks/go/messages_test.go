package linktor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/linktor/linktor-go/types"
)

func TestConversationsSendMessagePostsContentAttachmentsAndUnwrapsResponse(t *testing.T) {
	var method, path string
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m1","conversation_id":"conv-1","sender_type":"user","content_type":"image","content":"legenda","status":"pending","attachments":[{"id":"att-1","message_id":"m1","type":"image","url":"https://cdn/1.png","filename":"1.png","mime_type":"image/png","size_bytes":10,"position":0,"delivery_status":"pending","created_at":"2026-12-17T12:00:00Z"},{"id":"att-2","message_id":"m1","type":"image","url":"https://cdn/2.png","filename":"2.png","mime_type":"image/png","size_bytes":20,"position":1,"delivery_status":"pending","created_at":"2026-12-17T12:00:00Z"}]}}`)
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	msg, err := c.Conversations.SendMessage(context.Background(), "conv-1", &types.SendMessageInput{
		Content:     "legenda",
		ContentType: "image",
		Attachments: []types.AttachmentInput{
			{URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 10},
			{URL: "https://cdn/2.png", Type: "image", Filename: "2.png", MimeType: "image/png", SizeBytes: 20},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if method != http.MethodPost || path != "/conversations/conv-1/messages" {
		t.Fatalf("request = %s %s", method, path)
	}
	if body["content"] != "legenda" || body["content_type"] != "image" {
		t.Fatalf("body = %v", body)
	}
	if _, hasText := body["text"]; hasText {
		t.Fatalf("body must send content, not text: %v", body)
	}
	reqAtts, ok := body["attachments"].([]interface{})
	if !ok || len(reqAtts) != 2 {
		t.Fatalf("request attachments = %v", body["attachments"])
	}
	firstReq := reqAtts[0].(map[string]interface{})
	if firstReq["mime_type"] != "image/png" || firstReq["size_bytes"] != float64(10) {
		t.Fatalf("first request attachment = %v", firstReq)
	}
	if msg.ID != "m1" || msg.Content != "legenda" {
		t.Fatalf("message = %+v", msg)
	}
	if len(msg.Attachments) != 2 {
		t.Fatalf("response attachments = %+v", msg.Attachments)
	}
	if msg.Attachments[0].Position != 0 || msg.Attachments[1].Position != 1 ||
		msg.Attachments[0].URL != "https://cdn/1.png" || msg.Attachments[1].URL != "https://cdn/2.png" {
		t.Fatalf("response attachments out of order = %+v", msg.Attachments)
	}
}

func TestConversationsSendTextPostsContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		err := json.NewDecoder(r.Body).Decode(&body)
		_, hasText := body["text"]
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/conversations/conv-1/messages" ||
			body["content"] != "olá" || body["content_type"] != "text" || hasText {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m-text","content":"olá"}}`)
	}))
	defer srv.Close()

	msg, err := NewClient(WithBaseURL(srv.URL)).Conversations.SendText(context.Background(), "conv-1", "olá")
	if err != nil || msg.ID != "m-text" || msg.Content != "olá" {
		t.Fatalf("SendText = %+v, %v", msg, err)
	}
}

func TestMessagesSendDirectPostsAttachmentsAndUnwrapsResponse(t *testing.T) {
	var method, path string
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"m9","conversation_id":"conv-9","channel_id":"ch-1","status":"queued"}}`)
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	res, err := c.Messages.SendDirect(context.Background(), &types.DirectSendInput{
		ChannelID:   "ch-1",
		To:          "+5511999999999",
		ContentType: "image",
		Text:        "legenda",
		Attachments: []types.AttachmentInput{
			{URL: "https://cdn/1.png", Type: "image", MimeType: "image/png", SizeBytes: 10},
		},
	})
	if err != nil {
		t.Fatalf("SendDirect: %v", err)
	}
	if method != http.MethodPost || path != "/messages/send" {
		t.Fatalf("request = %s %s", method, path)
	}
	if body["channel_id"] != "ch-1" || body["to"] != "+5511999999999" || body["text"] != "legenda" {
		t.Fatalf("body = %v", body)
	}
	if atts, ok := body["attachments"].([]interface{}); !ok || len(atts) != 1 {
		t.Fatalf("attachments = %v", body["attachments"])
	}
	if res.ID != "m9" || res.ConversationID != "conv-9" || res.ChannelID != "ch-1" || res.Status != "queued" {
		t.Fatalf("result = %+v", res)
	}
}
