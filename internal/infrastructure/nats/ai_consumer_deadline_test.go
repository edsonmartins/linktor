package nats

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// TestBotResponseSlotWaitCountsAgainstDeliveryDeadline prova que a espera
// pelo slot da conversa conta no prazo desde a entrega: m2, enfileirado atrás
// de m1 na mesma chave, tem o ticket.wait expirar no deliveryCtx (orçamento
// 5 s com AckWait 6 s) e seguir o dead-letter normal sem o handler ser
// invocado; m1, que conclui com sucesso após o prazo, ainda recebe ACK.
func TestBotResponseSlotWaitCountsAgainstDeliveryDeadline(t *testing.T) {
	client, ai := newTestNATSClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tenant := uniqueTestID("deadline")
	subject := SubjectBotResponse(tenant)
	name := uniqueTestConsumer("deadline")
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          name,
		FilterSubject: subject,
		MaxDeliver:    1,
		AckWait:       6 * time.Second, // orçamento esperado = 5 s
		MaxAckPending: 2,               // workers = 2
	}

	// Observador de DLQ antes da inscrição: captura SubjectDLQ(name).
	dlq := newTestDLQConsumer(t, ctx, client, name)

	// As duas mensagens já pendentes no broker antes da primeira aquisição
	// do slot; ambas da mesma conversa.
	publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID: "m1", TenantID: tenant, ConversationID: "conv-1",
	})
	publishTestMessage(t, ctx, client, subject, BotResponseRequest{
		MessageID: "m2", TenantID: tenant, ConversationID: "conv-1",
	})

	consumeCtx, cancelConsume := context.WithCancel(ctx)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }

	type m1DeadlineInfo struct {
		deadline    time.Time
		hasDeadline bool
		remaining   time.Duration
		enteredAt   time.Time
	}
	m1Started := make(chan m1DeadlineInfo, 1)
	m1Expired := make(chan error, 1)
	m2Seen := make(chan string, 1)

	// Sem require na goroutine do handler: apenas envia canais e devolve
	// valores; as asserções acontecem na goroutine do teste.
	handler := func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
		switch req.MessageID {
		case "m1":
			deadline, hasDeadline := deliveryCtx.Deadline()
			m1Started <- m1DeadlineInfo{
				deadline:    deadline,
				hasDeadline: hasDeadline,
				remaining:   time.Until(deadline),
				enteredAt:   time.Now(),
			}
			<-deliveryCtx.Done()
			m1Expired <- deliveryCtx.Err()
			// Simula sucesso tardio: aguarda release ou shutdown.
			select {
			case <-release:
			case <-consumeCtx.Done():
			}
			return nil
		case "m2":
			m2Seen <- req.MessageID
			return deliveryCtx.Err()
		}
		return nil
	}

	require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))

	// Cleanup registrado antes das asserções: destrava o handler e remove o
	// durable; o cleanup do DLQ já foi registrado pelo helper.
	t.Cleanup(func() {
		closeRelease()
		cancelConsume()
		cleanupTestConsumer(t, client, name, subject)
	})

	select {
	case info := <-m1Started:
		require.True(t, info.hasDeadline, "m1 deveria receber prazo da entrega")
		require.GreaterOrEqual(t, info.remaining, 4*time.Second)
		require.LessOrEqual(t, info.remaining, 5*time.Second)
	case <-ctx.Done():
		t.Fatal("m1 nunca iniciou")
	}

	// m2 deveria chegar ao DLQ dentro de ~5 s (orçamento desde a entrega de
	// m2): se o prazo só começasse após adquirir o slot, nada chegaria
	// enquanto m1 bloqueia.
	batch, err := dlq.Fetch(1, jetstream.FetchMaxWait(7*time.Second))
	require.NoError(t, err)
	select {
	case msg, ok := <-batch.Messages():
		// Fetch devolve canal fechado (msg nil) quando esgota sem entrega.
		if !ok {
			t.Fatal("m2 não chegou ao DLQ")
		}
		var dead BotResponseRequest
		require.NoError(t, json.Unmarshal(msg.Data(), &dead))
		require.Equal(t, "m2", dead.MessageID)
	case <-ctx.Done():
		t.Fatal("m2 não chegou ao DLQ")
	}

	// O prazo de entrega de m1 expirou enquanto m1 segurava o slot.
	select {
	case err := <-m1Expired:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		t.Fatal("deliveryCtx de m1 não expirou")
	}

	// O handler de m2 nunca foi invocado.
	select {
	case got := <-m2Seen:
		t.Fatalf("handler de m2 foi invocado: %s", got)
	default:
	}

	// m1 concluiu com sucesso mesmo com o deliveryCtx expirado e deveria
	// receber ACK; m2 foi ACKado pelo deadLetter.
	closeRelease()

	consumer, err := client.JetStream().Consumer(ctx, StreamAI, name)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info.AckFloor.Consumer == 2 && info.NumAckPending == 0
	}, 2*time.Second, 50*time.Millisecond)
}

// TestBotResponseSlotWaitCountsAgainstDeliveryDeadlinePublic prova via
// SubscribeBotResponse que o callback recebe um prazo cancelável desde a
// entrega (orçamento 50 s com AckWait 60 s): a espera pelo slot da mesma
// conversa consome parte desse prazo e cancelar o pai com o callback em
// execução cancela o ctx do callback.
func TestBotResponseSlotWaitCountsAgainstDeliveryDeadlinePublic(t *testing.T) {
	client, ai := newTestNATSClient(t)

	// Pai sem deadline: o prazo do callback precisa vir da entrega, não da
	// inscrição. Limite separado de 10 s para canais, publish e esperas.
	parentCtx, cancelParent := context.WithCancel(context.Background())
	limitCtx, cancelLimit := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelLimit()

	tenant := uniqueTestID("deadline-public")
	subject := SubjectBotResponse(tenant)

	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }

	type callbackEntry struct {
		id          string
		enteredAt   time.Time
		deadline    time.Time
		hasDeadline bool
		done        <-chan struct{}
	}
	entries := make(chan callbackEntry, 8)
	m2Canceled := make(chan error, 1)

	// Sem require no worker: apenas envia canais e devolve valores.
	callback := func(ctx context.Context, req *BotResponseRequest) error {
		deadline, hasDeadline := ctx.Deadline()
		switch req.MessageID {
		case "m1":
			entries <- callbackEntry{req.MessageID, time.Now(), deadline, hasDeadline, ctx.Done()}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		case "m2":
			entries <- callbackEntry{req.MessageID, time.Now(), deadline, hasDeadline, ctx.Done()}
			<-ctx.Done()
			err := ctx.Err()
			m2Canceled <- err
			return err
		case "marker":
			entries <- callbackEntry{req.MessageID, time.Now(), deadline, hasDeadline, ctx.Done()}
			return ctx.Err()
		}
		return nil
	}

	require.NoError(t, ai.SubscribeBotResponse(parentCtx, callback))

	// Cancelamento e liberação registrados também em falha.
	t.Cleanup(func() {
		closeRelease()
		cancelParent()
		cleanupTestConsumer(t, client, ConsumerAIResponder, subject)
	})

	waitEntry := func(want string) callbackEntry {
		t.Helper()
		select {
		case entry := <-entries:
			if entry.id != want {
				t.Fatalf("callback inesperado: %s (esperado %s)", entry.id, want)
			}
			return entry
		case <-limitCtx.Done():
			t.Fatalf("timeout aguardando callback %s", want)
		}
		return callbackEntry{}
	}

	// Assina antes de publicar.
	antesDoPublish1 := time.Now()
	publishTestMessage(t, limitCtx, client, subject, BotResponseRequest{
		MessageID: "m1", TenantID: tenant, ConversationID: "conv-1",
	})

	entry1 := waitEntry("m1")
	require.True(t, entry1.hasDeadline, "callback deveria receber prazo da entrega")
	require.False(t, entry1.deadline.Before(antesDoPublish1.Add(50*time.Second)),
		"deadline antes de entrega+50s: %v", entry1.deadline)
	require.False(t, entry1.deadline.After(entry1.enteredAt.Add(50*time.Second)),
		"deadline depois de entrada+50s: %v", entry1.deadline)
	require.NotNil(t, entry1.done)

	// Enquanto m1 ocupa a chave: m2 para a mesma conversa e marker para
	// outra conversa.
	antesDoPublish2 := time.Now()
	publishTestMessage(t, limitCtx, client, subject, BotResponseRequest{
		MessageID: "m2", TenantID: tenant, ConversationID: "conv-1",
	})
	publishTestMessage(t, limitCtx, client, subject, BotResponseRequest{
		MessageID: "marker", TenantID: tenant, ConversationID: "conv-2",
	})

	// A entrada do marker limita superiormente o recebimento de m2: a
	// reserva sob o gate segue a ordem de entrega, logo m2 já foi reservado.
	entryMarker := waitEntry("marker")

	select {
	case entry := <-entries:
		t.Fatalf("m2 entrou antes do release: %s", entry.id)
	default:
	}

	// Mantém m1 bloqueada por mais 1 s contado da entrada do marker: m2 não
	// pode entrar nesse intervalo.
	select {
	case entry := <-entries:
		t.Fatalf("m2 entrou com o slot ainda ocupado: %s", entry.id)
	case <-time.After(time.Second):
	}

	closeRelease()

	entry2 := waitEntry("m2")
	require.True(t, entry2.hasDeadline, "m2 deveria receber prazo da entrega")
	require.False(t, entry2.deadline.Before(antesDoPublish2.Add(50*time.Second)),
		"deadline de m2 antes de entrega+50s: %v", entry2.deadline)
	require.False(t, entry2.deadline.After(entryMarker.enteredAt.Add(50*time.Second)),
		"deadline de m2 depois de entrada do marker+50s (renovado?): %v", entry2.deadline)
	remaining := time.Until(entry2.deadline)
	require.True(t, remaining > 0, "deadline de m2 não deveria ter expirado")
	require.LessOrEqual(t, remaining, 49*time.Second)
	require.NotNil(t, entry2.done)
	select {
	case <-entry2.done:
		t.Fatal("ctx de m2 já estava fechado antes do cancelamento do pai")
	default:
	}

	// Cancela o pai com o callback em execução: o callback deveria observar
	// context.Canceled e devolvê-lo.
	cancelParent()
	select {
	case err := <-m2Canceled:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("callback não observou o cancelamento do pai em 1s")
	}
}
