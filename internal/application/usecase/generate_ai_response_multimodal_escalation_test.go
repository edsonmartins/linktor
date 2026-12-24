package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError(t *testing.T) {
	secretErr := errors.New(`POST https://api.openai.com/v1/chat/completions failed: key sk-secret-credential file a.png data:image/png;base64,QUJD`)
	for _, provider := range append([]entity.AIProviderType{entity.AIProviderCustom}, mmNonCustomProviders...) {
		t.Run(string(provider), func(t *testing.T) {
			p := &mmProvider{name: provider, err: secretErr}
			uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, newMMStore(), nil)
			in := mmInput()
			in.Bot = mmBot(provider)
			in.Bot.Config.FallbackMessage = "fallback"
			out, err := uc.Execute(context.Background(), in)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Response)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			raw, err := json.Marshal(out)
			require.NoError(t, err)
			for _, forbidden := range []string{
				"api.openai.com", "sk-secret-credential", "a.png", "data:image/png",
			} {
				assert.NotContains(t, string(raw), forbidden)
			}
			assert.Nil(t, audit.last, "falha do adapter não persiste auditoria")
		})
	}
}
