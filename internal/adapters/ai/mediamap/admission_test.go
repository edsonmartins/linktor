package mediamap

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdmissionBlocksBeyondLimit(t *testing.T) {
	a := NewAdmission(2)
	ctx := context.Background()
	rel1, err := a.Acquire(ctx)
	require.NoError(t, err)
	rel2, err := a.Acquire(ctx)
	require.NoError(t, err)

	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	rel3, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "terceiro acquire bloqueia além do limite")
	assert.Nil(t, rel3, "falha não devolve liberação")

	rel1()
	rel3, err = a.Acquire(ctx)
	require.NoError(t, err, "após um release o limite volta a permitir")
	rel2()
	rel3()
}

func TestAdmissionCancelsViaContext(t *testing.T) {
	a := NewAdmission(1)
	rel, err := a.Acquire(context.Background())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		r, e := a.Acquire(ctx)
		done <- result{r, e}
	}()
	select {
	case got := <-done:
		t.Fatalf("Acquire não podia prosseguir com o limite cheio: %v", got.err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	got := <-done
	assert.ErrorIs(t, got.err, context.Canceled)
	assert.Nil(t, got.release, "cancelamento não devolve liberação")
	rel()

	pre, preCancel := context.WithCancel(context.Background())
	preCancel()
	relPre, err := a.Acquire(pre)
	assert.ErrorIs(t, err, context.Canceled, "ctx já cancelado falha antes da disputa")
	assert.Nil(t, relPre)
}

func TestAdmissionReleaseBoundToAcquisition(t *testing.T) {
	a := NewAdmission(2)
	ctx := context.Background()
	rel1, err := a.Acquire(ctx)
	require.NoError(t, err)
	rel2, err := a.Acquire(ctx)
	require.NoError(t, err)

	rel1()
	rel1() // duplicada: NÃO pode liberar a permissão do segundo titular

	rel3, err := a.Acquire(ctx)
	require.NoError(t, err, "uma vaga voltou; a segunda ainda pertence a rel2")
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	rel4, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "rel2 continua ativo: limite 2 cheio")
	assert.Nil(t, rel4)

	rel2()
	rel3()
}

func TestAdmissionReleaseSingleAcquireTwice(t *testing.T) {
	a := NewAdmission(1)
	rel, err := a.Acquire(context.Background())
	require.NoError(t, err)
	rel()
	rel() // duplicada sem outros titulares: no-op

	rel2, err := a.Acquire(context.Background())
	require.NoError(t, err)
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	rel3, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "releases extras não aumentam a capacidade")
	assert.Nil(t, rel3)
	rel2()
}

func TestDefaultAdmission(t *testing.T) {
	require.NotNil(t, DefaultAdmission)
	assert.Equal(t, AdmissionLimit, cap(DefaultAdmission.sem))
	assert.Equal(t, 2, AdmissionLimit, "valor dimensionado no plano F0 (teto 640 MiB/completion)")
}
