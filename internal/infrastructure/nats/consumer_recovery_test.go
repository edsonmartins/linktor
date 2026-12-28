package nats

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func TestConsumerStranded(t *testing.T) {
	require.True(t, consumerStranded(195740, 1921), "stream restarted from 1")
	require.True(t, consumerStranded(5, 0), "stream came back empty")
	require.False(t, consumerStranded(10, 10), "caught up")
	require.False(t, consumerStranded(3, 10), "has backlog")
	require.False(t, consumerStranded(0, 0), "both new")
}

// newRecoveryStream returns an isolated work-queue stream and its subject.
func newRecoveryStream(t *testing.T, ctx context.Context, client *Client) (jetstream.Stream, string) {
	t.Helper()

	name := uniqueTestID("recovery")
	stream, err := client.JetStream().CreateStream(ctx, jetstream.StreamConfig{
		Name:      name,
		Subjects:  []string{name + ".>"},
		Retention: jetstream.WorkQueuePolicy,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.JetStream().DeleteStream(cleanupCtx, name))
	})
	return stream, name + ".msg"
}

func recoveryConsumerConfig() jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{
		Name:          "worker",
		Durable:       "worker",
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	}
}

func fetchPayloads(t *testing.T, consumer jetstream.Consumer) []string {
	t.Helper()

	batch, err := consumer.Fetch(10, jetstream.FetchMaxWait(500*time.Millisecond))
	require.NoError(t, err)
	var got []string
	for msg := range batch.Messages() {
		got = append(got, string(msg.Data()))
		require.NoError(t, msg.Ack())
	}
	return got
}

// fakeStream answers only what EnsureConsumer uses. A stranded consumer cannot
// be set up through the API: it takes the stream losing its files on disk.
type fakeStream struct {
	jetstream.Stream
	lastSeq uint64
	// delivered is the existing consumer's position; nil means it does not exist.
	delivered *uint64
	deleted   []string
	created   []jetstream.ConsumerConfig
}

type fakeConsumer struct {
	jetstream.Consumer
	delivered uint64
}

func (c fakeConsumer) CachedInfo() *jetstream.ConsumerInfo {
	return &jetstream.ConsumerInfo{Delivered: jetstream.SequenceInfo{Stream: c.delivered}}
}

func (s *fakeStream) Consumer(context.Context, string) (jetstream.Consumer, error) {
	if s.delivered == nil {
		return nil, jetstream.ErrConsumerNotFound
	}
	return fakeConsumer{delivered: *s.delivered}, nil
}

func (s *fakeStream) Info(context.Context, ...jetstream.StreamInfoOpt) (*jetstream.StreamInfo, error) {
	return &jetstream.StreamInfo{State: jetstream.StreamState{LastSeq: s.lastSeq}}, nil
}

func (s *fakeStream) DeleteConsumer(_ context.Context, name string) error {
	s.deleted = append(s.deleted, name)
	return nil
}

func (s *fakeStream) CreateOrUpdateConsumer(_ context.Context, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	s.created = append(s.created, cfg)
	return fakeConsumer{}, nil
}

func TestEnsureConsumer_DeletesOnlyStranded(t *testing.T) {
	seq := func(n uint64) *uint64 { return &n }
	tests := map[string]struct {
		delivered *uint64
		deleted   []string
	}{
		"stranded":  {delivered: seq(195740), deleted: []string{"worker"}},
		"caught up": {delivered: seq(1921)},
		"backlog":   {delivered: seq(10)},
		"new":       {delivered: nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			stream := &fakeStream{lastSeq: 1921, delivered: tt.delivered}

			_, err := EnsureConsumer(context.Background(), stream, recoveryConsumerConfig())

			require.NoError(t, err)
			require.Equal(t, tt.deleted, stream.deleted)
			require.Equal(t, []jetstream.ConsumerConfig{recoveryConsumerConfig()}, stream.created)
		})
	}
}

func TestEnsureConsumer_KeepsHealthyPosition(t *testing.T) {
	client, _ := newTestNATSClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	stream, subject := newRecoveryStream(t, ctx, client)

	first, err := EnsureConsumer(ctx, stream, recoveryConsumerConfig())
	require.NoError(t, err)
	_, err = client.JetStream().Publish(ctx, subject, []byte("one"))
	require.NoError(t, err)
	require.Equal(t, []string{"one"}, fetchPayloads(t, first))
	created := first.CachedInfo().Created

	// Caught up, then with backlog: neither may lose its position.
	again, err := EnsureConsumer(ctx, stream, recoveryConsumerConfig())
	require.NoError(t, err)
	require.Equal(t, created, again.CachedInfo().Created)
	_, err = client.JetStream().Publish(ctx, subject, []byte("two"))
	require.NoError(t, err)
	again, err = EnsureConsumer(ctx, stream, recoveryConsumerConfig())
	require.NoError(t, err)
	require.Equal(t, created, again.CachedInfo().Created)
	require.Equal(t, []string{"two"}, fetchPayloads(t, again))
}
