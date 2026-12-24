package nats

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// TestBotResponseFIFOPendingDeliveries proves finding 3: two deliveries of the
// same tenant+conversation, already pending in the broker before the first slot
// acquisition, are admitted in arrival order.
func TestBotResponseFIFOPendingDeliveries(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	const workers = 2

	t.Run("before_reserve", func(t *testing.T) {
		tenant := uniqueTestID("fifo")
		subject := SubjectBotResponse(tenant)
		name := uniqueTestConsumer("fifo")

		// Short window on purpose: with AckWait 10s nothing is redelivered in it.
		consumeCtx, cancelConsume := context.WithTimeout(ctx, 3*time.Second)

		paused := make(chan struct{}, 1)
		resume := make(chan struct{})
		unblock := make(chan struct{})
		metaErr := make(chan error, 1)

		gate := make(chan struct{}, 1)
		slots := &botResponseSlots{}
		seen := make(chan string, workers)
		handler := func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
			seen <- req.MessageID
			return deliveryCtx.Err()
		}

		got := make([]string, 0, workers)
		var wg sync.WaitGroup
		defer func() {
			cancelConsume()
			close(unblock)
			wg.Wait()
		}()

		cfg := ConsumerConfig{
			Stream:        StreamAI,
			Name:          name,
			FilterSubject: subject,
			MaxDeliver:    3,
			AckWait:       10 * time.Second,
			MaxAckPending: workers,
		}

		consumer, err := ai.createConsumer(consumeCtx, cfg)
		require.NoError(t, err)
		// cleanupTestConsumer deletes and purges right away, so it must run in
		// cleanup: after the defer that stops the workers.
		t.Cleanup(func() { cleanupTestConsumer(t, client, name, subject) })

		// Both deliveries are pending before any subscription, so neither can
		// reserve a slot before the other one is fetched.
		seq1 := publishTestMessage(t, ctx, client, subject, BotResponseRequest{MessageID: "m1", TenantID: tenant, ConversationID: "conv-1"})
		seq2 := publishTestMessage(t, ctx, client, subject, BotResponseRequest{MessageID: "m2", TenantID: tenant, ConversationID: "conv-1"})
		require.Less(t, seq1, seq2)

		wg.Add(1)
		go func() {
			defer wg.Done()
			ai.responseWorker(consumeCtx, cfg, &fifoPausingConsumer{
				Consumer: consumer,
				seq:      seq1,
				paused:   paused,
				resume:   resume,
				unblock:  unblock,
				metaErr:  metaErr,
			}, gate, slots, handler)
		}()

		select {
		case <-paused:
		case <-consumeCtx.Done():
			t.Fatal("m1 não foi entregue dentro da janela")
		}

		// Only this worker is paused, so a held gate holds exactly one token.
		held := len(gate) == 1

		wg.Add(1)
		go func() {
			defer wg.Done()
			ai.responseWorker(consumeCtx, cfg, consumer, gate, slots, handler)
		}()

		if !held {
			// Mutant: the second worker pulled m2 while m1 was still undecoded.
			// Keep m1 paused to record the order the mutant produced.
			select {
			case first := <-seen:
				got = append(got, first)
			case <-consumeCtx.Done():
			}
		}

		close(resume)

		for len(got) < workers {
			select {
			case id := <-seen:
				got = append(got, id)
			case <-consumeCtx.Done():
				t.Fatalf("ordem observada %v, esperada [m1 m2]", got)
			}
		}
		require.Equal(t, []string{"m1", "m2"}, got)
		require.True(t, held, "o gate não segurou m1 durante o fetch")

		select {
		case err := <-metaErr:
			t.Fatalf("metadata da entrega falhou: %v", err)
		default:
		}
	})

	t.Run("serial_blocked_first", func(t *testing.T) {
		tenant := uniqueTestID("fifo-serial")
		subject := SubjectBotResponse(tenant)
		name := uniqueTestConsumer("fifo-serial")

		consumeCtx, cancelConsume := context.WithCancel(ctx)
		defer cancelConsume()

		cfg := ConsumerConfig{
			Stream:        StreamAI,
			Name:          name,
			FilterSubject: subject,
			MaxDeliver:    3,
			AckWait:       10 * time.Second,
			MaxAckPending: workers,
		}

		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

		m1Started := make(chan struct{})
		var startedOnce sync.Once
		others := make(chan string, 2)
		handler := func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
			if req.MessageID != "m1" {
				others <- req.MessageID
				return deliveryCtx.Err()
			}
			startedOnce.Do(func() { close(m1Started) })
			select {
			case <-release:
				return nil
			case <-deliveryCtx.Done():
				return deliveryCtx.Err()
			}
		}

		seq1 := publishTestMessage(t, ctx, client, subject, BotResponseRequest{MessageID: "m1", TenantID: tenant, ConversationID: "conv-1"})
		seq2 := publishTestMessage(t, ctx, client, subject, BotResponseRequest{MessageID: "m2", TenantID: tenant, ConversationID: "conv-1"})
		require.Less(t, seq1, seq2)

		require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))
		// cleanupTestConsumer deletes and purges right away, so register it in
		// cleanup after the subscription; the defer above cancels first.
		t.Cleanup(func() {
			cancelConsume()
			releaseAll()
			cleanupTestConsumer(t, client, name, subject)
		})

		select {
		case <-m1Started:
		case <-consumeCtx.Done():
			t.Fatal("m1 não iniciou dentro da janela")
		}

		// Exclusion window only: order is proved by the arrival sequence below.
		select {
		case id := <-others:
			t.Fatalf("%s iniciou enquanto m1 estava bloqueado", id)
		case <-time.After(100 * time.Millisecond):
		}

		releaseAll()

		observed := []string{"m1"}
		select {
		case id := <-others:
			observed = append(observed, id)
		case <-consumeCtx.Done():
			t.Fatalf("ordem observada %v, esperada [m1 m2]", observed)
		}
		require.Equal(t, []string{"m1", "m2"}, observed)
	})
}

// TestBotResponseDifferentConversationsDoNotBlock proves the admission key is
// tenant AND conversation: a different tenant or a different conversation never
// waits for another key, even with the same conversation id.
func TestBotResponseDifferentConversationsDoNotBlock(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tenantA := uniqueTestID("tenant-a")
	tenantB := uniqueTestID("tenant-b")
	subjectA := SubjectBotResponse(tenantA)
	subjectB := SubjectBotResponse(tenantB)
	name := uniqueTestConsumer("keys")

	consumeCtx, cancelConsume := context.WithCancel(ctx)
	defer cancelConsume()

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

	m1Started := make(chan struct{})
	m1Exited := make(chan struct{})
	var startedOnce, exitedOnce sync.Once
	others := make(chan string, 2)
	handler := func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
		if req.MessageID != "m1" {
			others <- req.MessageID
			return deliveryCtx.Err()
		}
		startedOnce.Do(func() { close(m1Started) })
		defer exitedOnce.Do(func() { close(m1Exited) })
		select {
		case <-release:
			return nil
		case <-deliveryCtx.Done():
			return deliveryCtx.Err()
		}
	}

	// All three are pending before the subscription: m1 and m2 share the
	// conversation id but not the tenant, m3 shares the tenant but not the
	// conversation.
	publishTestMessage(t, ctx, client, subjectA, BotResponseRequest{MessageID: "m1", TenantID: tenantA, ConversationID: "same-conv"})
	publishTestMessage(t, ctx, client, subjectB, BotResponseRequest{MessageID: "m2", TenantID: tenantB, ConversationID: "same-conv"})
	publishTestMessage(t, ctx, client, subjectA, BotResponseRequest{MessageID: "m3", TenantID: tenantA, ConversationID: "other-conv"})

	// One window for both keys: m2 and m3 must enter before m1 exits.
	window, cancelWindow := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelWindow()

	require.NoError(t, ai.subscribeResponses(consumeCtx, ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: SubjectBotResponseAll,
		MaxDeliver:    3,
		AckWait:       6 * time.Second,
		MaxAckPending: 5,
	}, handler))

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	consumer, err := stream.Consumer(ctx, name)
	require.NoError(t, err)

	t.Cleanup(func() {
		releaseAll()

		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		require.NoError(t, stream.DeleteConsumer(cleanupCtx, name))
		require.NoError(t, stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subjectA)))
		require.NoError(t, stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subjectB)))
	})

	select {
	case <-m1Started:
	case <-window.Done():
		t.Fatal("m1 não iniciou dentro da janela")
	}

	observed := make([]string, 0, 2)
	seen := make(map[string]bool, 2)
	for len(seen) < 2 {
		select {
		case id := <-others:
			observed = append(observed, id)
			seen[id] = true
		case <-window.Done():
			t.Fatalf("observados %v, esperados m2 e m3 antes da saída de m1", observed)
		case <-m1Exited:
			t.Fatal("m1 saiu antes de m2/m3 entrarem")
		}

		// The select may pick the ID with another case already ready: recheck
		// both without blocking.
		select {
		case <-m1Exited:
			t.Fatal("m1 saiu antes de m2/m3 entrarem")
		default:
		}
		select {
		case <-window.Done():
			t.Fatal("a janela venceu antes de m2/m3 entrarem")
		default:
		}
	}
	require.ElementsMatch(t, []string{"m2", "m3"}, observed)

	releaseAll()

	select {
	case <-m1Exited:
	case <-ctx.Done():
		t.Fatal("m1 não saiu após o release")
	}

	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info.AckFloor.Consumer == 3 && info.NumAckPending == 0
	}, 2*time.Second, 50*time.Millisecond)
}

// fifoPausingConsumer holds one specific delivery inside the fetched batch,
// before the worker decodes it: the message is already delivered but not yet
// reserved, which is the state finding 3 must survive.
type fifoPausingConsumer struct {
	jetstream.Consumer

	seq     uint64
	paused  chan struct{}
	resume  chan struct{}
	unblock chan struct{}
	metaErr chan error
}

func (c *fifoPausingConsumer) Fetch(batch int, opts ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
	batchMsgs, err := c.Consumer.Fetch(batch, opts...)
	if err != nil {
		return nil, err
	}

	return &fifoPausingBatch{MessageBatch: batchMsgs, consumer: c}, nil
}

type fifoPausingBatch struct {
	jetstream.MessageBatch

	consumer *fifoPausingConsumer
}

func (b *fifoPausingBatch) Messages() <-chan jetstream.Msg {
	msgs := make(chan jetstream.Msg, 1)

	go func() {
		defer close(msgs)
		for msg := range b.MessageBatch.Messages() {
			meta, err := msg.Metadata()
			if err != nil {
				select {
				case b.consumer.metaErr <- err:
				default:
				}
				msgs <- msg
				continue
			}
			if meta.Sequence.Stream == b.consumer.seq {
				msg = &fifoPausingMsg{Msg: msg, consumer: b.consumer}
			}
			msgs <- msg
		}
	}()

	return msgs
}

type fifoPausingMsg struct {
	jetstream.Msg

	consumer *fifoPausingConsumer
	once     sync.Once
}

// Data signals the pause once and holds the bytes until the test resumes, so
// the message stays delivered and undecoded.
func (m *fifoPausingMsg) Data() []byte {
	m.once.Do(func() {
		select {
		case m.consumer.paused <- struct{}{}:
		default:
		}
	})

	select {
	case <-m.consumer.resume:
	case <-m.consumer.unblock:
	}

	return m.Msg.Data()
}
