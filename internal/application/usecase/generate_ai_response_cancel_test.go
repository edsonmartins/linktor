package usecase_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_CancelAndSlotRelease(t *testing.T) {
	t.Run("waiting_for_slot_respects_context_and_does_not_leak", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		releaseOnce := sync.OnceFunc(func() { close(release) })
		defer releaseOnce()
		first := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}, started: started, release: release}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, first, newMMStore(), nil)
		in1 := mmInput()
		in1.Bot = mmBot(entity.AIProviderCustom)
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(context.Background(), in1); done <- err }()
		<-started

		second := &mmProvider{out: &service.CompletionResponse{Content: "ok2", Model: "m"}}
		uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, second, newMMStore(), nil)
		in2 := mmInput()
		in2.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := uc2.Execute(ctx, in2)
		assert.Error(t, err)
		assert.Nil(t, second.lastReq)

		releaseOnce()
		require.NoError(t, <-done)
		_, err = uc2.Execute(context.Background(), in2)
		require.NoError(t, err)
		require.NotNil(t, second.lastReq)
	})
	t.Run("provider_error_releases_slot", func(t *testing.T) {
		failing := &mmProvider{err: context.DeadlineExceeded}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, failing, newMMStore(), nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)

		ok := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
		ucOk, _ := mmSetup(t, "webchat", &mmMessageRepo{}, ok, newMMStore(), nil)
		_, err = ucOk.Execute(context.Background(), in)
		require.NoError(t, err)
		require.NotNil(t, ok.lastReq)
	})
}
