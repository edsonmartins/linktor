package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// httpGenerateResponseTimeout caps one HTTP generation when the server has no
// smaller WriteTimeout budget; production wires WithAIGenerateWriteBudget so
// the budget starts before Gin/auth/body binding.
const httpGenerateResponseTimeout = 12 * time.Second

// httpGeneratePendingLimit bounds Execute calls still running after the HTTP
// handler returned. The request context reaches credential resolution and
// provider calls, but dependencies that ignore cancellation still hold a slot
// until Execute returns; excess requests get 429 sanitized.
const httpGeneratePendingLimit = 8

var httpGeneratePending = make(chan struct{}, httpGeneratePendingLimit)

func acquireAIGeneratePending() (func(), bool) {
	select {
	case httpGeneratePending <- struct{}{}:
		return func() { <-httpGeneratePending }, true
	default:
		return nil, false
	}
}

// armAIReadCutoff forces the connection's read deadline to expire at cutoff
// without ever extending the server's own ReadTimeout deadline: when the timer
// fires it sets the deadline to now (past). The server's ReadTimeout remains
// armed, so the effective body-read cutoff is the smaller of both.
func armAIReadCutoff(w http.ResponseWriter, cutoff time.Time) func() {
	rc := http.NewResponseController(w)
	wait := time.Until(cutoff)
	if wait <= 0 {
		_ = rc.SetReadDeadline(time.Now())
		return func() {}
	}
	fired := make(chan struct{})
	timer := time.AfterFunc(wait, func() {
		defer close(fired)
		_ = rc.SetReadDeadline(time.Now())
	})
	return func() {
		if timer.Stop() {
			return
		}
		// Keep the expired deadline through net/http's drain and flush.
		<-fired
	}
}

// WithAIGenerateWriteBudget starts the HTTP generation budget before routing,
// authentication, and body binding consume the server's write window, and
// bounds reading the request body to the pre-margin window so a slow body
// cannot consume the reserve kept for writing the response.
func WithAIGenerateWriteBudget(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/ai/generate-response" {
			next.ServeHTTP(w, r)
			return
		}
		budget := httpGenerateResponseTimeout
		if srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server); ok && srv.WriteTimeout > 0 {
			reserve := min(3*time.Second, srv.WriteTimeout/5)
			budget = min(budget, srv.WriteTimeout-reserve)
		}
		deadline := start.Add(budget)
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		// A context deadline does not interrupt a synchronous body read
		// (ShouldBindJSON); arm a cutoff that never extends the server's
		// ReadTimeout (min of both deadlines applies).
		stopRead := armAIReadCutoff(w, deadline)
		defer stopRead()
		expectContinue := requestExpectsContinue(r)
		next.ServeHTTP(w, r.WithContext(ctx))
		// net/http drains unread request bytes in chunkWriter.writeHeader
		// before writing the response, after the handler and its deferred
		// stopRead have returned. Close the HTTP/1 body while the cutoff is
		// still armed so that pre-response drain cannot consume the write
		// margin. For Expect or a closing connection net/http can send the
		// final reply first; Close here could wait for a body that never comes.
		if r.ProtoMajor == 1 && r.Body != nil && !r.Close && !expectContinue {
			_ = r.Body.Close()
		}
	})
}

// Match net/http's expectContinueReader setup, including first-value token boundaries.
func requestExpectsContinue(r *http.Request) bool {
	if !r.ProtoAtLeast(1, 1) || r.ContentLength == 0 {
		return false
	}
	for token := range strings.FieldsFuncSeq(r.Header.Get("Expect"), func(c rune) bool {
		return c == ' ' || c == ',' || c == '\t'
	}) {
		if strings.EqualFold(token, "100-continue") {
			return true
		}
	}
	return false
}

// aiHTTPDeadlineExpired reports whether the HTTP budget is exhausted; it also
// checks the wall clock because a read timeout triggered by armAIReadCutoff
// can be observed a few microseconds before the context timer fires.
func aiHTTPDeadlineExpired(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline)
}
