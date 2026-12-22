package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupUncertainAudit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lookupErr error
		remove    bool
	}{
		{"committed", nil, false},
		{"no_references", nil, true},
		{"not_found", apperrors.NotFound("AI response"), false},
		{"nil_row", nil, false},
		{"lookup_failed", context.DeadlineExceeded, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMMStore()
			uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), cleanupOutputProvider(), store, nil)
			in := mmInput()
			in.Bot = mmBot(entity.AIProviderCustom)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var attempted *entity.AIResponse
			audit.create = func(resp *entity.AIResponse) error {
				attempted = resp
				cancel() // the client loses the INSERT acknowledgement
				return context.Canceled
			}
			var checkedID string
			audit.find = func(ctx context.Context, id string) (*entity.AIResponse, error) {
				require.NoError(t, ctx.Err())
				_, bounded := ctx.Deadline()
				require.True(t, bounded)
				checkedID = id
				if tc.lookupErr != nil || tc.name == "nil_row" {
					return nil, tc.lookupErr
				}
				if tc.remove {
					return &entity.AIResponse{ID: id, Prompt: map[string]interface{}{}}, nil
				}
				return attempted, nil
			}
			out, err := uc.Execute(ctx, in)
			require.NoError(t, err)
			require.NotNil(t, attempted)
			require.Contains(t, attempted.Prompt, "output_attachments")
			require.NotEmpty(t, attempted.ID)
			assert.Equal(t, attempted.ID, checkedID, "confirm the exact audit before deletion")
			if tc.remove {
				require.Empty(t, out.Attachments)
				require.Eventually(t, func() bool { return len(store.snap().objects) == 0 }, time.Second, 5*time.Millisecond)
			} else {
				require.Len(t, out.Attachments, 1)
				require.Len(t, store.snap().objects, 1)
			}
		})
	}
}

func cleanupOutputProvider() *mmProvider {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	return &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))},
	}}}
}

func TestGenerateAIResponse_OutputCleanupLateCommitAfterNotFound(t *testing.T) {
	store := newMMStore()
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), cleanupOutputProvider(), store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pending *entity.AIResponse
	audit.create = func(resp *entity.AIResponse) error {
		pending = resp
		cancel()
		return context.Canceled
	}
	var checkedID string
	audit.find = func(ctx context.Context, id string) (*entity.AIResponse, error) {
		require.NoError(t, ctx.Err())
		_, bounded := ctx.Deadline()
		require.True(t, bounded)
		checkedID = id
		return nil, apperrors.NotFound("AI response")
	}
	out, err := uc.Execute(ctx, in)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.NotEmpty(t, checkedID)
	require.Equal(t, pending.ID, checkedID)
	// The INSERT becomes visible only after the other session's empty SELECT.
	audit.last = pending
	require.Contains(t, audit.last.Prompt, "output_attachments")
	require.Len(t, out.Attachments, 1)
	assert.Len(t, store.snap().objects, 1)
	assert.Empty(t, store.snap().deleteAttempts)
}

// Caller cancellation after the first output upload succeeded but before the
// audit: the audit cannot persist the result, so the already stored object is
// not referenced and must be removed.
func TestGenerateAIResponse_OutputCleanupCancelAfterFirstUpload(t *testing.T) {
	t.Run("linked", func(t *testing.T) { checkCancelAfterUpload(t, mmLinkedRepo(), false) })
	t.Run("rejected", func(t *testing.T) { checkCancelAfterUpload(t, &mmMessageRepo{}, true) })
}

func checkCancelAfterUpload(t *testing.T, repo *mmMessageRepo, rejected bool) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	store.waitUploadAt = 2 // segundo upload bloqueia até o ctx da geração cancelar
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "first.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", repo, p, store, nil)
	if rejected {
		// A repository accepting a late INSERT must not mask an unreferenced upload.
		audit.create = func(resp *entity.AIResponse) error {
			audit.last = resp
			return nil
		}
	}
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := uc.Execute(ctx, in); done <- err }()

	require.Eventually(t, func() bool {
		return store.snap().uploads == 2
	}, 2*time.Second, 5*time.Millisecond, "first upload must complete before the second starts")
	s := store.snap()
	require.Len(t, s.objects, 1)
	var uploadedKey string
	for k := range s.objects {
		uploadedKey = k
	}

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Execute blocked after caller cancellation")
	}
	assert.Nil(t, audit.last, "canceled context must not persist the audit")
	require.Eventually(t, func() bool {
		s := store.snap()
		if len(s.objects) != 0 {
			return false
		}
		for _, key := range s.deleted {
			if key == uploadedKey {
				return true
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "uploaded object must be removed when the audit cannot reference it")
}
