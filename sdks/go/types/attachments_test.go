package types

import (
	"encoding/json"
	"testing"
)

func TestMessageContentUnmarshalsAttachmentsInOrder(t *testing.T) {
	raw := `{"text":"hi","attachments":[{"url":"https://cdn/1.jpg","type":"image","mimeType":"image/jpeg","filename":"1.jpg","size":10},{"url":"https://cdn/2.pdf","type":"document"}]}`
	var content MessageContent
	if err := json.Unmarshal([]byte(raw), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(content.Attachments) != 2 {
		t.Fatalf("attachments = %+v", content.Attachments)
	}
	if content.Attachments[0].URL != "https://cdn/1.jpg" || content.Attachments[0].Type != "image" ||
		content.Attachments[0].MimeType != "image/jpeg" || content.Attachments[0].Size != 10 {
		t.Fatalf("first attachment = %+v", content.Attachments[0])
	}
	if content.Attachments[1].URL != "https://cdn/2.pdf" || content.Attachments[1].Type != "document" {
		t.Fatalf("second attachment = %+v", content.Attachments[1])
	}
}

func TestSendInputsMarshalAttachments(t *testing.T) {
	msg, err := json.Marshal(SendMessageInput{Attachments: []AttachmentInput{{
		URL: "https://cdn/1.png", Type: "image", Filename: "1.png", MimeType: "image/png", SizeBytes: 42,
	}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]interface{}
	_ = json.Unmarshal(msg, &got)
	atts, _ := got["attachments"].([]interface{})
	if len(atts) != 1 {
		t.Fatalf("send attachments = %v", got)
	}
	att := atts[0].(map[string]interface{})
	if att["mime_type"] != "image/png" || att["size_bytes"] != float64(42) {
		t.Fatalf("attachment shape = %v", att)
	}

	direct, err := json.Marshal(DirectSendInput{
		ChannelID: "ch",
		To:        "+55",
		Attachments: []AttachmentInput{{
			URL: "https://cdn/2.pdf", Type: "document",
		}},
	})
	if err != nil {
		t.Fatalf("marshal direct: %v", err)
	}
	var dgot map[string]interface{}
	_ = json.Unmarshal(direct, &dgot)
	dAtts, _ := dgot["attachments"].([]interface{})
	if len(dAtts) != 1 {
		t.Fatalf("direct attachments = %v", dgot)
	}
}
