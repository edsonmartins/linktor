package nats

import (
	"bytes"
	"context"
	"log"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// Capture the responder's TCP connection without disconnecting the observer.
type shutdownDialer struct {
	net.Dialer
	first net.Conn
}

func (d *shutdownDialer) Dial(network, address string) (net.Conn, error) {
	conn, err := d.Dialer.Dial(network, address)
	if d.first == nil {
		d.first = conn
	}
	return conn, err
}

func TestBotResponseStopDuringReconnect(t *testing.T) {
	for _, recoverConnection := range []bool{true, false} {
		name := "timeout"
		if recoverConnection {
			name = "confirmed"
		}
		t.Run(name, func(t *testing.T) {
			observer, _ := newTestNATSClient(t)
			dialer := &shutdownDialer{}
			resume := make(chan struct{})
			reconnect := sync.OnceFunc(func() { close(resume) })
			defer reconnect()
			nc, err := nats.Connect(observer.Conn().ConnectedUrl(), nats.SetCustomDialer(dialer),
				nats.CustomReconnectDelay(func(int) time.Duration {
					<-resume
					return 0
				}))
			require.NoError(t, err)
			t.Cleanup(nc.Close)
			js, err := jetstream.New(nc)
			require.NoError(t, err)
			ai := NewAIConsumer(&Client{conn: nc, js: js})
			tenant := uniqueTestID("reconnect")
			cfg := ConsumerConfig{
				Stream: StreamAI, Name: uniqueTestConsumer("reconnect"),
				FilterSubject: SubjectBotResponse(tenant), MaxDeliver: 3,
				AckWait: 10 * time.Second, MaxAckPending: 1,
			}
			if recoverConnection {
				cfg.AckWait = 2 * time.Second
			}
			ctx := t.Context()
			started := make(chan struct{}, 1)
			require.NoError(t, ai.subscribeResponses(ctx, cfg, func(delivery context.Context, _ jetstream.Msg, _ *BotResponseRequest) error {
				started <- struct{}{}
				<-delivery.Done()
				return nil
			}))
			t.Cleanup(func() { cleanupTestConsumer(t, observer, cfg.Name, cfg.FilterSubject) })
			t.Cleanup(ai.Stop)
			publishTestMessage(t, ctx, observer, cfg.FilterSubject, BotResponseRequest{TenantID: tenant, ConversationID: "c1"})
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("delivery did not start")
			}
			require.NoError(t, dialer.first.Close())
			require.Eventually(t, nc.IsReconnecting, time.Second, time.Millisecond)
			before := nc.Stats().OutMsgs
			var logs bytes.Buffer
			original := log.Writer()
			defer log.SetOutput(original)
			log.SetOutput(&logs)
			stopped := make(chan struct{})
			start := time.Now()
			go func() {
				ai.Stop()
				close(stopped)
			}()
			// Stop alone must cancel the handler and queue its success ACK.
			require.Eventually(t, func() bool { return nc.Stats().OutMsgs > before }, time.Second, time.Millisecond)
			select {
			case <-stopped:
				t.Fatal("Stop returned while ACK was still buffered")
			case <-time.After(100 * time.Millisecond):
			}
			if recoverConnection {
				reconnect()
			}
			select {
			case <-stopped:
			case <-time.After(responseStopWait + time.Second):
				t.Fatal("shutdown exceeded its budget")
			}
			elapsed := time.Since(start)
			log.SetOutput(original)
			nc.Close()
			if !recoverConnection {
				require.GreaterOrEqual(t, elapsed, 2*time.Second, "allow at least one reconnect interval")
				require.Contains(t, logs.String(), cfg.Name)
				require.Contains(t, logs.String(), "ACK not confirmed")
				require.Contains(t, logs.String(), context.DeadlineExceeded.Error())
				return
			}
			require.Less(t, elapsed, cfg.AckWait)
			require.NotContains(t, logs.String(), "ACK")
			consumer, err := observer.JetStream().Consumer(ctx, StreamAI, cfg.Name)
			require.NoError(t, err)
			info, err := consumer.Info(ctx)
			require.NoError(t, err)
			require.Equal(t, uint64(1), info.AckFloor.Consumer)
			require.Zero(t, info.NumAckPending)
			_, err = consumer.Next(jetstream.FetchMaxWait(cfg.AckWait + 250*time.Millisecond))
			require.ErrorIs(t, err, nats.ErrTimeout)
		})
	}
}

// TestBotResponseStopWaitsForSuccessAckBeforeClose reproduces the server
// shutdown order (cancel, Stop, close NATS): a delivery that succeeds during
// shutdown must be ACKed before the connection closes, or the broker
// redelivers it (duplicate response).
func TestBotResponseStopWaitsForSuccessAckBeforeClose(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	tenant := uniqueTestID("stopack")
	subject := SubjectBotResponse(tenant)
	name := uniqueTestConsumer("stopack")
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: subject,
		MaxDeliver:    3,
		AckWait:       time.Second,
		MaxAckPending: 2,
	}

	consumeCtx, cancelConsume := context.WithCancel(ctx)
	t.Cleanup(cancelConsume)
	t.Cleanup(ai.Stop)

	started := make(chan struct{}, 1)
	const successDelay = 500 * time.Millisecond
	handler := func(deliveryCtx context.Context, _ jetstream.Msg, _ *BotResponseRequest) error {
		started <- struct{}{}
		<-deliveryCtx.Done()
		// Outbound already confirmed before shutdown: the handler finishes
		// shortly after cancellation and returns success (ACK, no redelivery).
		time.Sleep(successDelay)
		return nil
	}

	require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))

	publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID: "s1", TenantID: tenant, ConversationID: "conv-1",
	})
	select {
	case <-started:
	case <-ctx.Done():
		require.FailNow(t, "entrega não iniciou")
	}

	// Ordem do desligamento do servidor: cancel do contexto, Stop() e só
	// então o fechamento da conexão NATS.
	cancelConsume()
	ai.Stop()
	client.Close()

	observer, err := NewClient(&config.NATSConfig{
		URL:            os.Getenv("AI_MULTIMODAL_TEST_NATS_URL"),
		StreamReplicas: 1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupTestConsumer(t, observer, name, subject)
		observer.Close()
	})

	consumer, err := observer.JetStream().Consumer(ctx, StreamAI, name)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil &&
			info.AckFloor.Consumer == 1 &&
			info.NumAckPending == 0 &&
			info.Delivered.Consumer == 1
	}, 700*time.Millisecond, 10*time.Millisecond,
		"ACK de sucesso deveria ter sido confirmado antes do fechamento da conexão")

	// Sem redelivery/duplicação: passado o AckWait, nada volta ao consumidor.
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(1500*time.Millisecond))
	require.NoError(t, err)
	select {
	case msg, ok := <-batch.Messages():
		if ok {
			meta, metaErr := msg.Metadata()
			require.NoError(t, metaErr)
			require.Failf(t, "mensagem redeliverada após Stop",
				"seq=%d numDelivered=%d", meta.Sequence.Stream, meta.NumDelivered)
		}
	case <-ctx.Done():
		require.FailNow(t, "falha aguardando confirmação de ausência de redelivery")
	}
	info, err := consumer.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, info.NumRedelivered)
	require.Equal(t, uint64(1), info.Delivered.Consumer)
}

// TestBotResponseStopWaitIsBounded prova que um handler que ignora o
// cancelamento não pendura Stop(): a espera termina no limite documentado.
func TestBotResponseStopWaitIsBounded(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tenant := uniqueTestID("stopbound")
	subject := SubjectBotResponse(tenant)
	name := uniqueTestConsumer("stopbound")
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: subject,
		MaxDeliver:    3,
		AckWait:       2 * time.Second,
		MaxAckPending: 1,
	}

	started := make(chan struct{}, 1)
	unblock := make(chan struct{})
	handler := func(_ context.Context, _ jetstream.Msg, _ *BotResponseRequest) error {
		started <- struct{}{}
		<-unblock
		return nil
	}

	require.NoError(t, ai.subscribeResponses(ctx, cfg, handler))
	t.Cleanup(func() { cleanupTestConsumer(t, client, name, subject) })
	t.Cleanup(ai.Stop)
	t.Cleanup(func() { close(unblock) })

	publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID: "b1", TenantID: tenant, ConversationID: "conv-1",
	})
	select {
	case <-started:
	case <-ctx.Done():
		require.FailNow(t, "entrega não iniciou")
	}

	start := time.Now()
	ai.Stop()
	elapsed := time.Since(start)
	require.GreaterOrEqual(t, elapsed, responseStopWait,
		"Stop deveria aguardar os workers em voo até o limite")
	require.LessOrEqual(t, elapsed, responseStopWait+2*time.Second,
		"Stop deveria retornar no limite, sem pendurar o shutdown")
}
