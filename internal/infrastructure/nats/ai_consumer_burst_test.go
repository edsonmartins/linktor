package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// delivery is one burst invocation observed by the test.
type delivery struct {
	id   string
	meta *jetstream.MsgMetadata
	err  error
}

func TestAIConsumerBurst(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	const capacity, burst = 5, 7
	const ackWait = 2 * time.Second

	for _, tc := range []struct {
		name         string
		shutdownMode string
	}{
		{name: "ack", shutdownMode: ""},
		{name: "cancel_incomplete", shutdownMode: "incomplete"},
		{name: "cancel_success_acks", shutdownMode: "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shutdownMode := tc.shutdownMode
			tenant := uniqueTestID("burst")
			subject := SubjectBotResponse(tenant)
			name := uniqueTestConsumer("burst")
			cfg := ConsumerConfig{
				Stream:        StreamAI,
				Name:          name,
				FilterSubject: subject,
				MaxDeliver:    3,
				AckWait:       ackWait,
				MaxAckPending: capacity,
			}

			consumeCtx, cancelConsume := context.WithCancel(ctx)
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

			started := make(chan delivery, 3*burst)
			finished := make(chan struct{}, 3*burst)

			handler := func(deliveryCtx context.Context, msg jetstream.Msg, req *BotResponseRequest) error {
				meta, err := msg.Metadata()
				started <- delivery{id: req.MessageID, meta: meta, err: err}
				defer func() { finished <- struct{}{} }()
				select {
				case <-deliveryCtx.Done():
					if shutdownMode == "success" && errors.Is(deliveryCtx.Err(), context.Canceled) {
						return nil
					}
					return deliveryCtx.Err()
				case <-release:
					return nil
				}
			}

			// Registered before the assertions so a failure cannot leak the durable.
			t.Cleanup(func() {
				cancelConsume()
				releaseAll()
				cleanupTestConsumer(t, client, name, subject)
			})

			require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))

			stream, err := client.JetStream().Stream(ctx, StreamAI)
			require.NoError(t, err)
			consumer, err := stream.Consumer(ctx, name)
			require.NoError(t, err)

			// Prazo comum do subteste, menor que AckWait.
			budget, cancelBudget := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancelBudget()
			budgetDeadline, _ := budget.Deadline()

			want := make(map[string]bool, burst)
			for i := 0; i < burst; i++ {
				want[fmt.Sprintf("m-%d", i)] = true
			}

			waitStarted := func(n int) []delivery {
				got := make([]delivery, 0, n)
				for i := 0; i < n; i++ {
					select {
					case d := <-started:
						require.NoError(t, d.err)
						require.NotNil(t, d.meta)
						require.Equal(t, uint64(1), d.meta.NumDelivered)
						require.True(t, want[d.id], "id inesperado: %q", d.id)
						delete(want, d.id)
						got = append(got, d)
					case <-budget.Done():
						require.FailNowf(t, "prazo comum", "esperava %d entregas iniciadas", n)
					}
				}
				return got
			}

			noNewInvocation := func() {
				select {
				case d := <-started:
					require.Failf(t, "nova invocação fora da janela", "id %s", d.id)
				case <-time.After(ackWait + 100*time.Millisecond):
				}
			}

			last := uint64(0)
			for i := 0; i < burst; i++ {
				last = publishTestMessage(t, ctx, client, subject, BotResponseRequest{
					MessageID:      fmt.Sprintf("m-%d", i),
					TenantID:       tenant,
					ConversationID: fmt.Sprintf("conv-%d", i),
				})
			}

			delivered := waitStarted(capacity)
			info, err := consumer.Info(budget)
			require.NoError(t, err)
			require.Equal(t, capacity, info.NumAckPending)
			require.Equal(t, uint64(burst-capacity), info.NumPending)

			switch shutdownMode {
			case "":
				releaseAll()
				waitStarted(burst - capacity)

				require.Eventually(t, func() bool {
					info, err := consumer.Info(budget)
					return err == nil && info != nil &&
						info.AckFloor.Stream == last &&
						info.AckFloor.Consumer == uint64(burst) &&
						info.NumAckPending == 0 &&
						info.NumPending == 0
				}, time.Until(budgetDeadline), 10*time.Millisecond)

				noNewInvocation()

				info, err = consumer.Info(ctx)
				require.NoError(t, err)
				require.Zero(t, info.NumRedelivered)
				require.Equal(t, uint64(burst), info.Delivered.Consumer)
			case "incomplete":
				bySequence := make(map[uint64]string, capacity)
				for _, d := range delivered {
					bySequence[d.meta.Sequence.Stream] = d.id
				}
				require.Len(t, bySequence, capacity)

				tCancel := time.Now()
				cancelConsume()

				for i := 0; i < capacity; i++ {
					select {
					case <-finished:
					case <-budget.Done():
						require.FailNow(t, "handlers não concluíram no shutdown")
					}
				}

				noNewInvocation()

				info, err = consumer.Info(ctx)
				require.NoError(t, err)
				require.Zero(t, info.NumRedelivered)
				require.Zero(t, info.AckFloor.Consumer)
				require.Equal(t, uint64(capacity), info.Delivered.Consumer)
				require.Equal(t, uint64(burst-capacity), info.NumPending)

				// Sem ACK/Nak no shutdown, a redelivery real pode chegar no mesmo
				// durable dentro de AckWait + folga, antes do Nak de 5 s.
				limit := tCancel.Add(4 * time.Second)
				require.True(t, time.Until(limit) > 0)

				batch, err := consumer.Fetch(capacity, jetstream.FetchMaxWait(time.Until(limit)))
				require.NoError(t, err)

				redelivered := make([]jetstream.Msg, 0, capacity)
				timeout := time.NewTimer(time.Until(limit))
				defer timeout.Stop()
			reading:
				for {
					select {
					case msg, ok := <-batch.Messages():
						if !ok {
							break reading
						}
						redelivered = append(redelivered, msg)
					case <-timeout.C:
						require.Failf(t, "faltou redelivery", "obtidas %d de %d", len(redelivered), capacity)
					case d := <-started:
						require.Failf(t, "nova invocação no shutdown", "id %s", d.id)
					}
				}
				require.Len(t, redelivered, capacity)
				require.NoError(t, batch.Error())

				for _, msg := range redelivered {
					meta, metaErr := msg.Metadata()
					require.NoError(t, metaErr)
					require.NotNil(t, meta)
					require.Equal(t, uint64(2), meta.NumDelivered)

					var req BotResponseRequest
					require.NoError(t, json.Unmarshal(msg.Data(), &req))
					id, ok := bySequence[meta.Sequence.Stream]
					require.True(t, ok, "sequência %d não era uma das cinco entregues", meta.Sequence.Stream)
					require.Equal(t, id, req.MessageID)
					delete(bySequence, meta.Sequence.Stream)
				}
				require.Empty(t, bySequence)

				for _, msg := range redelivered {
					require.NoError(t, msg.Ack())
				}
			case "success":
				cancelConsume()

				for i := 0; i < capacity; i++ {
					select {
					case <-finished:
					case <-budget.Done():
						require.FailNow(t, "handlers não concluíram no shutdown")
					}
				}

				require.Eventually(t, func() bool {
					info, err := consumer.Info(budget)
					return err == nil && info != nil &&
						info.AckFloor.Consumer == uint64(capacity) &&
						info.NumAckPending == 0 &&
						info.NumPending == uint64(burst-capacity)
				}, time.Until(budgetDeadline), 10*time.Millisecond)

				noNewInvocation()

				info, err = consumer.Info(ctx)
				require.NoError(t, err)
				require.Zero(t, info.NumRedelivered)
				require.Equal(t, uint64(capacity), info.AckFloor.Consumer)
				require.Equal(t, uint64(capacity), info.Delivered.Consumer)
				require.Equal(t, uint64(burst-capacity), info.NumPending)
			}
		})
	}
}

func TestBotResponseErrorDeadLetters(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tenant := uniqueTestID("err")
	subject := SubjectBotResponse(tenant)
	name := uniqueTestConsumer("err")
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: subject,
		MaxDeliver:    1,
		AckWait:       2 * time.Second,
		MaxAckPending: 5,
	}

	dlq := newTestDLQConsumer(t, ctx, client, name)

	publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID:      "e1",
		TenantID:       tenant,
		ConversationID: "conv-1",
	})

	consumeCtx, cancelConsume := context.WithCancel(ctx)
	called := make(chan string, 1)
	handler := func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
		if deliveryCtx.Err() != nil {
			return deliveryCtx.Err()
		}
		called <- req.MessageID
		return errors.New("falha de negócio")
	}
	require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))

	t.Cleanup(func() {
		cancelConsume()
		cleanupTestConsumer(t, client, name, subject)
	})

	batch, err := dlq.Fetch(1, jetstream.FetchMaxWait(2*time.Second))
	require.NoError(t, err)

	var msg jetstream.Msg
	select {
	case msg = <-batch.Messages():
	case <-time.After(2 * time.Second):
	}
	require.NotNil(t, msg, "mensagem ausente na DLQ")

	var dead BotResponseRequest
	require.NoError(t, json.Unmarshal(msg.Data(), &dead))
	require.Equal(t, "e1", dead.MessageID)

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	consumer, err := stream.Consumer(ctx, name)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.AckFloor.Consumer == 1 && info.NumAckPending == 0
	}, 2*time.Second, 50*time.Millisecond)

	select {
	case got := <-called:
		require.Equal(t, "e1", got)
	default:
		require.Fail(t, "handler não foi invocado")
	}
	select {
	case extra := <-called:
		require.Failf(t, "nova invocação", "id %s", extra)
	default:
	}
}

// deadLetterSpyMsg records the ack/nak decisions taken on a message.
type deadLetterSpyMsg struct {
	jetstream.Msg
	data     []byte
	acks     int
	naks     int
	nakDelay time.Duration
}

func (m *deadLetterSpyMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{NumDelivered: 1}, nil
}

func (m *deadLetterSpyMsg) Data() []byte { return m.data }

func (m *deadLetterSpyMsg) Ack() error {
	m.acks++
	return nil
}

func (m *deadLetterSpyMsg) NakWithDelay(delay time.Duration) error {
	m.naks++
	m.nakDelay = delay
	return nil
}

// deadLetterPublishSpy records the dead-letter publish and lets the test decide
// its outcome from inside the call.
type deadLetterPublishSpy struct {
	jetstream.JetStream
	calls   int
	subject string
	payload []byte
	liveCtx bool
	result  func(ctx context.Context) (*jetstream.PubAck, error)
}

func (s *deadLetterPublishSpy) Publish(ctx context.Context, subject string, payload []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	s.calls++
	s.subject = subject
	s.payload = payload
	s.liveCtx = ctx.Err() == nil
	return s.result(ctx)
}

func TestBotResponseErrorDeadLettersShutdown(t *testing.T) {
	cfg := ConsumerConfig{Stream: StreamAI, Name: "err-shutdown", MaxDeliver: 1}

	payload, err := json.Marshal(BotResponseRequest{
		MessageID:      "d1",
		TenantID:       "tenant-1",
		ConversationID: "conv-1",
	})
	require.NoError(t, err)

	// run drives one completeResponse call with its own subscription context and
	// a publish whose outcome the scenario controls.
	run := func(publish func(ctx context.Context, cancel context.CancelFunc) (*jetstream.PubAck, error)) (*deadLetterPublishSpy, *deadLetterSpyMsg) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		spy := &deadLetterPublishSpy{result: func(ctx context.Context) (*jetstream.PubAck, error) {
			return publish(ctx, cancel)
		}}
		msg := &deadLetterSpyMsg{data: payload}

		NewAIConsumer(&Client{js: spy}).completeResponse(ctx, cfg, msg, errors.New("falha de negócio"))

		return spy, msg
	}

	// Shutdown during the publish: the publish error must not become a Nak.
	spy, msg := run(func(ctx context.Context, cancel context.CancelFunc) (*jetstream.PubAck, error) {
		cancel()
		require.Equal(t, context.Canceled, ctx.Err())
		return nil, ctx.Err()
	})
	require.Equal(t, 1, spy.calls)
	require.Equal(t, SubjectDLQ(cfg.Name), spy.subject)
	require.Equal(t, payload, spy.payload)
	require.True(t, spy.liveCtx)
	require.Zero(t, msg.acks)
	require.Zero(t, msg.naks)

	// Published despite the shutdown: acked, never nacked.
	spy, msg = run(func(ctx context.Context, cancel context.CancelFunc) (*jetstream.PubAck, error) {
		cancel()
		return &jetstream.PubAck{Stream: StreamAI, Sequence: 1}, nil
	})
	require.Equal(t, 1, spy.calls)
	require.Equal(t, payload, spy.payload)
	require.Equal(t, 1, msg.acks)
	require.Zero(t, msg.naks)

	// Subscription still alive and publish failed: Nak of 30 s.
	spy, msg = run(func(context.Context, context.CancelFunc) (*jetstream.PubAck, error) {
		return nil, errors.New("publish falhou")
	})
	require.Equal(t, 1, spy.calls)
	require.Zero(t, msg.acks)
	require.Equal(t, 1, msg.naks)
	require.Equal(t, 30*time.Second, msg.nakDelay)
}

// retryAttempt is one delivery of the retried message, reported by the handler.
type retryAttempt struct {
	id      string
	at      time.Time
	meta    *jetstream.MsgMetadata
	metaErr error
}

func TestBotResponseErrorRetries(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	tenant := uniqueTestID("retry")
	subject := SubjectBotResponse(tenant)
	name := uniqueTestConsumer("retry")
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: subject,
		MaxDeliver:    3,
		AckWait:       2 * time.Second,
		MaxAckPending: 1,
	}

	dlq := newTestDLQConsumer(t, ctx, client, name)

	publishedSeq := publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID:      "r1",
		TenantID:       tenant,
		ConversationID: "conv-1",
	})

	attempts := make(chan retryAttempt, 2)
	var calls int32
	handler := func(deliveryCtx context.Context, msg jetstream.Msg, req *BotResponseRequest) error {
		if deliveryCtx.Err() != nil {
			return deliveryCtx.Err()
		}
		meta, metaErr := msg.Metadata()
		attempts <- retryAttempt{id: req.MessageID, at: time.Now(), meta: meta, metaErr: metaErr}
		if atomic.AddInt32(&calls, 1) == 1 {
			return errors.New("falha de negócio")
		}
		return nil
	}

	consumeCtx, cancelConsume := context.WithCancel(ctx)
	require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))

	t.Cleanup(func() {
		cancelConsume()
		cleanupTestConsumer(t, client, name, subject)
	})

	var first, second retryAttempt
	select {
	case first = <-attempts:
	case <-ctx.Done():
		require.FailNow(t, "primeira tentativa não chegou")
	}
	require.NoError(t, first.metaErr)
	require.NotNil(t, first.meta)
	require.Equal(t, "r1", first.id)
	require.Equal(t, publishedSeq, first.meta.Sequence.Stream)
	require.Equal(t, uint64(1), first.meta.NumDelivered)

	select {
	case second = <-attempts:
	case <-ctx.Done():
		require.FailNow(t, "segunda tentativa não chegou")
	}
	require.NoError(t, second.metaErr)
	require.NotNil(t, second.meta)
	require.Equal(t, first.id, second.id)
	require.Equal(t, first.meta.Sequence.Stream, second.meta.Sequence.Stream)
	require.Equal(t, uint64(2), second.meta.NumDelivered)

	gap := second.at.Sub(first.at)
	require.True(t, gap >= 4800*time.Millisecond, "intervalo %v abaixo do Nak de 5 s", gap)
	require.True(t, gap <= 7*time.Second, "intervalo %v acima da tolerância do Nak de 5 s", gap)

	stream, err := client.JetStream().Stream(ctx, StreamAI)
	require.NoError(t, err)
	consumer, err := stream.Consumer(ctx, name)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil &&
			info.NumAckPending == 0 &&
			info.AckFloor.Consumer == 2 &&
			info.Delivered.Consumer == 2
	}, 3*time.Second, 50*time.Millisecond)

	dlqInfo, err := dlq.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, dlqInfo.NumPending)
	require.Zero(t, dlqInfo.Delivered.Consumer)

	select {
	case extra := <-attempts:
		require.Failf(t, "terceira chamada", "id %s", extra.id)
	default:
	}
}
