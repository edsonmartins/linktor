package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// testIDSeq keeps IDs unique when two tests build one in the same nanosecond.
var testIDSeq uint64

// uniqueTestID builds an ID safe for both subjects and consumer names.
func uniqueTestID(kind string) string {
	return fmt.Sprintf("%s-%d-%d", kind, time.Now().UnixNano(), atomic.AddUint64(&testIDSeq, 1))
}

// uniqueTestConsumer builds a unique responder consumer name.
func uniqueTestConsumer(kind string) string {
	return ConsumerAIResponder + "-" + uniqueTestID(kind)
}

// newTestNATSClient connects to the disposable nats-server that the
// verification command starts and discards outside the test process.
func newTestNATSClient(t *testing.T) (*Client, *AIConsumer) {
	t.Helper()

	endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL")
	if endpoint == "" {
		t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")
	}

	client, err := NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)

	ai := NewAIConsumer(client)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, ai.EnsureStream(ctx))

	t.Cleanup(client.Close)

	return client, ai
}

// publishTestMessage publishes payload on subject and returns its sequence.
// It uses require, so call it from the test goroutine.
func publishTestMessage(t *testing.T, ctx context.Context, client *Client, subject string, payload any) uint64 {
	t.Helper()

	data, err := json.Marshal(payload)
	require.NoError(t, err)

	ack, err := client.JetStream().Publish(ctx, subject, data)
	require.NoError(t, err)

	return ack.Sequence
}

// newTestDLQConsumer returns an ephemeral consumer over the dead-letter
// subject of consumerName; cleanup deletes it and purges that subject.
func newTestDLQConsumer(t *testing.T, ctx context.Context, client *Client, consumerName string) jetstream.Consumer {
	t.Helper()

	stream, err := client.JetStream().Stream(ctx, StreamDLQ)
	require.NoError(t, err)

	consumer, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		FilterSubject: SubjectDLQ(consumerName),
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	require.NoError(t, err)

	info, err := consumer.Info(ctx)
	require.NoError(t, err)

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		require.NoError(t, stream.DeleteConsumer(cleanupCtx, info.Name))
		require.NoError(t, stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(SubjectDLQ(consumerName))))
	})

	return consumer
}

// cleanupTestConsumer removes the consumer created by a subscription and
// purges its subject; register it in cleanup right after that creation.
func cleanupTestConsumer(t *testing.T, client *Client, consumerName, subject string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	require.NoError(t, stream.DeleteConsumer(ctx, consumerName))
	require.NoError(t, stream.Purge(ctx, jetstream.WithPurgeSubject(subject)))
}
