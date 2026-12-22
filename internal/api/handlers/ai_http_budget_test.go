package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test-only observation point for the external handlers_test package (Task 42).
func PendingAIGenerationsForTest() int { return len(httpGeneratePending) }

func TestWithAIGenerateWriteBudget_BoundsBodyReadToPreMarginWindow(t *testing.T) {
	readErr := make(chan error, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "body timeout")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// Declare a longer body and send only its start: the wrapper's read
	// deadline (WriteTimeout 1s minus the 200ms reserve = 800ms) aborts the
	// read, leaving the reserve to write the reply.
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"x\":")
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "slow body must be cut at the pre-margin deadline")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "body timeout", string(body))
	assert.Less(t, time.Since(start), time.Second, "the reserve margin must remain for the response")
	select {
	case err := <-readErr:
		assert.Error(t, err, "body read must fail on the read deadline")
	case <-time.After(time.Second):
		t.Fatal("next handler never finished reading the body")
	}
}

func TestWithAIGenerateWriteBudget_BoundsPostBindDrainToPreMarginWindow(t *testing.T) {
	bindErr := make(chan error, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
		}
		err := json.NewDecoder(r.Body).Decode(&body)
		bindErr <- err
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body.Content)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// Complete JSON inside a larger declared body: binding succeeds, but the
	// remaining bytes never arrive. net/http drains unread body bytes before
	// writing the response, and that drain must stay inside the pre-margin
	// window (800ms for WriteTimeout 1s) so the reply still fits the budget.
	payload := `{"content":"ok"}`
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(payload)+100, payload)
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "complete JSON with body still open must answer within WriteTimeout")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "ok", string(respBody))
	assert.Less(t, time.Since(start), time.Second, "the reserve margin must remain for the response")
	select {
	case err := <-bindErr:
		assert.NoError(t, err, "complete JSON must bind before the handler responds")
	case <-time.After(time.Second):
		t.Fatal("next handler never finished binding")
	}
}

func TestWithAIGenerateWriteBudget_ExpectContinueUsesFirstValue(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// net/http ignores the second Expect value and drains the withheld body.
	start := time.Now()
	_, err = io.WriteString(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nExpect: \r\nExpect: 100-continue\r\nContent-Length: 100\r\n\r\n")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(start.Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "unauthorized\n", string(body))
	assert.Less(t, time.Since(start), time.Second)
}

func TestWithAIGenerateWriteBudget_RejectsExpectContinueImmediately(t *testing.T) {
	for _, sendContinue := range []bool{false, true} {
		t.Run(fmt.Sprintf("continue=%t", sendContinue), func(t *testing.T) {
			srv := httptest.NewServer(WithAIGenerateWriteBudget(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if sendContinue {
					w.WriteHeader(http.StatusContinue)
				}
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			})))
			t.Cleanup(srv.Close)
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			require.NoError(t, err)
			defer conn.Close()
			_, err = io.WriteString(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nExpect: 100-continue\r\nContent-Length: 100\r\n\r\n")
			require.NoError(t, err)
			// Withhold the body even if an intermediary already sent 100 Continue.
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
			reader := bufio.NewReader(conn)
			if sendContinue {
				interim, err := http.ReadResponse(reader, nil)
				require.NoError(t, err)
				interim.Body.Close()
				require.Equal(t, http.StatusContinue, interim.StatusCode)
			}
			resp, err := http.ReadResponse(reader, nil)
			require.NoError(t, err, "401 must arrive before the 12s read cutoff")
			defer resp.Body.Close()
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, "unauthorized\n", string(body))
		})
	}
}

func TestWithAIGenerateWriteBudget_RouteDeadlineAndPassthrough(t *testing.T) {
	deadlineSeen := make(chan bool, 2)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok := r.Context().Deadline()
		deadlineSeen <- ok
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(WithAIGenerateWriteBudget(next))
	t.Cleanup(srv.Close)

	resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", strings.NewReader(`{"content":"x"}`))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.True(t, <-deadlineSeen, "target route must carry the HTTP budget deadline")

	resp, err = srv.Client().Get(srv.URL + "/api/v1/other")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.False(t, <-deadlineSeen, "other routes must pass through unchanged")
}

func TestWithAIGenerateWriteBudget_PreservesServerReadTimeoutWithSlowHeaders(t *testing.T) {
	readErr := make(chan error, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.ReadTimeout = time.Second
	srv.Config.WriteTimeout = 2 * time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	start := time.Now()
	// Headers consume 700ms of the server's 1s ReadTimeout; the remaining
	// ReadTimeout (~300ms) is earlier than the wrapper budget (1.6s) and must
	// remain the effective body-read cutoff (the wrapper must not extend it).
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\n")
	require.NoError(t, err)
	time.Sleep(700 * time.Millisecond)
	_, err = fmt.Fprintf(conn, "Host: test\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"x\":")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "server ReadTimeout must abort the body before the wrapper budget")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 1500*time.Millisecond, "body must be cut by the remaining ReadTimeout, not extended past it")
	select {
	case err := <-readErr:
		assert.Error(t, err, "body read must fail on the server ReadTimeout")
	case <-time.After(time.Second):
		t.Fatal("next handler never finished reading the body")
	}
}
