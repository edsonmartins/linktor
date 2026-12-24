package usecase_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_Logs(t *testing.T) {
	if os.Getenv("AI_USECASE_INPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_MultimodalInput_Logs$")
		cmd.Env = append(os.Environ(), "AI_USECASE_INPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, want := range []string{
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"reason":"media_out_of_scope"`,
			`"reason":"link_lookup_failed"`,
		} {
			assert.Contains(t, string(b), want)
		}
		// Non-custom scenario (in5): its attachment degrades with its own id.
		assert.Regexp(t,
			`"msg":"ai_attachment_degraded"[^\n]*"reason":"media_out_of_scope"[^\n]*"attachment_id":"att-3"`,
			string(b))
		assert.NotContains(t, string(b), "db-secret")
		assert.NotContains(t, string(b), "db-link-secret")
		assert.NotContains(t, string(b), "https://api.test/api/v1/media/attachments/other/x.png")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))

	// Operational FindByID error after a valid link propagates and logs lookup_failed.
	p1 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkedFailure := &mmMessageRepo{lookupErr: errors.New("db-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1"}}}
	uc1, _ := mmSetup(t, "webchat", linkedFailure, p1, newMMStore(), nil)
	in1 := mmInput()
	in1.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc1.Execute(context.Background(), in1)
	require.Error(t, err)
	require.Equal(t, []string{"link", "message"}, linkedFailure.order)

	// Absent message (MESSAGE_NOT_FOUND) degrades with its own log.
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p2, newMMStore(), nil)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)

	// Message from another conversation: unlinked log + visible note.
	p3 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	foreign := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "other-conv", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}}}}
	uc3, _ := mmSetup(t, "webchat", foreign, p3, newMMStore(), nil)
	in3 := mmInput()
	in3.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc3.Execute(context.Background(), in3)
	require.NoError(t, err)

	// Out-of-scope media URL degrades with a sanitized log (no URL in logs).
	p4 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	outOfScope := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-2", Type: "image", URL: "https://api.test/api/v1/media/attachments/other/x.png"}}}}}
	uc4, _ := mmSetup(t, "webchat", outOfScope, p4, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	in4 := mmInput()
	in4.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc4.Execute(context.Background(), in4)
	require.NoError(t, err)

	// Non-custom provider with an out-of-scope attachment degrades with a
	// sanitized media_out_of_scope log and stays without attachments.
	p5 := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	nc := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-3", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}}}
	uc5, _ := mmSetup(t, "webchat", nc, p5, newMMStore(), nil)
	in5 := mmInput()
	in5.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = uc5.Execute(context.Background(), in5)
	require.NoError(t, err)

	// Link lookup failure propagates without loading attachments.
	p6 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkFail := &mmMessageRepo{linkErr: errors.New("db-link-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-4", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/x.png"}}}}}
	uc6, _ := mmSetup(t, "webchat", linkFail, p6, newMMStore(), nil)
	in6 := mmInput()
	in6.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc6.Execute(context.Background(), in6)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p6.lastReq)
	require.Equal(t, []string{"link"}, linkFail.order)
}

// A hostile message_id (signed URL or credential) must never reach input,
// output, or audit logs: only canonical UUIDs are logged.
func TestGenerateAIResponse_HostileMessageIDNotLogged(t *testing.T) {
	if os.Getenv("AI_USECASE_HOSTILE_MSGID_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_HostileMessageIDNotLogged$")
		cmd.Env = append(os.Environ(), "AI_USECASE_HOSTILE_MSGID_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		out := string(b)
		for _, want := range []string{
			`"msg":"ai_attachment_message_repo_unconfigured"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_response_audit_failed"`,
		} {
			assert.Contains(t, out, want)
		}
		// Non-custom scenario (nonCustomRepo): attachment_id identifies its event.
		assert.Regexp(t,
			`"msg":"ai_attachment_degraded"[^\n]*"reason":"media_out_of_scope"[^\n]*"attachment_id":"att-2"`,
			out)
		assert.NotContains(t, out, "signed-secret-credential")
		assert.NotContains(t, out, "https://api.test/api/v1/media")
		assert.NotContains(t, out, `"message_id"`)
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	const hostile = "https://api.test/api/v1/media/x.png?sig=signed-secret-credential"
	input := func(provider entity.AIProviderType) *usecase.GenerateAIResponseInput {
		in := mmInput()
		in.MessageID = hostile
		in.Bot = mmBot(provider)
		return in
	}

	// Input log emitted by custom bots before the multimodal setter is wired.
	noSetterProvider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return noSetterProvider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	noSetter := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), nil, &mmResponseRepo{},
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	_, err := noSetter.Execute(context.Background(), input(entity.AIProviderCustom))
	require.NoError(t, err)

	// Missing message, lookup failure, unlinked and degraded input logs.
	missingProvider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	ucMissing, _ := mmSetup(t, "webchat", &mmMessageRepo{}, missingProvider, newMMStore(), nil)
	_, err = ucMissing.Execute(context.Background(), input(entity.AIProviderCustom))
	require.NoError(t, err)

	lookupProvider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	ucLookup, _ := mmSetup(t, "webchat", &mmMessageRepo{linkErr: errors.New("db down")}, lookupProvider, newMMStore(), nil)
	_, err = ucLookup.Execute(context.Background(), input(entity.AIProviderCustom))
	require.Error(t, err)

	foreignRepo := &mmMessageRepo{msgs: map[string]*entity.Message{hostile: {ID: hostile, ConversationID: "other-conv"}}}
	foreignProvider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	ucForeign, _ := mmSetup(t, "webchat", foreignRepo, foreignProvider, newMMStore(), nil)
	_, err = ucForeign.Execute(context.Background(), input(entity.AIProviderCustom))
	require.NoError(t, err)

	scopedRepo := &mmMessageRepo{msgs: map[string]*entity.Message{hostile: {ID: hostile, ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/other/x.png"}}}}}
	scopedProvider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	ucScoped, _ := mmSetup(t, "webchat", scopedRepo, scopedProvider, newMMStore(), nil)
	_, err = ucScoped.Execute(context.Background(), input(entity.AIProviderCustom))
	require.NoError(t, err)

	nonCustomRepo := &mmMessageRepo{msgs: map[string]*entity.Message{hostile: {ID: hostile, ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-2", Type: "image", URL: "https://api.test/a.png"}}}}}
	nonCustomProvider := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	ucNonCustom, _ := mmSetup(t, "webchat", nonCustomRepo, nonCustomProvider, newMMStore(), nil)
	_, err = ucNonCustom.Execute(context.Background(), input(entity.AIProviderOpenAI))
	require.NoError(t, err)

	// Output attachment logs and audit failure log.
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	outputProvider := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 3, Reason: "hostile-reason"}},
		Attachments: []service.MediaAttachment{
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: wav, SizeBytes: int64(len(wav))},
			{Type: "document", MimeType: "text/html", Filename: "evil.html", Data: []byte("<html>evil</html>")},
		}}}
	ucOutput, audit := mmSetup(t, "webchat", mmLinkedRepoFor(hostile), outputProvider, newMMStore(), nil)
	audit.failErr = errors.New("db down")
	_, err = ucOutput.Execute(context.Background(), input(entity.AIProviderCustom))
	require.NoError(t, err)
}
