package nats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// slotsWaitAsync inicia ticket.wait(ctx) em goroutine e devolve um canal
// bufferizado com o resultado, permitindo observá-lo com timeout no teste.
func slotsWaitAsync(ctx context.Context, ticket *botResponseTicket) <-chan error {
	done := make(chan error, 1)
	go func() {
		done <- ticket.wait(ctx)
	}()
	return done
}

// requireSlotsWaiting garante que o wait AINDA não retornou em 50 ms
// (verificação negativa; evita travar o teste em regressão).
func requireSlotsWaiting(t *testing.T, done <-chan error, msg string) {
	t.Helper()
	select {
	case err := <-done:
		require.Failf(t, "wait retornou antes da hora", "%s: err=%v", msg, err)
	case <-time.After(50 * time.Millisecond):
	}
}

// requireSlotsWaited garante que o wait retornou nil em até 2 s.
func requireSlotsWaited(t *testing.T, done <-chan error, msg string) {
	t.Helper()
	select {
	case err := <-done:
		require.NoError(t, err, msg)
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: wait não retornou em 2s", msg)
	}
}

func TestBotResponseSlotsFIFOOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slots := &botResponseSlots{}
	key := [2]string{"tenant", "conv"}

	t1 := slots.reserve(key)
	require.NoError(t, t1.wait(ctx)) // concessão imediata, ready == nil

	t2 := slots.reserve(key)
	t3 := slots.reserve(key)

	done2 := slotsWaitAsync(ctx, t2)
	done3 := slotsWaitAsync(ctx, t3)

	requireSlotsWaiting(t, done2, "t2 não pode ser liberado antes de t1.release()")

	t1.release()
	requireSlotsWaited(t, done2, "t1.release() deve entregar o slot a t2")

	requireSlotsWaiting(t, done3, "t3 continua bloqueado enquanto t2 segura o slot")

	t2.release()
	requireSlotsWaited(t, done3, "t2.release() deve entregar o slot a t3")

	t3.release()
	require.Empty(t, slots.byConversation, "refs zeradas devem limpar o mapa")
}

func TestBotResponseSlotsDifferentKeysIndependent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slots := &botResponseSlots{}
	keyA := [2]string{"tenant", "conv-A"}
	keyB := [2]string{"tenant", "conv-B"}

	ta := slots.reserve(keyA)
	require.NoError(t, ta.wait(ctx))

	tb := slots.reserve(keyB)
	// B tem slot próprio: concedido de imediato, sem esperar ta.release().
	require.NoError(t, tb.wait(ctx))

	ta.release()
	tb.release()
	require.Empty(t, slots.byConversation, "refs zeradas devem limpar o mapa")
}

func TestBotResponseSlotsAcquireAndCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slots := &botResponseSlots{}
	key := [2]string{"tenant", "conv"}

	releaseFn1, err := slots.acquire(ctx, key)
	require.NoError(t, err)
	require.NotNil(t, releaseFn1)

	// Slot ocupado: ctx cancelado devolve context.Canceled sem bloquear e
	// sem tomar o slot.
	canceledCtx, cancelCanceled := context.WithCancel(ctx)
	cancelCanceled()
	releaseFnCanceled, err := slots.acquire(canceledCtx, key)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, releaseFnCanceled)

	releaseFn1()

	timeoutCtx, cancelTimeout := context.WithTimeout(ctx, 2*time.Second)
	defer cancelTimeout()
	releaseFn2, err := slots.acquire(timeoutCtx, key)
	require.NoError(t, err)
	require.NotNil(t, releaseFn2)
	releaseFn2()

	require.Empty(t, slots.byConversation, "refs zeradas devem limpar o mapa")
}

func TestBotResponseSlotsHandoffWhenCanceledAfterGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slots := &botResponseSlots{}
	key := [2]string{"tenant", "conv"}

	t1 := slots.reserve(key)
	require.NoError(t, t1.wait(ctx))

	t2 := slots.reserve(key)
	t3 := slots.reserve(key)

	// t1.release() entrega o slot a t2 (cabeça da fila FIFO).
	t1.release()

	// t2 já foi contemplado, mas o ctx está cancelado: wait devolve
	// context.Canceled e repassa o slot adiante, para t3.
	canceledCtx, cancelCanceled := context.WithCancel(ctx)
	cancelCanceled()
	require.ErrorIs(t, t2.wait(canceledCtx), context.Canceled)

	// t3 recebeu o repasse.
	require.NoError(t, t3.wait(ctx))

	t3.release()
	require.Empty(t, slots.byConversation, "refs zeradas devem limpar o mapa")
}

func TestBotResponseSlotsCancelQueuedWaiter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slots := &botResponseSlots{}
	key := [2]string{"tenant", "conv"}

	t1 := slots.reserve(key)
	require.NoError(t, t1.wait(ctx))

	t2 := slots.reserve(key)
	canceledCtx, cancelCanceled := context.WithCancel(ctx)
	cancelCanceled()
	// Waiter cancelado sai da fila sem consumir o slot.
	require.ErrorIs(t, t2.wait(canceledCtx), context.Canceled)

	t3 := slots.reserve(key)
	t1.release()
	// t1.release() deve entregar a t3, não ao t2 já cancelado.
	require.NoError(t, t3.wait(ctx))

	t3.release()
	require.Empty(t, slots.byConversation, "refs zeradas devem limpar o mapa")
}

func TestBotResponseBudget(t *testing.T) {
	require.Equal(t, 50*time.Second, botResponseBudget(60*time.Second))
	require.Equal(t, 5*time.Second, botResponseBudget(6*time.Second))

	short := botResponseBudget(2 * time.Second)
	require.Greater(t, short, time.Duration(0))
	require.Less(t, short, 2*time.Second)

	require.Equal(t, time.Duration(0), botResponseBudget(0))
	require.Equal(t, time.Duration(0), botResponseBudget(-time.Second))
}
