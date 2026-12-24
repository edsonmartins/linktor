package usecase_test

import (
	"context"
	"errors"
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

func TestGenerateAIResponse_AuditFailureLog(t *testing.T) {
	if os.Getenv("AI_USECASE_AUDIT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_AuditFailureLog$")
		cmd.Env = append(os.Environ(), "AI_USECASE_AUDIT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_response_audit_failed"`,
			`"message_id":"` + mmValidMessageID + `"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"audit_write_failed"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.GreaterOrEqual(t, strings.Count(string(b), `"msg":"ai_response_audit_failed"`), 2, "custom and non-custom audit failures must both log")
		assert.NotContains(t, string(b), "db down")
		assert.NotContains(t, string(b), "raw-conversation")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	// custom
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepoFor(mmValidMessageID), p, newMMStore(), nil)
	audit.failErr = errors.New("db down")
	in := mmInput()
	in.MessageID = mmValidMessageID
	in.ConversationID = "raw-conversation"
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	// non-custom
	p2 := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc2, audit2 := mmSetup(t, "webchat", mmLinkedRepoFor(mmValidMessageID), p2, newMMStore(), nil)
	audit2.failErr = errors.New("db down")
	in2 := mmInput()
	in2.MessageID = mmValidMessageID
	in2.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)
}
