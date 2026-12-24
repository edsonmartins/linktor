package main

import (
	"context"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

type retryStatusRepo struct {
	statusMessageRepository
	message  entity.Message
	writeErr error
	findErr  error
	blocked  string
	writes   int
}

func (r *retryStatusRepo) FindByID(context.Context, string) (*entity.Message, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	copy := r.message
	return &copy, nil
}

func (r *retryStatusRepo) Update(_ context.Context, m *entity.Message) error {
	r.message = *m
	return nil
}

func (r *retryStatusRepo) UpdateStatus(_ context.Context, _ string, status entity.MessageStatus, detail string) error {
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.message.Status = status
	r.message.ErrorMessage = detail
	return nil
}

func (r *retryStatusRepo) MarkFailedWithBlockedReason(ctx context.Context, id, detail, blocked string) error {
	if err := r.UpdateStatus(ctx, id, entity.MessageStatusFailed, detail); err != nil {
		return err
	}
	r.blocked = blocked
	return nil
}

func TestHandleMessageStatusUpdateRetriesDatabaseFailure(t *testing.T) {
	for _, tc := range []struct{ name, blocked string }{
		{"plain failure", ""}, {"guard block", "sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unavailable := errors.New("database unavailable")
			repo := &retryStatusRepo{message: entity.Message{Status: entity.MessageStatusPending}, findErr: unavailable}
			var consume nats.StatusHandler = func(ctx context.Context, status *nats.StatusUpdate) error {
				return handleMessageStatusUpdate(ctx, repo, nil, nil, nil, status)
			}
			event := &nats.StatusUpdate{
				MessageID: "message", Status: "failed", ExternalID: "original",
				ErrorMessage: "anexo rejeitado", BlockedReason: tc.blocked,
			}
			require.ErrorIs(t, consume(t.Context(), event), unavailable)
			require.Zero(t, repo.writes)

			repo.findErr, repo.writeErr = nil, unavailable
			require.ErrorIs(t, consume(t.Context(), event), unavailable)
			require.Equal(t, entity.MessageStatusPending, repo.message.Status)
			require.Equal(t, "original", repo.message.ExternalID)
			require.Equal(t, 1, repo.writes)

			repo.writeErr = nil
			require.NoError(t, consume(t.Context(), event))
			require.Equal(t, 2, repo.writes)
			require.Equal(t, entity.MessageStatusFailed, repo.message.Status)
			require.Equal(t, "original", repo.message.ExternalID)
			require.Equal(t, "anexo rejeitado", repo.message.ErrorMessage)
			require.Equal(t, tc.blocked, repo.blocked)
		})
	}
}

func TestHandleMessageStatusUpdateIgnoresNotFound(t *testing.T) {
	repo := &retryStatusRepo{writeErr: apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")}
	event := &nats.StatusUpdate{MessageID: "deleted", Status: "failed"}
	require.NoError(t, handleMessageStatusUpdate(t.Context(), repo, nil, nil, nil, event))
	require.Equal(t, 1, repo.writes)
}
