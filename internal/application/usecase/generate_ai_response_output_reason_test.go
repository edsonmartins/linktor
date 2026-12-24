package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputIssueReasonClosedSet(t *testing.T) {
	pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 1, Reason: "hostile-reason?token=sensitive-token"}}}}
	u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, newMMStore(), nil)
	i := mmInput()
	i.Bot = mmBot(entity.AIProviderCustom)
	o, err := u.Execute(context.Background(), i)
	require.NoError(t, err)
	assert.Contains(t, o.Response, "mídia inválida")
	assert.NotContains(t, o.Response, "hostile-reason")
	assert.NotContains(t, o.Response, "sensitive-token")
}
