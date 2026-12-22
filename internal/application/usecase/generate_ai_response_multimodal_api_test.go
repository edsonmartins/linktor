package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiMessageRepo struct{ repository.MessageRepository }
type apiLinkedRepo struct{ apiMessageRepo }

func (*apiLinkedRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func TestMultimodalAPI_SetterAndOutputField(t *testing.T) {
	uc := usecase.NewGenerateAIResponseUseCase(nil, nil, nil, nil, nil, nil, nil, nil)
	require.Error(t, uc.SetMultimodalDeps(nil, nil, nil, egress.Policy{}, ""))
	require.ErrorContains(t, uc.SetMultimodalDeps(&apiMessageRepo{}, nil, nil, egress.Policy{}, ""), "message link lookup is required")
	require.NoError(t, uc.SetMultimodalDeps(&apiLinkedRepo{}, nil, nil, egress.Policy{}, ""))

	b, err := json.Marshal(usecase.GenerateAIResponseOutput{Response: "ok"})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "attachments")

	out := usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/x.png"}}}
	b, err = json.Marshal(out)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"attachments"`)
	assert.Contains(t, string(b), "https://api.test/x.png")
}
