package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupConfirmBoundedByCallBudget(t *testing.T) {
	store := newMMStore()
	provider := cleanupOutputProvider()
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), provider, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	callerDeadline := time.Now().Add(1500 * time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), callerDeadline)
	defer cancel()
	var attempted *entity.AIResponse
	audit.create = func(resp *entity.AIResponse) error {
		attempted = resp
		cancel()
		return context.Canceled
	}
	var lookupDeadline time.Time
	audit.find = func(ctx context.Context, id string) (*entity.AIResponse, error) {
		var ok bool
		lookupDeadline, ok = ctx.Deadline()
		require.True(t, ok)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	start := time.Now()
	out, err := uc.Execute(ctx, in)
	require.NoError(t, err)
	require.NotNil(t, attempted)
	require.False(t, lookupDeadline.IsZero())
	assert.False(t, lookupDeadline.After(callerDeadline))
	assert.Less(t, time.Since(start), callerDeadline.Sub(start)+300*time.Millisecond)
	require.Len(t, out.Attachments, 1)
	assert.Len(t, store.snap().objects, 1)

	// The next custom call must be able to acquire the only slot.
	audit.create = nil
	provider.lastReq = nil
	next, stop := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer stop()
	_, err = uc.Execute(next, in)
	require.NoError(t, err)
	require.NotNil(t, provider.lastReq)
}
