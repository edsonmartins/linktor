package nats

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestSubscribeBotAnalysisAndEscalationRemainSerial is the V5 regression guard:
// analysis and escalation keep the original serial loop — the second message
// does not start while the first is blocked inside the handler — and both
// deliveries are acked in arrival order.
func TestSubscribeBotAnalysisAndEscalationRemainSerial(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	t.Run("analysis", func(t *testing.T) {
		tenant := uniqueTestID("serial-analysis")
		subject := SubjectBotAnalyze(tenant)
		name := ConsumerAIAnalyzer

		// Both messages are pending before the subscription starts. The second
		// uses a different conversation on purpose: a per-conversation
		// concurrent path would not queue it behind the first, failing the
		// guard below.
		seq1 := publishTestMessage(t, ctx, client, subject, BotAnalysisRequest{MessageID: "a1", TenantID: tenant, ConversationID: "conv-1", Content: "one"})
		seq2 := publishTestMessage(t, ctx, client, subject, BotAnalysisRequest{MessageID: "a2", TenantID: tenant, ConversationID: "conv-2", Content: "two"})
		require.Less(t, seq1, seq2)

		consumeCtx, cancelConsume := context.WithCancel(ctx)

		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

		var calls atomic.Int64
		started := make(chan string, 2)
		handler := func(_ context.Context, req *BotAnalysisRequest) error {
			started <- req.MessageID
			if calls.Add(1) == 1 {
				select {
				case <-release:
					return nil
				case <-consumeCtx.Done():
					return consumeCtx.Err()
				}
			}
			return nil
		}

		require.NoError(t, ai.SubscribeBotAnalysis(consumeCtx, handler))
		// Registered before the assertions: cancel the subscription, release a
		// possibly blocked handler and delete the consumer with a fresh context.
		t.Cleanup(func() {
			cancelConsume()
			releaseAll()
			cleanupTestConsumer(t, client, name, subject)
		})

		var first string
		select {
		case first = <-started:
		case <-consumeCtx.Done():
			t.Fatal("a primeira mensagem não iniciou dentro da janela")
		}
		require.Equal(t, "a1", first, "a segunda mensagem iniciou antes da primeira")

		// Exclusion window: the serial loop must not call the handler for the
		// second message while the first is blocked.
		select {
		case id := <-started:
			t.Fatalf("%s iniciou enquanto a primeira mensagem estava bloqueada", id)
		case <-time.After(300 * time.Millisecond):
		}

		releaseAll()

		select {
		case second := <-started:
			require.Equal(t, "a2", second, "ordem não preservada após o release")
		case <-consumeCtx.Done():
			t.Fatal("a segunda mensagem não iniciou após o release")
		}

		awaitSerialAcks(t, ctx, client, name)
	})

	t.Run("escalation", func(t *testing.T) {
		tenant := uniqueTestID("serial-escalation")
		subject := SubjectBotEscalate(tenant)
		name := ConsumerAIEscalation

		// Both messages are pending before the subscription starts. The second
		// uses a different conversation on purpose: a per-conversation
		// concurrent path would not queue it behind the first, failing the
		// guard below.
		seq1 := publishTestMessage(t, ctx, client, subject, BotEscalationRequest{ConversationID: "conv-1", TenantID: tenant, Reason: "one"})
		seq2 := publishTestMessage(t, ctx, client, subject, BotEscalationRequest{ConversationID: "conv-2", TenantID: tenant, Reason: "two"})
		require.Less(t, seq1, seq2)

		consumeCtx, cancelConsume := context.WithCancel(ctx)

		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

		var calls atomic.Int64
		started := make(chan string, 2)
		handler := func(_ context.Context, req *BotEscalationRequest) error {
			started <- req.Reason
			if calls.Add(1) == 1 {
				select {
				case <-release:
					return nil
				case <-consumeCtx.Done():
					return consumeCtx.Err()
				}
			}
			return nil
		}

		require.NoError(t, ai.SubscribeBotEscalation(consumeCtx, handler))
		// Registered before the assertions: cancel the subscription, release a
		// possibly blocked handler and delete the consumer with a fresh context.
		t.Cleanup(func() {
			cancelConsume()
			releaseAll()
			cleanupTestConsumer(t, client, name, subject)
		})

		var first string
		select {
		case first = <-started:
		case <-consumeCtx.Done():
			t.Fatal("a primeira mensagem não iniciou dentro da janela")
		}
		require.Equal(t, "one", first, "a segunda mensagem iniciou antes da primeira")

		// Exclusion window: the serial loop must not call the handler for the
		// second message while the first is blocked.
		select {
		case id := <-started:
			t.Fatalf("%s iniciou enquanto a primeira mensagem estava bloqueada", id)
		case <-time.After(300 * time.Millisecond):
		}

		releaseAll()

		select {
		case second := <-started:
			require.Equal(t, "two", second, "ordem não preservada após o release")
		case <-consumeCtx.Done():
			t.Fatal("a segunda mensagem não iniciou após o release")
		}

		awaitSerialAcks(t, ctx, client, name)
	})
}

// awaitSerialAcks waits until the consumer acked both messages: AckFloor.Consumer
// at 2 (the consumer-local delivery sequence of the second message; each
// subtest's consumer sees exactly these two) and nothing pending.
func awaitSerialAcks(t *testing.T, ctx context.Context, client *Client, name string) {
	t.Helper()

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	consumer, err := stream.Consumer(ctx, name)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info.AckFloor.Consumer == 2 && info.NumAckPending == 0
	}, 5*time.Second, 50*time.Millisecond, "consumer %s não confirmou as duas mensagens", name)
}
