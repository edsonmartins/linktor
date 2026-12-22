package openai

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestV6Slot pins the custom completion slot contract (R7): one slot per
// process, a cancellable wait that returns ctx.Err() with no release
// function on failure, and no leak after a failed acquisition. GREEN: task 19.
func TestV6Slot(t *testing.T) {
	// Every acquisition here carries a deadline so a broken implementation
	// fails with an error instead of hanging the suite.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// held tracks the outstanding release so cleanup frees the process-global
	// slot exactly once, even when an assertion aborts the test.
	var held func()
	t.Cleanup(func() {
		if held != nil {
			held()
		}
	})

	acquire := func() {
		t.Helper()
		release, err := acquireCustomCompletionSlot(ctx)
		require.NoError(t, err)
		require.NotNil(t, release)
		held = release
	}
	releaseSlot := func() {
		t.Helper()
		require.NotNil(t, held, "slot not held")
		held()
		held = nil
	}

	// Acquire the only slot.
	acquire()

	// With the slot occupied, the second waiter expires on its deadline and
	// gets no release function.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer waitCancel()
	blocked, err := acquireCustomCompletionSlot(waitCtx)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Nil(t, blocked)

	// Release and reacquire.
	releaseSlot()
	acquire()
	releaseSlot()

	// A pre-canceled context fails with context.Canceled even when the slot is
	// free, and the failure leaks nothing: the next acquisition works.
	canceledCtx, cancelCanceled := context.WithCancel(context.Background())
	cancelCanceled()
	canceledRelease, err := acquireCustomCompletionSlot(canceledCtx)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, canceledRelease)

	acquire()
	releaseSlot()
}
