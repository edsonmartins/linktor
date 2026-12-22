package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
)

// TestChatContractInputContent pins the input contract: chatMessage.Content is
// any so text-only stays a JSON string (byte-identical) and attachments
// serialize as a []mediamap.ChatPart array.
func TestChatContractInputContent(t *testing.T) {
	content, ok := reflect.TypeOf(chatMessage{}).FieldByName("Content")
	require.True(t, ok)
	require.Equal(t, reflect.Interface, content.Type.Kind(),
		"chatMessage.Content (entrada) deve ser any: string sem anexos, []mediamap.ChatPart com anexos")

	msg := chatMessage{Role: "user"}
	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf("oi"))
	raw, err := json.Marshal(chatRequest{Model: "m", Messages: []chatMessage{msg}})
	require.NoError(t, err)
	assert.Equal(t, `{"model":"m","messages":[{"role":"user","content":"oi"}]}`, string(raw))

	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf([]mediamap.ChatPart{{Type: "text", Text: "oi"}}))
	raw, err = json.Marshal(chatRequest{Model: "m", Messages: []chatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"oi"}]}]}`, string(raw))
}

// TestChatContractResponseStrictText pins the response contract: chatChoice
// decodes its message with the response type (Content string), numeric content
// is rejected and the existing response fixture still decodes.
func TestChatContractResponseStrictText(t *testing.T) {
	message, ok := reflect.TypeOf(chatChoice{}).FieldByName("Message")
	require.True(t, ok)
	assert.Equal(t, "chatResponseMessage", message.Type.Name(),
		"chatChoice.Message deve usar o tipo de resposta separado da entrada")
	content, ok := message.Type.FieldByName("Content")
	require.True(t, ok)
	assert.Equal(t, reflect.String, content.Type.Kind(),
		"resposta decodifica content estritamente como string")

	var resp chatResponse
	require.NoError(t, json.Unmarshal([]byte(okChatBody), &resp), "fixture de resposta inalterada continua decodificável")
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "pong", resp.Choices[0].Message.Content)

	require.Error(t, json.Unmarshal([]byte(`{"choices":[{"message":{"role":"assistant","content":42}}]}`), &resp),
		"content numérico na resposta não pode ser aceito")
}

// TestChatContractStatusError pins that a gateway non-200 error carries the
// HTTP status for mediamap.RetryEligible while keeping the sanitized
// diagnostic free of upstream free text.
func TestChatContractStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"RateLimitError","message":"quota exceeded for sk-oc-contract"}}`)
	}))
	defer srv.Close()

	c := newClient(srv.URL, "sk-oc-contract", 0)
	_, err := c.chat(context.Background(), newChatRequest(), "")
	require.Error(t, err)
	var statusErr mediamap.StatusError
	require.ErrorAs(t, err, &statusErr, "erro do gateway carrega o status HTTP para RetryEligible")
	assert.Equal(t, http.StatusTooManyRequests, statusErr.HTTPStatus())

	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Equal(t, "API error (429): RateLimitError: message withheld: free text not redactable", diag.SanitizedUpstreamDiagnostic())
	assert.NotContains(t, err.Error(), "sk-oc-contract")
	assert.NotContains(t, err.Error(), "quota exceeded")
}

// newHangingErrorServer answers 400 headers immediately and leaves the body
// open until the request context ends, so the client enters the body read of
// the non-200 branch and only then hits timeout or cancellation.
func newHangingErrorServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// readGateTransport signals when the first Read of the response body starts,
// so cancellation tests act strictly after the 4xx headers were processed.
type readGateTransport struct {
	base   http.RoundTripper
	once   sync.Once
	readCh chan struct{}
}

func (t *readGateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &readGateBody{ReadCloser: resp.Body, once: &t.once, readCh: t.readCh}
	return resp, nil
}

type readGateBody struct {
	io.ReadCloser
	once   *sync.Once
	readCh chan struct{}
}

func (b *readGateBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.readCh) })
	return b.ReadCloser.Read(p)
}

func assertSanitizedBodyReadFailure(t *testing.T, err error) {
	t.Helper()
	var diag interface{ SanitizedUpstreamDiagnostic() string }
	require.ErrorAs(t, err, &diag)
	assert.Equal(t, "API error (400): body unavailable: redaction not guaranteed", diag.SanitizedUpstreamDiagnostic())
	assert.Contains(t, err.Error(), "API error (400)")
	assert.NotContains(t, err.Error(), "sk-oc-contract")
}

func writeTruncatedBadRequest(w http.ResponseWriter) {
	w.Header().Set("Content-Length", "100")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte("private-upstream-text"))
}

// Truncation preserves the confirmed status; timeout and cancellation veto retry.
func TestChatContractBodyReadFailure(t *testing.T) {
	t.Run("4xx truncado preserva status e causa", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeTruncatedBadRequest(w)
		}))
		t.Cleanup(srv.Close)
		c := newClient(srv.URL, "sk-oc-contract", 0)
		_, err := c.chat(context.Background(), newChatRequest(), "")
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		assertSanitizedBodyReadFailure(t, err)
		assert.NotContains(t, err.Error(), "private-upstream-text")
		var statusErr mediamap.StatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusBadRequest, statusErr.HTTPStatus())
		assert.True(t, mediamap.RetryEligible(err, 1))
	})

	t.Run("timeout apos headers 4xx", func(t *testing.T) {
		srv := newHangingErrorServer(t)
		c := newClient(srv.URL, "sk-oc-contract", 100*time.Millisecond)
		_, err := c.chat(context.Background(), newChatRequest(), "")
		require.Error(t, err)
		assertSanitizedBodyReadFailure(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded, "timeout da leitura preservado")
		var timeoutErr interface{ Timeout() bool }
		require.ErrorAs(t, err, &timeoutErr)
		assert.True(t, timeoutErr.Timeout())
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr), "timeout não expõe status para retry")
		assert.False(t, mediamap.RetryEligible(err, 1))
	})

	t.Run("cancelamento apos headers 4xx", func(t *testing.T) {
		srv := newHangingErrorServer(t)
		c := newClient(srv.URL, "sk-oc-contract", 0)
		gate := &readGateTransport{base: http.DefaultTransport, readCh: make(chan struct{})}
		c.httpClient.Transport = gate
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := c.chat(ctx, newChatRequest(), "")
			done <- err
		}()
		select {
		case <-gate.readCh:
		case <-time.After(2 * time.Second):
			t.Fatal("leitura do corpo 4xx não iniciou")
		}
		cancel()
		err := <-done
		require.Error(t, err)
		assertSanitizedBodyReadFailure(t, err)
		assert.ErrorIs(t, err, context.Canceled, "cancelamento da leitura preservado")
		var statusErr mediamap.StatusError
		assert.False(t, errors.As(err, &statusErr))
		assert.False(t, mediamap.RetryEligible(err, 1))
	})
}
