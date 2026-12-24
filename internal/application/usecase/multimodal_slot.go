package usecase

import (
	"context"
	"time"
)

// customGenerationTimeout bounds the whole custom generation in this process:
// waiting for the slot, input downloads, provider call, output downloads
// and uploads. It does not include the post-generation reserve.
const customGenerationTimeout = 45 * time.Second

const postGenerationReserve = 5 * time.Second

var customGenerationSlot = make(chan struct{}, 1)

// withCustomGenerationSlot acquires the single custom-generation slot and
// returns a context bounded by customGenerationTimeout (or the caller's
// earlier deadline). The caller supplies the cutoff before post-generation
// work. The release function is safe to defer after a nil error.
func withCustomGenerationSlot(ctx context.Context) (context.Context, func(), error) {
	slotCtx, cancel := context.WithTimeout(ctx, customGenerationTimeout)
	if err := slotCtx.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	select {
	case customGenerationSlot <- struct{}{}:
		if err := slotCtx.Err(); err != nil {
			<-customGenerationSlot
			cancel()
			return nil, nil, err
		}
		return slotCtx, func() {
			<-customGenerationSlot
			cancel()
		}, nil
	case <-slotCtx.Done():
		cancel()
		return nil, nil, slotCtx.Err()
	}
}
