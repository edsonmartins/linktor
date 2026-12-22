package openai

import (
	"context"
	"sync"
)

// customCompletionSlot is the single process-wide permit for custom endpoint
// completions (R7): one concurrent custom completion per process, shared by
// every Client and Provider instance instead of one slot per provider.
var customCompletionSlot = make(chan struct{}, 1)

// acquireCustomCompletionSlot takes the process-wide custom completion slot and
// returns the function that frees it. The wait is cancellable: an already
// canceled context fails before the contention, and a context canceled while
// waiting fails with ctx.Err() and no release function. A grant racing the
// cancellation hands the slot back before returning the error. The returned
// release frees the slot exactly once, so calling it more than once is safe.
func acquireCustomCompletionSlot(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case customCompletionSlot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-customCompletionSlot
			return nil, err
		}
		var once sync.Once
		return func() { once.Do(func() { <-customCompletionSlot }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
