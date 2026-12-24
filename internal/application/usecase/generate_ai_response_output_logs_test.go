package usecase_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLogFields(t *testing.T) {
	if os.Getenv("AI_USECASE_OUTPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_OutputLogFields$")
		cmd.Env = append(os.Environ(), "AI_USECASE_OUTPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"message_id":"` + mmValidMessageID + `"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"capability_rejected"`,
			`"reason":"mime_rejected"`,
			`"reason":"invalid_media"`,
			`"type":"audio"`, `"mime_type":"audio/wav"`,
			`"type":"document"`, `"mime_type":"text/html"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "x-evil-param")
		assert.NotContains(t, string(b), "sensitive-query-value")
		assert.NotContains(t, string(b), "hostile-reason")
		assert.NotContains(t, string(b), "sensitive-token")
		assert.NotContains(t, string(b), "raw-conversation")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 3, Reason: "hostile-reason?token=sensitive-token"}},
		Attachments: []service.MediaAttachment{
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: wav, SizeBytes: int64(len(wav))},
			{Type: "document", MimeType: "text/html; x-evil-param=1", Filename: "evil.html?sig=sensitive-query-value", Data: []byte("<html>evil</html>")},
		}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, newMMStore(), nil)
	in := mmInput()
	in.MessageID = mmValidMessageID
	in.ConversationID = "raw-conversation"
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
}

func TestGenerateAIResponse_OutputLogHostileDeclaredMetadata(t *testing.T) {
	if os.Getenv("AI_USECASE_OUTPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_OutputLogHostileDeclaredMetadata$")
		cmd.Env = append(os.Environ(), "AI_USECASE_OUTPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		logs := string(b)
		for _, field := range []string{
			`"msg":"ai_output_attachment_skipped"`,
			`"message_id":"` + mmValidMessageID + `"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"storage_unavailable"`,
			`"type":"image"`, `"mime_type":"image/png"`,
			`"type":"audio"`, `"mime_type":"audio/mpeg"`,
			`"type":"document"`, `"mime_type":"application/pdf"`,
		} {
			assert.Contains(t, logs, field)
		}
		for _, hostile := range []string{
			"//host/token",
			"host/token",
			"evil.example",
			"application/" + strings.Repeat("a", 200),
			"hostilemarker",
			"applicationpdf",
			"application//pdf",
		} {
			assert.NotContains(t, logs, hostile)
		}
		assert.Equal(t, 2, strings.Count(logs, `"mime_type":"audio/mpeg"`), "audio/mp3 must log as audio/mpeg")
		assert.Equal(t, 4, strings.Count(logs, `"mime_type"`), "only known MIME metadata may reach logs")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "ok.png"},
			{Type: "audio", MimeType: "audio/mpeg", Filename: "ok.mp3"},
			{Type: "audio", MimeType: "audio/mp3", Filename: "alias.mp3"},
			{Type: "document", MimeType: "application/pdf", Filename: "ok.pdf"},
			{Type: "image", MimeType: "host/token", Filename: "g.bin"},
			{Type: "image", MimeType: "//host/token", Filename: "a.bin"},
			{Type: "image", MimeType: "https://evil.example/token", Filename: "b.bin"},
			{Type: "document", MimeType: "application/" + strings.Repeat("a", 200), Filename: "c.bin"},
			{Type: "document", MimeType: "text/plain\x07hostilemarker", Filename: "d.bin"},
			{Type: "document", MimeType: "applicationpdf", Filename: "e.bin"},
			{Type: "document", MimeType: "application//pdf", Filename: "f.bin"},
		}}}
	// Nil media store fails with storage_unavailable before any MIME detection,
	// so only the provider-declared metadata reaches the log fields.
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, nil, nil)
	in := mmInput()
	in.MessageID = mmValidMessageID
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
}
