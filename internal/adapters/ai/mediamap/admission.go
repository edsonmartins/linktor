package mediamap

import (
	"context"
	"sync"
)

// AdmissionLimit is the process-wide cap on concurrent native completions that
// carry attachments. Dimensioned from the static worst-case peak of one media
// completion: 64 MiB of raw media with nested encoding/json marshaling reach
// ~491 MiB transient (download + base64 + data URL + content/body JSON copies
// + MarshalJSON pool); with GC/operational headroom the ceiling is 640 MiB.
// 2 admitted completions + 1 custom completion (its own slot) stay within
// ~1.92 GiB instead of the 50-worker worst case (~31.25 GiB). Task 31 measures
// the peak empirically before P1–P5.
const AdmissionLimit = 2

// Admission is a counting semaphore shared process-wide by the native media
// completions. Acquire is cancellable via ctx and returns a release bound to
// that acquisition: the release frees exactly this permit once (sync.Once), so
// calling it more than once is safe and never frees another holder's permit.
// Use NewAdmission; the zero value is unusable.
type Admission struct {
	sem chan struct{}
}

// NewAdmission returns an Admission limited to limit concurrent holders
// (limit < 1 is clamped to 1).
func NewAdmission(limit int) *Admission {
	if limit < 1 {
		limit = 1
	}
	return &Admission{sem: make(chan struct{}, limit)}
}

// DefaultAdmission is the process-wide instance shared by the native adapters
// (OpenAI, OpenRouter, Anthropic, Ollama, OpenCode). Text-only completions
// never acquire it.
var DefaultAdmission = NewAdmission(AdmissionLimit)

// Acquire takes one permit, waiting until one is free or ctx is done, and
// returns its release. An already canceled ctx fails before the contention; a
// ctx canceled while waiting fails with ctx.Err() and no release; a grant
// racing the cancellation hands the permit back. The returned release frees
// exactly this permit once (sync.Once).
func (a *Admission) Acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case a.sem <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-a.sem
			return nil, err
		}
		var once sync.Once
		return func() { once.Do(func() { <-a.sem }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
