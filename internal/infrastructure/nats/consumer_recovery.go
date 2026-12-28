package nats

import (
	"context"
	"errors"
	"fmt"

	"github.com/msgfy/linktor/pkg/logger"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"
)

// consumerStranded reports whether a consumer's position is past the end of
// its stream. It happens when the stream loses its state in an unclean shutdown
// and restarts numbering from 1 while the durable consumer keeps its old
// position: the server then reports zero pending and delivers nothing until the
// stream catches up with the old sequence, which may take months.
func consumerStranded(delivered, streamLastSeq uint64) bool {
	return delivered > streamLastSeq
}

// EnsureConsumer creates or updates a durable consumer, first deleting an
// existing one that is stranded past the end of the stream so that it is
// recreated from cfg and delivers what the stream holds.
//
// On an interest-based stream, deleting the last consumer also discards the
// messages it had not received; a stranded consumer would never deliver them.
func EnsureConsumer(ctx context.Context, stream jetstream.Stream, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	if err := dropStrandedConsumer(ctx, stream, cfg.Durable); err != nil {
		return nil, err
	}
	return stream.CreateOrUpdateConsumer(ctx, cfg)
}

func dropStrandedConsumer(ctx context.Context, stream jetstream.Stream, name string) error {
	existing, err := stream.Consumer(ctx, name)
	if errors.Is(err, jetstream.ErrConsumerNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to look up consumer %s: %w", name, err)
	}

	// Consumer first, stream second: the stream only grows, so a healthy
	// consumer can never look ahead of it.
	delivered := existing.CachedInfo().Delivered.Stream
	info, err := stream.Info(ctx)
	if err != nil {
		return fmt.Errorf("failed to get stream info for consumer %s: %w", name, err)
	}
	if !consumerStranded(delivered, info.State.LastSeq) {
		return nil
	}

	logger.Warn("NATS consumer is ahead of its stream, recreating it",
		zap.String("stream", info.Config.Name),
		zap.String("consumer", name),
		zap.Uint64("consumer_seq", delivered),
		zap.Uint64("stream_last_seq", info.State.LastSeq),
		zap.Uint64("stream_messages", info.State.Msgs),
	)
	// Another instance may have removed it at the same time.
	if err := stream.DeleteConsumer(ctx, name); err != nil && !errors.Is(err, jetstream.ErrConsumerNotFound) {
		return fmt.Errorf("failed to delete stranded consumer %s: %w", name, err)
	}
	return nil
}
